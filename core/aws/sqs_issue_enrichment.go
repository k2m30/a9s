// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// sqs_issue_enrichment.go — Wave 2 issue enrichment for the sqs resource type.
package aws

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	sqssvc "github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// sqs canonical FindingCodes.
const (
	sqsCodeMissingDLQ         domain.FindingCode = "sqs.missing-dlq"
	sqsCodeNoKMS              domain.FindingCode = "sqs.no-kms"
	sqsCodePublicPolicy       domain.FindingCode = "sqs.public-policy"
	sqsCodeCrossAccountPolicy domain.FindingCode = "sqs.cross-account-policy"
)

// EnrichSQSAttributes calls GetQueueAttributes per queue (cap EnrichmentCap)
// to surface missing DLQ and missing KMS encryption as Wave 2 findings.
// A per-queue error marks the queue not inspected (per-row `?` marker) AND
// aggregates into the returned composite error
// via AggregateFailures so the operator sees the failure in the error log (!).
// Partial findings are returned alongside the composite error on partial fail.
func EnrichSQSAttributes(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	result := IssueEnricherResult{
		Findings:     make(map[string][]domain.Finding),
		TruncatedIDs: make(map[string]string),
		FieldUpdates: make(map[string]map[string]string),
	}
	if clients.SQS == nil {
		return result, nil
	}
	ownAccount := accountIDFromClients(ctx, clients, clients.IdentityStore())
	queues, queuesCheck := completeList(cache, "sqs")
	var failures []Failure
	var undecided []sqsQueueRef
	total := 0
	resources = capAtEnrichmentCap(&result, resources, describedRow, resourceIDsOf)
	var mu sync.Mutex
	loopErr := ForEachRow(ctx, &result, resourceIDs(resources), EnrichmentParallelism, func(i int) {
		r := resources[i]
		queueURL := r.Fields["queue_url"]
		if queueURL == "" {
			return
		}
		mu.Lock()
		total++
		mu.Unlock()
		out, err := clients.SQS.GetQueueAttributes(ctx, &sqssvc.GetQueueAttributesInput{
			QueueUrl: aws.String(queueURL),
			AttributeNames: []sqstypes.QueueAttributeName{
				sqstypes.QueueAttributeNameRedrivePolicy,
				sqstypes.QueueAttributeNameRedriveAllowPolicy,
				sqstypes.QueueAttributeNameQueueArn,
				sqstypes.QueueAttributeNameVisibilityTimeout,
				sqstypes.QueueAttributeNameKmsMasterKeyId,
				sqstypes.QueueAttributeNameSqsManagedSseEnabled,
				sqstypes.QueueAttributeNamePolicy,
			},
		})
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			MarkSkipped(&result, r.ID, &failures, err)
			return
		}
		_, hasDLQ := out.Attributes["RedrivePolicy"]
		dlqVal := "no"
		if hasDLQ {
			dlqVal = "yes"
		}
		result.FieldUpdates[r.ID] = map[string]string{
			"dlq": dlqVal,
		}
		// Each condition is its own code with its own phrase: a queue
		// missing only encryption must not report the dead-letter code.
		// Neither carries a supporting row — the phrase is the whole fact,
		// and a row repeating it is the detail block saying it twice. A
		// dead-letter queue needs none of its own: one another queue's
		// redrive policy targets, or whose redrive-allow policy names the
		// source queues it takes; that no queue targets it is known only
		// from the whole queue list, and that no other source does is
		// decided after the loop (sqsDeadLetterTargets).
		queueARN := cmp.Or(out.Attributes["QueueArn"], r.Fields["arn"])
		switch {
		case hasDLQ || sqsRedriveAllowNamesSources(out.Attributes["RedriveAllowPolicy"]):
		case len(sqsDeadLetterSources(queues, queueARN, r.ID)) > 0:
		case queuesCheck != "":
			markUninspected(&result, r.ID, queuesCheck)
		default:
			undecided = append(undecided, sqsQueueRef{id: r.ID, arn: queueARN})
		}
		// SSE-SQS is encryption. An empty KmsMasterKeyId says only that no
		// customer key is in use; with SqsManagedSseEnabled the queue is
		// encrypted at rest with an AWS-owned key, and it is on by default for
		// queues created in the console.
		if out.Attributes["KmsMasterKeyId"] == "" &&
			!strings.EqualFold(out.Attributes["SqsManagedSseEnabled"], "true") {
			setWave2Finding(&result, r.ID, sqsCodeNoKMS, nil)
		}
		readPolicy("sqs", out.Attributes["Policy"], ownAccount, r.Fields["arn"]).raise(&result, r.ID)
	})

	var targetsErr error
	if len(undecided) > 0 {
		var named map[string]bool
		var check string
		named, check, targetsErr = sqsDeadLetterTargets(ctx, clients, cache)
		for _, q := range undecided {
			switch {
			case named[q.arn]:
			case check != "":
				markUninspected(&result, q.id, check)
			default:
				setWave2Finding(&result, q.id, sqsCodeMissingDLQ, nil)
			}
		}
	}

	return result, errors.Join(loopErr, AggregateFailures("GetQueueAttributes", failures, total), targetsErr)
}

// sqsQueueRef is a queue the queue list alone did not show to be a
// dead-letter target.
type sqsQueueRef struct{ id, arn string }

// sqsDeadLetterTargets is the ARNs of the queues a source other than a queue
// names as its dead-letter target, over every such source a9s lists: a
// Lambda function's DeadLetterConfig (lambdaDeadLetterTarget, on the lambda
// list), an SNS subscription's RedrivePolicy (snsSubDeadLetterQueue, one
// GetSubscriptionAttributes per confirmed subscription on the sns-sub list)
// and an EventBridge target's DeadLetterConfig (ebTargetDeadLetterQueue, one
// ListTargetsByRule per rule on the eb-rule list). check names the first
// source not read in full; while it is set, a queue none of the read sources
// names is not known to be no dead-letter target.
func sqsDeadLetterTargets(ctx context.Context, clients *ServiceClients, cache resource.ResourceCache) (named map[string]bool, check string, err error) {
	named = make(map[string]bool)
	fns, fnCheck := completeList(cache, "lambda")
	for _, fn := range fns {
		named[lambdaDeadLetterTarget(fn)] = true
	}

	subs, subCheck := completeList(cache, "sns-sub")
	var subARNs []string
	for _, sub := range subs {
		if a := sub.Fields["subscription_arn"]; a != "" {
			subARNs = append(subARNs, a)
		}
	}
	subNamed, subReadCheck, subErr := fanOutRefs(ctx, subARNs, "GetSubscriptionAttributes", clients.SNS != nil, func(s string) string { return s }, func(ctx context.Context, subARN string) ([]string, error) {
		out, err := clients.SNS.GetSubscriptionAttributes(ctx, &sns.GetSubscriptionAttributesInput{SubscriptionArn: aws.String(subARN)})
		if err != nil {
			return nil, err
		}
		if out == nil {
			return nil, UnusableAnswerErr{Call: "GetSubscriptionAttributes", Field: "attributes"}
		}
		return []string{snsSubDeadLetterQueue(out.Attributes)}, nil
	})

	rules, ruleCheck := completeList(cache, "eb-rule")
	ruleNamed, ruleReadCheck, ruleErr := fanOutRefs(ctx, rules, "ListTargetsByRule", clients.EventBridge != nil, func(r resource.Resource) string { return r.ID }, func(ctx context.Context, rule resource.Resource) ([]string, error) {
		targets, complete, err := ebListTargets(ctx, clients.EventBridge, rule.Fields["event_bus"], rule.Fields["name"])
		if err == nil && !complete {
			err = errPageCap
		}
		var arns []string
		for _, t := range targets {
			arns = append(arns, ebTargetDeadLetterQueue(t))
		}
		return arns, err
	})

	for _, a := range append(subNamed, ruleNamed...) {
		named[a] = true
	}
	delete(named, "")
	return named, cmp.Or(fnCheck, subCheck, subReadCheck, ruleCheck, ruleReadCheck), errors.Join(subErr, ruleErr)
}

// sqsRedriveAllowNamesSources reports whether a RedriveAllowPolicy names the
// source queues that may use the queue as their dead-letter queue
// (redrivePermission "byQueue" with sourceQueueArns). allowAll, the default,
// and denyAll name none.
func sqsRedriveAllowNamesSources(policy string) bool {
	var p struct {
		RedrivePermission string   `json:"redrivePermission"`
		SourceQueueArns   []string `json:"sourceQueueArns"`
	}
	return policy != "" && json.Unmarshal([]byte(policy), &p) == nil && p.RedrivePermission == "byQueue" && len(p.SourceQueueArns) > 0
}
