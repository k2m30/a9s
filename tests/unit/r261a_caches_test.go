package unit_test

// A caller that waited for another's read keeps its own time, and a session
// cache keeps each role and user it read.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

const (
	r261aThrottledXML = `<ErrorResponse xmlns="https://iam.amazonaws.com/doc/2010-05-08/"><Error><Type>Sender</Type><Code>Throttling</Code><Message>Rate exceeded</Message></Error><RequestId>r</RequestId></ErrorResponse>`
	r261aRolePolicy   = `<GetRolePolicyResponse xmlns="https://iam.amazonaws.com/doc/2010-05-08/"><GetRolePolicyResult><RoleName>acme-orders</RoleName><PolicyName>orders-read</PolicyName><PolicyDocument>%7B%22Statement%22%3A%5B%7B%22Sid%22%3A%22AcmeRead%22%7D%5D%7D</PolicyDocument></GetRolePolicyResult><ResponseMetadata><RequestId>r</RequestId></ResponseMetadata></GetRolePolicyResponse>`
)

// The first caller has too little time left for a retry, so its read ends as
// the throttle it got. The callers that waited have ten seconds and ask again;
// one that has no time either ends for itself.
func TestR261a_AWaitingCallerKeepsItsOwnTime(t *testing.T) {
	// The wait production has, on the fake clock.
	t.Cleanup(awsclient.SetRetryMaxBackoffForTest(time.Second))
	op := awsclient.WithDetailOp(context.Background(), 7)
	for _, tc := range []struct {
		name   string
		answer func(first bool) tqAnswer
		read   func(c *awsclient.ServiceClients, docs *awsclient.PolicyDocumentCache) func(ctx context.Context, caller int) error
	}{
		{
			"one read of an open",
			func(first bool) tqAnswer {
				if first {
					return tqAnswer{status: http.StatusTooManyRequests, errType: "TooManyRequestsException", body: `{"message":"Rate exceeded"}`}
				}
				return tqAnswer{status: http.StatusOK, body: "{}"}
			},
			func(c *awsclient.ServiceClients, _ *awsclient.PolicyDocumentCache) func(context.Context, int) error {
				return func(ctx context.Context, _ int) error {
					_, err := c.SESv2.GetEmailIdentity(ctx, &sesv2.GetEmailIdentityInput{EmailIdentity: aws.String("acme-corp.com")})
					return err
				}
			},
		},
		{
			// Each caller is an open of its own, so only the session's policy
			// documents join them.
			"one policy document of the session",
			func(first bool) tqAnswer {
				if first {
					return tqAnswer{status: http.StatusBadRequest, body: r261aThrottledXML}
				}
				return tqAnswer{status: http.StatusOK, body: r261aRolePolicy}
			},
			func(c *awsclient.ServiceClients, docs *awsclient.PolicyDocumentCache) func(context.Context, int) error {
				row := resource.Resource{ID: "orders-read", Name: "orders-read", Type: "role_policies", Fields: map[string]string{"role_name": "acme-orders"},
					RawStruct: awsclient.RolePolicyRow{PolicyName: "orders-read", PolicyType: "Inline"}}
				return func(ctx context.Context, caller int) error {
					_, err := resource.GetDetailEnricher("role_policies")(ctx, &awsclient.DetailEnrichmentCtx{Clients: c, PolicyDocs: docs, OpID: domain.Gen(caller + 20)}, row) //nolint:gosec // three callers
					return err
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				sent := 0
				stub := &tqStub{latency: 100 * time.Millisecond, answer: func(tqSend) tqAnswer { sent++; return tc.answer(sent == 1) }}
				read := tc.read(tqClients(stub), &awsclient.PolicyDocumentCache{})
				limits := []time.Duration{900 * time.Millisecond, 10 * time.Second, 10 * time.Second}
				errs := make([]error, len(limits))
				done := make(chan struct{})
				for i, limit := range limits {
					go func() {
						defer func() { done <- struct{}{} }()
						time.Sleep(time.Duration(i) * 10 * time.Millisecond)
						ctx, cancel := context.WithTimeout(op, limit)
						defer cancel()
						errs[i] = read(ctx, i)
					}()
				}
				for range limits {
					<-done
				}
				if errs[0] == nil || errors.Is(errs[0], context.DeadlineExceeded) {
					t.Errorf("the first caller's error = %v, want the throttle it got", errs[0])
				}
				for i, err := range errs[1:] {
					if err != nil {
						t.Errorf("waiting caller %d with ten seconds of its own failed: %v", i+1, err)
					}
				}
				if sent != 2 {
					t.Errorf("AWS was asked %d times, want 2: the throttled read and the one the waiting callers share", sent)
				}
			})
		})
	}
}

// Going back to a role or user opened earlier in the session asks nothing.
func TestR261a_TheSessionKeepsEachRoleAndUserItRead(t *testing.T) {
	rows := r261aRows(t)
	for _, tc := range []struct{ typ, op string }{{"role", "GetRole"}, {"iam-user", "GetUser"}} {
		t.Run(tc.typ, func(t *testing.T) {
			dctx, inj := t261Demo()
			enrich := resource.GetDetailEnricher(tc.typ)
			two := rows[tc.typ][:2]
			for i, row := range []resource.Resource{two[0], two[1], two[0], two[1]} {
				dctx.OpID = domain.Gen(i + 1) //nolint:gosec // four opens
				got, err := enrich(t.Context(), dctx, row)
				if err != nil {
					t.Fatal(err)
				}
				name := ""
				switch raw := got.RawStruct.(type) {
				case iamtypes.Role:
					name = aws.ToString(raw.RoleName)
				case iamtypes.User:
					name = aws.ToString(raw.UserName)
				}
				if name != row.Name {
					t.Errorf("open %d of %s shows %q", i+1, row.Name, name)
				}
			}
			if n := len(slices.DeleteFunc(inj.calls, func(c t576Call) bool { return c.Op != tc.op })); n != 2 {
				t.Errorf("%s was sent %d times for two opens of each of two, want 2", tc.op, n)
			}
		})
	}
}

// The answer of an older open of one role is no older version of another role.
func TestR261a_ALateAnswerOfAnotherRoleIsKept(t *testing.T) {
	c := &awsclient.DetailDocCache{}
	if !c.SetIfNewer("answer:role:acme-b", "b", 5) || !c.SetIfNewer("answer:role:acme-a", "a", 4) {
		t.Error("an answer was refused although it is the only one of its role")
	}
	if a, b := c.Get("answer:role:acme-a"), c.Get("answer:role:acme-b"); a != "a" || b != "b" {
		t.Errorf("the session holds %v and %v, want both roles", a, b)
	}
	if c.SetIfNewer("answer:role:acme-b", "old b", 4) || c.Get("answer:role:acme-b") != "b" {
		t.Error("an older open replaced a role's newer answer")
	}
	// A stack's key ends in its version, and a new version replaces the old.
	c.SetIfNewer("cfn:acme-stack:100", "v1", 6)
	c.SetIfNewer("cfn:acme-stack:200", "v2", 7)
	if c.Get("cfn:acme-stack:100") != nil || c.Get("cfn:acme-stack:200") != "v2" {
		t.Error("a stack's earlier version was kept beside its new one")
	}
}
