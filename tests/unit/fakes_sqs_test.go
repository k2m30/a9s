// fakes_sqs_test.go is the single source for SQS SDK-interface fakes shared
// across tests/unit (package unit).
//
// fakeSQSListQueuesOnly and fakeSQSGetQueueAttributesWithKMS are in
// aws_related_checker_round2_test.go: package unit_test cannot reach these
// unexported package-unit fakes.
//
// Convention (docs/go-codebase-checklist.md, DRY section): one configurable
// fake per SDK interface, in a service-named fakes_<service>_test.go file —
// never re-implement the same interface under a new name in another file, and
// never add a wave/batch-named fake file.
package unit

import (
	"context"
	"sync"

	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

// fakeSQSListQueues implements awsclient.SQSListQueuesAPI.
//
// Configure at most one response mode:
//   - Err: always return this error
//   - Output: always return this single output (no pagination)
//   - Pages: sequential paged outputs, one per call, in order (empty output
//     once exhausted)
//   - PageFunc: full control, receives the 1-based call number, takes
//     precedence over Pages/Output/Err when set
//
// Calls, Inputs and LastInput are always recorded so tests can assert on
// call count and forwarded pagination tokens regardless of response mode.
type fakeSQSListQueues struct {
	Err      error
	Output   *sqs.ListQueuesOutput
	Pages    []*sqs.ListQueuesOutput
	PageFunc func(call int) (*sqs.ListQueuesOutput, error)

	Calls     int
	Inputs    []*sqs.ListQueuesInput
	LastInput *sqs.ListQueuesInput
}

func (f *fakeSQSListQueues) ListQueues(
	_ context.Context,
	params *sqs.ListQueuesInput,
	_ ...func(*sqs.Options),
) (*sqs.ListQueuesOutput, error) {
	f.Inputs = append(f.Inputs, params)
	f.LastInput = params

	if f.PageFunc != nil {
		f.Calls++
		return f.PageFunc(f.Calls)
	}
	if f.Err != nil {
		return nil, f.Err
	}
	if len(f.Pages) > 0 {
		idx := f.Calls
		if idx >= len(f.Pages) {
			return &sqs.ListQueuesOutput{}, nil
		}
		f.Calls++
		return f.Pages[idx], nil
	}
	if f.Output != nil {
		return f.Output, nil
	}
	return &sqs.ListQueuesOutput{}, nil
}

// fakeSQSGetQueueAttributes implements awsclient.SQSGetQueueAttributesAPI.
//
// Configure at most one response mode:
//   - Err: always return this error for every call
//   - ByURL: keyed by the request's QueueUrl, falling back to an empty
//     Attributes map for an unrecognized URL
//   - Func: full control, receives the 1-based call number and the
//     request's QueueUrl, takes precedence over ByURL/Err when set
//
// Calls is always recorded.
type fakeSQSGetQueueAttributes struct {
	Err   error
	ByURL map[string]*sqs.GetQueueAttributesOutput
	Func  func(call int, queueURL string) (*sqs.GetQueueAttributesOutput, error)

	mu    sync.Mutex
	Calls int
}

func (f *fakeSQSGetQueueAttributes) GetQueueAttributes(
	_ context.Context,
	params *sqs.GetQueueAttributesInput,
	_ ...func(*sqs.Options),
) (*sqs.GetQueueAttributesOutput, error) {
	f.mu.Lock()
	f.Calls++
	call := f.Calls
	f.mu.Unlock()
	url := ""
	if params != nil && params.QueueUrl != nil {
		url = *params.QueueUrl
	}

	if f.Func != nil {
		return f.Func(call, url)
	}
	if f.Err != nil {
		return nil, f.Err
	}
	if out, ok := f.ByURL[url]; ok {
		return out, nil
	}
	return &sqs.GetQueueAttributesOutput{Attributes: map[string]string{}}, nil
}
