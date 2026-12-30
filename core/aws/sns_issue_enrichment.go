// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// sns_issue_enrichment.go — Wave 2 issue enrichment for the sns resource type.
package aws

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	snssvc "github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// sns canonical FindingCodes.
const (
	snsCodeNoSubscribers      domain.FindingCode = "sns.no-subscribers"
	snsCodeAllPending         domain.FindingCode = "sns.all-pending-confirmation"
	snsCodePublicPolicy       domain.FindingCode = "sns.public-policy"
	snsCodeCrossAccountPolicy domain.FindingCode = "sns.cross-account-policy"
	snsCodeNoKMS              domain.FindingCode = "sns.no-kms"
)

// EnrichSNSSubscriptions runs snsSignals: ListSubscriptionsByTopic per topic
// for orphan topics and topics whose subscribers are all pending
// confirmation, and GetTopicAttributes per topic for the access policy and
// the encryption key.
func EnrichSNSSubscriptions(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, snsSignals...)
}

// snsSubscriptions is a topic's subscription walk: read is false when there
// is no client to ask, open what the walk left unread.
type snsSubscriptions struct {
	subs []snstypes.Subscription
	read bool
	open error
}

// snsTopicAttributes is a topic's attributes and the account that owns the
// topic's policy readings.
type snsTopicAttributes struct {
	attrs      map[string]string
	ownAccount string
	read       bool
}

var snsSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[snsSubscriptions]{
		Name:   "ListSubscriptionsByTopic",
		Proves: true,
		Codes:  []domain.FindingCode{snsCodeNoSubscribers, snsCodeAllPending},
		Fields: []string{"subs_count"},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (snsSubscriptions, error) {
			if p.Clients.SNS == nil {
				return snsSubscriptions{}, nil
			}
			// Walk all pages so subs_count is exact for topics with >100 subscribers,
			// up to PerParentPageCap: ListSubscriptionsByTopic has no MaxResults
			// param (page size is a fixed 100), and SNS's own per-topic quota
			// (12.5M subscriptions) is 125,000 pages — far beyond what a single
			// enrichment pass can walk.
			topicARN := r.ID // fetcher emits ID=ARN
			subs, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]snstypes.Subscription, *string, error) {
				out, err := p.Clients.SNS.ListSubscriptionsByTopic(ctx, &snssvc.ListSubscriptionsByTopicInput{
					TopicArn:  aws.String(topicARN),
					NextToken: token,
				})
				if err != nil {
					return nil, nil, err
				}
				return out.Subscriptions, out.NextToken, nil
			})
			if IsNotFoundErr(err) {
				return snsSubscriptions{}, unreachable(err)
			}
			return snsSubscriptions{subs: subs, read: true, open: walkErr(complete, err)}, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a snsSubscriptions) error {
			if !a.read {
				return nil
			}
			confirmed := slices.ContainsFunc(a.subs, func(sub snstypes.Subscription) bool {
				return aws.ToString(sub.SubscriptionArn) != "PendingConfirmation"
			})
			if a.open != nil {
				if len(a.subs) == 0 {
					return a.open
				}
				// The count is a lower bound. A confirmed subscriber on a page
				// read rules out all-pending; without one, the pages nobody
				// read may hold it, so the verdict is open.
				out.FieldUpdates[r.ID] = map[string]string{"subs_count": resource.FormatTruncated(len(a.subs))}
				if confirmed {
					return nil
				}
				return a.open
			}
			out.FieldUpdates[r.ID] = map[string]string{"subs_count": resource.FormatExact(len(a.subs))}
			if len(a.subs) == 0 {
				setWave2Finding(out, r.ID, snsCodeNoSubscribers, nil)
				return nil
			}
			if !confirmed {
				setWave2Finding(out, r.ID, snsCodeAllPending, nil)
			}
			return nil
		},
	},
	// Posture is read for every topic, including one with no subscribers and
	// one whose subscription walk was capped or refused: the access policy and
	// the encryption key come from GetTopicAttributes, which the subscription
	// walk has no bearing on.
	&Signal[snsTopicAttributes]{
		Name:  "GetTopicAttributes",
		Codes: []domain.FindingCode{snsCodePublicPolicy, snsCodeCrossAccountPolicy, snsCodeNoKMS},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (snsTopicAttributes, error) {
			if p.Clients.SNS == nil {
				return snsTopicAttributes{}, nil
			}
			topicARN := r.ID // fetcher emits ID=ARN
			out, err := p.Clients.SNS.GetTopicAttributes(ctx, &snssvc.GetTopicAttributesInput{TopicArn: aws.String(topicARN)})
			if err != nil {
				return snsTopicAttributes{}, err
			}
			return snsTopicAttributes{attrs: out.Attributes, ownAccount: accountIDFromClients(ctx, p.Clients, p.Clients.IdentityStore()), read: true}, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a snsTopicAttributes) error {
			if !a.read {
				return nil
			}
			readPolicy("sns", a.attrs["Policy"], a.ownAccount, r.ID).raise(out, r.ID)
			// AWS omits the attribute entirely for an unencrypted topic and returns
			// it empty in some responses; both are the same fact.
			if a.attrs["KmsMasterKeyId"] == "" {
				setWave2Finding(out, r.ID, snsCodeNoKMS, []domain.DetailRow{{Label: "Encryption key", Value: "none", Tier: tierOf(snsCodeNoKMS)}})
			}
			return nil
		},
	},
}
