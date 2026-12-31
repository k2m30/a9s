// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package apptest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsmiddleware "github.com/aws/aws-sdk-go-v2/aws/middleware"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/smithy-go"
	"github.com/aws/smithy-go/middleware"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
)

// Sent is one call that left the client set.
type Sent struct {
	Operation domain.Gen
	Pass      uint64 // awsclient.WithDetailPass
	API       string // "<sdk package>.<Operation>"
	Args      string // the input, as JSON
}

// Wire stands where AWS does behind the clients CreateServiceClients builds:
// a call that is not joined to an equal one is recorded and answered by a fake,
// at once: it takes no place in a quota and is not retried.
type Wire struct {
	answers map[reflect.Type]reflect.Value // by input type

	mu   sync.Mutex
	sent []Sent
}

// NewWire returns the live client set of us-east-1 with fakes in AWS's place.
// A fake is any value with SDK-shaped methods; a *awsclient.ServiceClients is
// every client it holds. A call no fake answers fails.
func NewWire(fakes ...any) (*awsclient.ServiceClients, *Wire) {
	w := &Wire{answers: map[reflect.Type]reflect.Value{}}
	for _, fake := range fakes {
		set, ok := fake.(*awsclient.ServiceClients)
		if !ok {
			w.add(reflect.ValueOf(fake))
			continue
		}
		for field, v := range reflect.ValueOf(set).Elem().Fields() {
			if field.IsExported() && field.Name != "Region" && !v.IsNil() {
				w.add(reflect.ValueOf(v.Interface()))
			}
		}
	}
	clients := awsclient.CreateServiceClients(aws.Config{
		Region:      "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider("demo", "demo", ""),
		APIOptions: []func(*middleware.Stack) error{func(stack *middleware.Stack) error {
			return stack.Serialize.Add(middleware.SerializeMiddlewareFunc("Wire", w.answer), middleware.Before)
		}},
	})
	clients.PinToSessionRegion()
	return clients, w
}

func (w *Wire) add(fake reflect.Value) {
	for _, m := range fake.Methods() {
		if t := m.Type(); t.NumIn() >= 2 && t.NumOut() == 2 && strings.HasSuffix(t.In(1).String(), "Input") {
			w.answers[t.In(1)] = m
		}
	}
}

func (w *Wire) answer(ctx context.Context, in middleware.SerializeInput, _ middleware.SerializeHandler) (out middleware.SerializeOutput, md middleware.Metadata, err error) {
	api := strings.ToLower(strings.ReplaceAll(awsmiddleware.GetServiceID(ctx), " ", "")) + "." + awsmiddleware.GetOperationName(ctx)
	args, err := json.Marshal(in.Parameters)
	if err != nil {
		return out, md, err
	}
	w.mu.Lock()
	w.sent = append(w.sent, Sent{awsclient.DetailOpFromContext(ctx), awsclient.DetailPassFromContext(ctx), api, string(args)})
	w.mu.Unlock()

	fake, ok := w.answers[reflect.TypeOf(in.Parameters)]
	if !ok {
		return out, md, fmt.Errorf("no fake answers %s", api)
	}
	got := fake.Call([]reflect.Value{reflect.ValueOf(ctx), reflect.ValueOf(in.Parameters)})
	if err, _ := got[1].Interface().(error); err != nil {
		return out, md, asSent(err)
	}
	if got[0].IsNil() {
		return out, md, fmt.Errorf("the fake of %s returned nothing", api)
	}
	// The SDK writes the metadata of a call on its answer; a fake may hand
	// one answer to many.
	own := reflect.New(got[0].Type().Elem())
	own.Elem().Set(got[0].Elem())
	out.Result = own.Interface()
	return out, md, nil
}

// asSent is err with the HTTP status AWS sends every error code with, which a
// fake that names only the code leaves out.
func asSent(err error) error {
	apiErr, ok := errors.AsType[smithy.APIError](err)
	if !ok {
		return err
	}
	status := http.StatusBadRequest
	if apiErr.ErrorFault() == smithy.FaultServer || strings.HasPrefix(apiErr.ErrorCode(), "Internal") {
		status = http.StatusInternalServerError
	}
	return &smithyhttp.ResponseError{Response: &smithyhttp.Response{Response: &http.Response{StatusCode: status}}, Err: err}
}

// Sent is every call that left the clients so far, in order.
func (w *Wire) Sent() []Sent {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.sent)
}

// Repeated is every read one pass of a detail operation sent more than once,
// with how often. Calls outside an operation are not joined.
func (w *Wire) Repeated() map[Sent]int {
	n := map[Sent]int{}
	for _, s := range w.Sent() {
		if s.Operation != 0 {
			n[s]++
		}
	}
	maps.DeleteFunc(n, func(_ Sent, times int) bool { return times < 2 })
	return n
}
