package unit_test

import (
	"context"
	"testing"

	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

func sqsCheckerByTarget(t *testing.T, target string) resource.RelatedChecker {
	t.Helper()
	for _, def := range resource.GetRelated("sqs") {
		if def.TargetType == target {
			if def.Checker == nil {
				t.Fatalf("sqs related checker for %s is nil", target)
			}
			return def.Checker
		}
	}
	t.Fatalf("sqs related checker for %s not found", target)
	return nil
}

func sqsPaymentRes() resource.Resource {
	return resource.Resource{
		ID:   "payment-processing",
		Name: "payment-processing",
		Fields: map[string]string{
			"queue_name": "payment-processing",
			"queue_url":  "https://sqs.us-east-1.amazonaws.com/123456789012/payment-processing",
		},
		RawStruct: awsclient.SQSQueueAttributesRow{
			QueueURL:  "https://sqs.us-east-1.amazonaws.com/123456789012/payment-processing",
			QueueName: "payment-processing",
			Attributes: map[string]string{
				"QueueArn": "arn:aws:sqs:us-east-1:123456789012:payment-processing",
			},
		},
	}
}

func TestRelated_SQS_SNSSub_Match(t *testing.T) {
	res := sqsPaymentRes()
	cache := resource.ResourceCache{
		"sns-sub": resource.ResourceCacheEntry{Resources: []resource.Resource{
			{
				ID: "arn:aws:sns:us-east-1:123456789012:my-topic:sub-id",
				Fields: map[string]string{
					"protocol": "sqs",
					"endpoint": "arn:aws:sqs:us-east-1:123456789012:payment-processing",
				},
			},
		}},
	}

	checker := sqsCheckerByTarget(t, "sns-sub")
	result := checker(context.Background(), nil, res, cache)

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
}

func TestRelated_SQS_SNSSub_NoMatch(t *testing.T) {
	res := sqsPaymentRes()
	cache := resource.ResourceCache{
		"sns-sub": resource.ResourceCacheEntry{Resources: []resource.Resource{
			{
				ID: "arn:aws:sns:us-east-1:123456789012:other-topic:sub-id",
				Fields: map[string]string{
					"protocol": "sqs",
					"endpoint": "arn:aws:sqs:us-east-1:123456789012:different-queue",
				},
			},
		}},
	}

	checker := sqsCheckerByTarget(t, "sns-sub")
	result := checker(context.Background(), nil, res, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0", result.Count())
	}
}

func TestRelated_SQS_SNSSub_WrongProtocol(t *testing.T) {
	res := sqsPaymentRes()
	cache := resource.ResourceCache{
		"sns-sub": resource.ResourceCacheEntry{Resources: []resource.Resource{
			{
				ID: "arn:aws:sns:us-east-1:123456789012:my-topic:sub-id",
				Fields: map[string]string{
					"protocol": "email",
					"endpoint": "someone@example.com",
				},
			},
		}},
	}

	checker := sqsCheckerByTarget(t, "sns-sub")
	result := checker(context.Background(), nil, res, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (wrong protocol)", result.Count())
	}
}

func TestRelated_SQS_Alarm_Match(t *testing.T) {
	res := sqsPaymentRes()
	cache := resource.ResourceCache{
		"alarm": resource.ResourceCacheEntry{Resources: []resource.Resource{
			{
				ID: "sqs-depth-alarm",
				RawStruct: cwtypes.MetricAlarm{
					Namespace: new("AWS/SQS"),
					Dimensions: []cwtypes.Dimension{
						{Name: new("QueueName"), Value: new("payment-processing")},
					},
				},
			},
		}},
	}

	checker := sqsCheckerByTarget(t, "alarm")
	result := checker(context.Background(), nil, res, cache)

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
	if len(result.ResourceIDs()) != 1 || result.ResourceIDs()[0] != "sqs-depth-alarm" {
		t.Errorf("ResourceIDs = %v, want [sqs-depth-alarm]", result.ResourceIDs())
	}
}

func TestRelated_SQS_Alarm_NoMatch(t *testing.T) {
	res := sqsPaymentRes()
	cache := resource.ResourceCache{
		"alarm": resource.ResourceCacheEntry{Resources: []resource.Resource{
			{
				ID: "other-alarm",
				RawStruct: cwtypes.MetricAlarm{
					Namespace: new("AWS/SQS"),
					Dimensions: []cwtypes.Dimension{
						{Name: new("QueueName"), Value: new("some-other-queue")},
					},
				},
			},
		}},
	}

	checker := sqsCheckerByTarget(t, "alarm")
	result := checker(context.Background(), nil, res, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0", result.Count())
	}
}

func TestRelated_SQS_Alarm_WrongNamespace_NotCounted(t *testing.T) {
	res := sqsPaymentRes()
	cache := resource.ResourceCache{
		"alarm": resource.ResourceCacheEntry{Resources: []resource.Resource{
			{
				ID: "custom-metric-alarm",
				RawStruct: cwtypes.MetricAlarm{
					Namespace: new("Custom/App"),
					Dimensions: []cwtypes.Dimension{
						{Name: new("QueueName"), Value: new("payment-processing")},
					},
				},
			},
		}},
	}

	checker := sqsCheckerByTarget(t, "alarm")
	result := checker(context.Background(), nil, res, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (matching QueueName dimension under a non-AWS/SQS namespace must not count)", result.Count())
	}
}

func TestRelated_SQS_NilClients(t *testing.T) {
	res := sqsPaymentRes()
	emptyCache := resource.ResourceCache{}

	for _, target := range []string{"sns-sub", "alarm"} {
		checker := sqsCheckerByTarget(t, target)
		result := checker(context.Background(), nil, res, emptyCache)
		if result.State() != domain.RelatedUnknown {
			t.Errorf("target=%s: Count = %d, want -1 (nil clients, empty cache)", target, result.Count())
		}
	}
}

func TestRelated_SQS_EmptyCache(t *testing.T) {
	res := sqsPaymentRes()

	for _, target := range []string{"sns-sub", "alarm"} {
		checker := sqsCheckerByTarget(t, target)
		result := checker(context.Background(), nil, res, resource.ResourceCache{})
		if result.State() != domain.RelatedUnknown {
			t.Errorf("target=%s: Count = %d, want -1 (empty cache)", target, result.Count())
		}
	}
}

func TestRelated_SQS_Lambda_NilClients(t *testing.T) {
	res := sqsPaymentRes()
	checker := sqsCheckerByTarget(t, "lambda")
	result := checker(context.Background(), nil, res, nil)
	if result.State() != domain.RelatedUnknown {
		t.Errorf("Count = %d, want -1 (nil clients)", result.Count())
	}
}

func TestRelated_SQS_EbRule_Match(t *testing.T) {
	src := resource.Resource{
		ID:   "payment-processing",
		Name: "payment-processing",
		Fields: map[string]string{
			"queue_arn": "arn:aws:sqs:us-east-1:123456789012:payment-processing",
		},
		RawStruct: awsclient.SQSQueueAttributesRow{
			QueueURL:  "https://sqs.us-east-1.amazonaws.com/123456789012/payment-processing",
			QueueName: "payment-processing",
			Attributes: map[string]string{
				"QueueArn": "arn:aws:sqs:us-east-1:123456789012:payment-processing",
			},
		},
	}
	clients := &awsclient.ServiceClients{
		EventBridge: &fakeEventBridgeAPI{
			RuleNames: []string{"rule-order", "rule-payment", "rule-dlq"},
		},
	}
	checker := sqsCheckerByTarget(t, "eb-rule")
	result := checker(context.Background(), clients, src, resource.ResourceCache{})

	if result.Count() != 3 {
		t.Errorf("Count = %d, want 3", result.Count())
	}
	if len(result.ResourceIDs()) != 3 {
		t.Errorf("ResourceIDs = %v, want 3 entries", result.ResourceIDs())
	}
}

func TestRelated_SQS_EbRule_Empty(t *testing.T) {
	src := resource.Resource{
		ID:   "payment-processing",
		Name: "payment-processing",
		RawStruct: awsclient.SQSQueueAttributesRow{
			QueueURL:  "https://sqs.us-east-1.amazonaws.com/123456789012/payment-processing",
			QueueName: "payment-processing",
			Attributes: map[string]string{
				"QueueArn": "",
			},
		},
	}
	checker := sqsCheckerByTarget(t, "eb-rule")
	result := checker(context.Background(), nil, src, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (empty QueueArn)", result.Count())
	}
}

func TestRelated_SQS_EbRule_WrongRawStruct(t *testing.T) {
	src := resource.Resource{
		ID:        "payment-processing",
		RawStruct: "not-an-sqs-row",
	}
	checker := sqsCheckerByTarget(t, "eb-rule")
	result := checker(context.Background(), nil, src, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (wrong RawStruct, empty QueueArn fallback)", result.Count())
	}
}

func TestRelated_SQS_SNS_Match(t *testing.T) {
	res := sqsPaymentRes()
	cache := resource.ResourceCache{
		"sns-sub": resource.ResourceCacheEntry{Resources: []resource.Resource{
			{
				ID: "sub-1",
				Fields: map[string]string{
					"protocol":  "sqs",
					"endpoint":  "arn:aws:sqs:us-east-1:123456789012:payment-processing",
					"topic_arn": "arn:aws:sns:us-east-1:123456789012:order-events",
				},
			},
			{
				ID: "sub-2",
				Fields: map[string]string{
					"protocol":  "sqs",
					"endpoint":  "arn:aws:sqs:us-east-1:123456789012:payment-processing",
					"topic_arn": "arn:aws:sns:us-east-1:123456789012:order-events",
				},
			},
		}},
	}

	checker := sqsCheckerByTarget(t, "sns")
	result := checker(context.Background(), nil, res, withRows(cache, "sns", "arn:aws:sns:us-east-1:123456789012:order-events"))

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1 (two subs to same topic → deduplication)", result.Count())
	}
}

func TestRelated_SQS_SNS_NoMatch(t *testing.T) {
	res := sqsPaymentRes()
	cache := resource.ResourceCache{
		"sns-sub": resource.ResourceCacheEntry{Resources: []resource.Resource{
			{
				ID: "sub-unrelated",
				Fields: map[string]string{
					"protocol":  "sqs",
					"endpoint":  "arn:aws:sqs:us-east-1:123456789012:different-queue",
					"topic_arn": "arn:aws:sns:us-east-1:123456789012:other-topic",
				},
			},
		}},
	}

	checker := sqsCheckerByTarget(t, "sns")
	result := checker(context.Background(), nil, res, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (no matching subscriptions)", result.Count())
	}
}

func TestRelated_SQS_SNS_WrongProtocolFiltered(t *testing.T) {
	res := sqsPaymentRes()
	cache := resource.ResourceCache{
		"sns-sub": resource.ResourceCacheEntry{Resources: []resource.Resource{
			{
				ID: "sub-http",
				Fields: map[string]string{
					"protocol":  "https",
					"endpoint":  "https://payment-processing.example.com",
					"topic_arn": "arn:aws:sns:us-east-1:123456789012:order-events",
				},
			},
		}},
	}

	checker := sqsCheckerByTarget(t, "sns")
	result := checker(context.Background(), nil, res, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (https protocol must not match)", result.Count())
	}
}

func TestRelated_SQS_KMS_Present(t *testing.T) {
	res := resource.Resource{
		ID:   "payment-processing",
		Name: "payment-processing",
		Fields: map[string]string{
			"kms_key_id": "mrk-abc1234567890def",
		},
		RawStruct: awsclient.SQSQueueAttributesRow{
			QueueURL:  "https://sqs.us-east-1.amazonaws.com/123456789012/payment-processing",
			QueueName: "payment-processing",
			Attributes: map[string]string{
				"QueueArn": "arn:aws:sqs:us-east-1:123456789012:payment-processing",
			},
		},
	}

	checker := sqsCheckerByTarget(t, "kms")
	result := checker(context.Background(), nil, res, withRows(resource.ResourceCache{}, "kms", "mrk-abc1234567890def"))

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1 (kms_key_id present)", result.Count())
	}
	if len(result.ResourceIDs()) != 1 || result.ResourceIDs()[0] != "mrk-abc1234567890def" {
		t.Errorf("ResourceIDs = %v, want [mrk-abc1234567890def]", result.ResourceIDs())
	}
}

func TestRelated_SQS_KMS_Absent(t *testing.T) {
	res := sqsPaymentRes()
	checker := sqsCheckerByTarget(t, "kms")
	result := checker(context.Background(), nil, res, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (no kms_key_id)", result.Count())
	}
}

func TestRelated_SQS_Lambda_Match(t *testing.T) {
	res := sqsPaymentRes()
	clients := &awsclient.ServiceClients{
		Lambda: &fakeLambdaListESM{
			mappings: []string{"arn:aws:lambda:us-east-1:123456789012:function:process-payments"},
		},
	}

	checker := sqsCheckerByTarget(t, "lambda")
	result := checker(context.Background(), clients, res, withRows(resource.ResourceCache{}, "lambda", "process-payments"))

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
	if len(result.ResourceIDs()) != 1 || result.ResourceIDs()[0] != "process-payments" {
		t.Errorf("ResourceIDs = %v, want [process-payments]", result.ResourceIDs())
	}
}

func TestRelated_SQS_Lambda_Empty(t *testing.T) {
	res := sqsPaymentRes()
	clients := &awsclient.ServiceClients{
		Lambda: &fakeLambdaListESM{mappings: nil},
	}

	checker := sqsCheckerByTarget(t, "lambda")
	result := checker(context.Background(), clients, res, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (no mappings)", result.Count())
	}
}

func TestRelated_SQS_Lambda_NoQueueARN(t *testing.T) {
	res := resource.Resource{
		ID:   "payment-processing",
		Name: "payment-processing",
		RawStruct: awsclient.SQSQueueAttributesRow{
			QueueURL:   "https://sqs.us-east-1.amazonaws.com/123456789012/payment-processing",
			QueueName:  "payment-processing",
			Attributes: map[string]string{},
		},
	}

	clients := &awsclient.ServiceClients{
		Lambda: &fakeLambdaListESM{},
	}

	checker := sqsCheckerByTarget(t, "lambda")
	result := checker(context.Background(), clients, res, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (empty QueueArn skips API call)", result.Count())
	}
}
