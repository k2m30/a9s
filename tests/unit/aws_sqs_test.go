package unit

import (
	"context"
	"fmt"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/sqs"
	smithy "github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

func TestFetchSQSQueues_ParsesMultipleQueues(t *testing.T) {
	listMock := &fakeSQSListQueues{
		Output: &sqs.ListQueuesOutput{
			QueueUrls: []string{
				"https://sqs.us-east-1.amazonaws.com/123456789012/my-orders-queue",
				"https://sqs.us-east-1.amazonaws.com/123456789012/my-dlq",
			},
		},
	}
	attrMock := &fakeSQSGetQueueAttributes{
		ByURL: map[string]*sqs.GetQueueAttributesOutput{
			"https://sqs.us-east-1.amazonaws.com/123456789012/my-orders-queue": {
				Attributes: map[string]string{
					"ApproximateNumberOfMessages":           "42",
					"ApproximateNumberOfMessagesNotVisible": "5",
					"DelaySeconds":                          "0",
					"QueueArn":                              "arn:aws:sqs:us-east-1:123456789012:my-orders-queue",
				},
			},
			"https://sqs.us-east-1.amazonaws.com/123456789012/my-dlq": {
				Attributes: map[string]string{
					"ApproximateNumberOfMessages":           "3",
					"ApproximateNumberOfMessagesNotVisible": "0",
					"DelaySeconds":                          "10",
					"QueueArn":                              "arn:aws:sqs:us-east-1:123456789012:my-dlq",
				},
			},
		},
	}

	resources, err := collectAllPages(func(token string) (resource.FetchResult, error) {
		return awsclient.FetchSQSQueuesPage(context.Background(), listMock, attrMock, token)
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(resources) != 2 {
		t.Fatalf("expected 2 resources, got %d", len(resources))
	}

	requiredFields := []string{"queue_name", "queue_url", "approx_messages", "approx_not_visible", "delay_seconds"}
	for i, r := range resources {
		for _, key := range requiredFields {
			if _, ok := r.Fields[key]; !ok {
				t.Errorf("resource[%d].Fields missing key %q", i, key)
			}
		}
	}

	r0 := resources[0]
	if r0.ID != "my-orders-queue" {
		t.Errorf("resource[0].ID: expected %q, got %q", "my-orders-queue", r0.ID)
	}
	if r0.Name != "my-orders-queue" {
		t.Errorf("resource[0].Name: expected %q, got %q", "my-orders-queue", r0.Name)
	}
	if r0.Fields["queue_name"] != "my-orders-queue" {
		t.Errorf("resource[0].Fields[\"queue_name\"]: expected %q, got %q", "my-orders-queue", r0.Fields["queue_name"])
	}
	if r0.Fields["queue_url"] != "https://sqs.us-east-1.amazonaws.com/123456789012/my-orders-queue" {
		t.Errorf("resource[0].Fields[\"queue_url\"]: expected %q, got %q",
			"https://sqs.us-east-1.amazonaws.com/123456789012/my-orders-queue", r0.Fields["queue_url"])
	}
	if r0.Fields["approx_messages"] != "42" {
		t.Errorf("resource[0].Fields[\"approx_messages\"]: expected %q, got %q", "42", r0.Fields["approx_messages"])
	}
	if r0.Fields["approx_not_visible"] != "5" {
		t.Errorf("resource[0].Fields[\"approx_not_visible\"]: expected %q, got %q", "5", r0.Fields["approx_not_visible"])
	}
	if r0.Fields["delay_seconds"] != "0" {
		t.Errorf("resource[0].Fields[\"delay_seconds\"]: expected %q, got %q", "0", r0.Fields["delay_seconds"])
	}

	r1 := resources[1]
	if r1.ID != "my-dlq" {
		t.Errorf("resource[1].ID: expected %q, got %q", "my-dlq", r1.ID)
	}
	if r1.Fields["approx_messages"] != "3" {
		t.Errorf("resource[1].Fields[\"approx_messages\"]: expected %q, got %q", "3", r1.Fields["approx_messages"])
	}
	if r1.Fields["delay_seconds"] != "10" {
		t.Errorf("resource[1].Fields[\"delay_seconds\"]: expected %q, got %q", "10", r1.Fields["delay_seconds"])
	}
}

func TestFetchSQSQueues_ErrorOnList(t *testing.T) {
	listMock := &fakeSQSListQueues{
		Err: fmt.Errorf("AWS API error: access denied"),
	}
	attrMock := &fakeSQSGetQueueAttributes{
		ByURL: map[string]*sqs.GetQueueAttributesOutput{},
	}

	resources, err := collectAllPages(func(token string) (resource.FetchResult, error) {
		return awsclient.FetchSQSQueuesPage(context.Background(), listMock, attrMock, token)
	})
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if resources != nil {
		t.Errorf("expected nil resources on error, got %d resources", len(resources))
	}
}

func TestFetchSQSQueues_EmptyResponse(t *testing.T) {
	listMock := &fakeSQSListQueues{
		Output: &sqs.ListQueuesOutput{
			QueueUrls: []string{},
		},
	}
	attrMock := &fakeSQSGetQueueAttributes{
		ByURL: map[string]*sqs.GetQueueAttributesOutput{},
	}

	resources, err := collectAllPages(func(token string) (resource.FetchResult, error) {
		return awsclient.FetchSQSQueuesPage(context.Background(), listMock, attrMock, token)
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(resources) != 0 {
		t.Errorf("expected 0 resources, got %d", len(resources))
	}
}

const (
	sqsDegradedHealthyURL     = "https://sqs.us-east-1.amazonaws.com/123456789012/acme-orders"
	sqsDegradedDeniedURL      = "https://sqs.us-east-1.amazonaws.com/123456789012/acme-billing-events"
	sqsDegradedUnavailableURL = "https://sqs.us-east-1.amazonaws.com/123456789012/acme-audit-trail"
)

func SQSDegradedPage(t *testing.T) []resource.Resource {
	t.Helper()
	listMock := &fakeSQSListQueues{Output: &sqs.ListQueuesOutput{
		QueueUrls: []string{sqsDegradedHealthyURL, sqsDegradedDeniedURL, sqsDegradedUnavailableURL},
	}}
	attrMock := &fakeSQSGetQueueAttributes{Func: func(_ int, url string) (*sqs.GetQueueAttributesOutput, error) {
		switch url {
		case sqsDegradedDeniedURL:
			return nil, &smithy.GenericAPIError{Code: "AccessDenied", Message: "User: arn:aws:sts::123456789012:assumed-role/example-readonly/session is not authorized to perform: sqs:getqueueattributes on resource: arn:aws:sqs:us-east-1:123456789012:acme-billing-events"}
		case sqsDegradedUnavailableURL:
			return nil, &smithy.GenericAPIError{Code: "InternalError", Message: "We encountered an internal error. Please try again.", Fault: smithy.FaultServer}
		}
		return &sqs.GetQueueAttributesOutput{Attributes: map[string]string{
			"QueueArn":                              "arn:aws:sqs:us-east-1:123456789012:acme-orders",
			"ApproximateNumberOfMessages":           "7",
			"ApproximateNumberOfMessagesNotVisible": "0",
			"DelaySeconds":                          "0",
			"SqsManagedSseEnabled":                  "true",
		}}, nil
	}}
	res, err := BindPage("sqs")(awsclient.FetchSQSQueuesPage(context.Background(), listMock, attrMock, ""))
	if err == nil {
		t.Fatal("FetchSQSQueuesPage returned no error with two GetQueueAttributes calls failing")
	}
	return res.Resources
}

// A queue whose attributes cannot be read stays listed under its name, with
// the finding that says why its settings are unjudged: "details denied" for a
// refusal, "details unavailable" for any other failure.
func TestFetchSQSQueues_UnreadAttributesKeepANameOnlyRow(t *testing.T) {
	rows := SQSDegradedPage(t)
	want := map[string]domain.FindingCode{
		"acme-orders":         "",
		"acme-billing-events": awsclient.DetailsDeniedCode("sqs"),
		"acme-audit-trail":    awsclient.DetailsUnavailableCode("sqs"),
	}
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d: every listed queue stays listed", len(rows), len(want))
	}
	for _, r := range rows {
		code, ok := want[r.ID]
		if !ok {
			t.Errorf("unexpected row %q", r.ID)
			continue
		}
		if code == "" {
			if len(r.Findings) != 0 || r.Fields[awsclient.DegradedFindingField] != "" {
				t.Errorf("%s: read queue carries %+v / degraded_finding %q, want neither", r.ID, r.Findings, r.Fields[awsclient.DegradedFindingField])
			}
			continue
		}
		if len(r.Findings) != 1 || r.Findings[0].Code != code {
			t.Errorf("%s: findings %+v, want exactly %s", r.ID, r.Findings, code)
		}
		if r.Fields[awsclient.DegradedFindingField] != string(code) {
			t.Errorf("%s: degraded_finding = %q, want %q", r.ID, r.Fields[awsclient.DegradedFindingField], code)
		}
		if r.Fields["name"] != r.ID || r.Fields["queue_name"] != r.ID {
			t.Errorf("%s: name %q, queue_name %q, want the queue name from its URL", r.ID, r.Fields["name"], r.Fields["queue_name"])
		}
	}
}

func TestFetchSQSQueues_RawStructIsStructuredAttributes(t *testing.T) {
	listMock := &fakeSQSListQueues{
		Output: &sqs.ListQueuesOutput{
			QueueUrls: []string{
				"https://sqs.us-east-1.amazonaws.com/123456789012/my-orders-queue",
			},
		},
	}
	attrMock := &fakeSQSGetQueueAttributes{
		ByURL: map[string]*sqs.GetQueueAttributesOutput{
			"https://sqs.us-east-1.amazonaws.com/123456789012/my-orders-queue": {
				Attributes: map[string]string{
					"ApproximateNumberOfMessages": "42",
				},
			},
		},
	}

	resources, err := collectAllPages(func(token string) (resource.FetchResult, error) {
		return awsclient.FetchSQSQueuesPage(context.Background(), listMock, attrMock, token)
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(resources))
	}
	raw, ok := resources[0].RawStruct.(awsclient.SQSQueueAttributesRow)
	if !ok {
		t.Fatalf("RawStruct should be awsclient.SQSQueueAttributesRow, got %T", resources[0].RawStruct)
	}
	if raw.QueueName != "my-orders-queue" {
		t.Errorf("RawStruct.QueueName: expected %q, got %q", "my-orders-queue", raw.QueueName)
	}
	if raw.Attributes["ApproximateNumberOfMessages"] != "42" {
		t.Errorf("RawStruct.Attributes[ApproximateNumberOfMessages]: expected %q, got %q", "42", raw.Attributes["ApproximateNumberOfMessages"])
	}
}
