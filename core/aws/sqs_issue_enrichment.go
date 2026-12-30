// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// sqs_issue_enrichment.go — Wave 2 issue enrichment for the sqs resource type.
package aws

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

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

// EnrichSQSAttributes runs sqsSignals: GetQueueAttributes per queue for the
// encryption and policy findings and the dlq column, and, for a queue with no
// dead-letter queue of its own, the dead-letter sources that could name it.
func EnrichSQSAttributes(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, sqsSignals...)
}

func sqsReadable(_ SignalPass, r resource.Resource) bool { return describedRow(r) }

// sqsAttributes is the queue's GetQueueAttributes answer, read once for both
// signals; nil without an SQS client or a queue URL.
func sqsAttributes(ctx context.Context, p SignalPass, r resource.Resource) (map[string]string, error) {
	return passOnce(ctx, p, "sqs/attributes/"+r.ID, func(ctx context.Context) (map[string]string, error) {
		if p.Clients.SQS == nil || r.Fields["queue_url"] == "" {
			return nil, nil
		}
		out, err := p.Clients.SQS.GetQueueAttributes(ctx, &sqssvc.GetQueueAttributesInput{
			QueueUrl: aws.String(r.Fields["queue_url"]),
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
		if err != nil {
			return nil, err
		}
		// no finding: an answer with no attributes has every named one unset.
		if out.Attributes == nil {
			return map[string]string{}, nil
		}
		return out.Attributes, nil
	})
}

// sqsQueue is a queue's attributes and the account its policy is judged
// against.
type sqsQueue struct {
	attrs      map[string]string
	ownAccount string
}

// sqsDLQ is one queue's dead-letter verdict: missing raises the finding,
// unread is what left it undecided.
type sqsDLQ struct {
	missing bool
	unread  error
}

var sqsSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[sqsQueue]{
		Name:    "GetQueueAttributes",
		Codes:   []domain.FindingCode{sqsCodeNoKMS, sqsCodePublicPolicy, sqsCodeCrossAccountPolicy},
		Fields:  []string{"dlq"},
		Applies: sqsReadable,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (sqsQueue, error) {
			attrs, err := sqsAttributes(ctx, p, r)
			if err != nil {
				return sqsQueue{}, err
			}
			// no finding: without a client or a queue URL there is no queue
			// to judge.
			if attrs == nil {
				return sqsQueue{}, nil
			}
			return sqsQueue{attrs: attrs, ownAccount: accountIDFromClients(ctx, p.Clients, p.Clients.IdentityStore())}, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, q sqsQueue) error {
			attrs := q.attrs
			if attrs == nil {
				return nil
			}
			_, redrive := attrs["RedrivePolicy"]
			dlq := strconv.FormatBool(redrive)
			out.FieldUpdates[r.ID] = map[string]string{"dlq": dlq}
			// SSE-SQS is encryption. An empty KmsMasterKeyId says only that no
			// customer key is in use; with SqsManagedSseEnabled the queue is
			// encrypted at rest with an AWS-owned key, and it is on by default
			// for queues created in the console.
			if attrs["KmsMasterKeyId"] == "" && !strings.EqualFold(attrs["SqsManagedSseEnabled"], "true") {
				setWave2Finding(out, r.ID, sqsCodeNoKMS, nil)
			}
			readPolicy("sqs", attrs["Policy"], q.ownAccount, r.Fields["arn"]).raise(out, r.ID)
			return nil
		},
	},
	// A dead-letter queue needs none of its own: one another queue's redrive
	// policy targets, or whose redrive-allow policy names the source queues it
	// takes. That no queue targets it is known only from the whole queue list,
	// and that no other source does from one account-wide read of those
	// sources, made after every queue's attributes are in and only when a
	// queue is still undecided.
	&Signal[sqsDLQ]{
		Name:      "dead-letter sources",
		Codes:     []domain.FindingCode{sqsCodeMissingDLQ},
		Applies:   sqsReadable,
		Batch:     EnrichmentCap,
		AfterRows: true,
		Account: func(ctx context.Context, p SignalPass) (map[string]sqsDLQ, error) {
			queues, queuesCheck := completeList(p.Cache, "sqs")
			answers := make(map[string]sqsDLQ, len(p.Rows))
			var undecided []resource.Resource
			for _, r := range p.Rows {
				attrs, err := sqsAttributes(ctx, p, r)
				_, hasDLQ := attrs["RedrivePolicy"]
				arn := cmp.Or(attrs["QueueArn"], r.Fields["arn"])
				switch {
				case err != nil:
					answers[r.ID] = sqsDLQ{unread: err}
				case attrs == nil, hasDLQ, sqsRedriveAllowNamesSources(attrs["RedriveAllowPolicy"]):
					answers[r.ID] = sqsDLQ{}
				case len(sqsDeadLetterSources(queues, arn, r.ID)) > 0:
					answers[r.ID] = sqsDLQ{}
				case queuesCheck != "":
					answers[r.ID] = sqsDLQ{unread: notInspected(queuesCheck)}
				default:
					undecided = append(undecided, r)
				}
			}
			if len(undecided) == 0 {
				return answers, nil
			}
			named, check, err := sqsDeadLetterTargets(ctx, p.Clients, p.Cache)
			for _, r := range undecided {
				attrs, _ := sqsAttributes(ctx, p, r)
				switch {
				case named[cmp.Or(attrs["QueueArn"], r.Fields["arn"])]:
					answers[r.ID] = sqsDLQ{}
				case check != "":
					answers[r.ID] = sqsDLQ{unread: notInspected(check)}
				default:
					answers[r.ID] = sqsDLQ{missing: true}
				}
			}
			return answers, err
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, v sqsDLQ) error {
			if v.missing {
				setWave2Finding(out, r.ID, sqsCodeMissingDLQ, nil)
			}
			return v.unread
		},
	},
}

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
