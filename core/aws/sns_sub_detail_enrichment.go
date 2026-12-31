// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// SubscriptionEnriched wraps snstypes.Subscription with the attributes that
// decide which messages reach the endpoint.
type SubscriptionEnriched struct {
	snstypes.Subscription
	FilterPolicy       any    `json:"FilterPolicy,omitempty" yaml:"FilterPolicy,omitempty"`
	FilterPolicyScope  string `json:"FilterPolicyScope,omitempty" yaml:"FilterPolicyScope,omitempty"`
	RawMessageDelivery string `json:"RawMessageDelivery,omitempty" yaml:"RawMessageDelivery,omitempty"`
	RedrivePolicy      any    `json:"RedrivePolicy,omitempty" yaml:"RedrivePolicy,omitempty"`
}

func enrichSnsSub(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[SubscriptionEnriched]{
		id: func(s SubscriptionEnriched, _ resource.Resource) (string, error) {
			return firstID("subscription has no ARN", s.SubscriptionArn)
		},
		reads: []detailRead[SubscriptionEnriched]{{
			op: "GetSubscriptionAttributes", members: []string{"FilterPolicy", "FilterPolicyScope", "RawMessageDelivery", "RedrivePolicy"},
			read: readWith(func(c *ServiceClients) any { return c.SNS }, func(ctx context.Context, api SNSGetSubscriptionAttributesAPI, id string, s *SubscriptionEnriched) error {
				// "PendingConfirmation" and "Deleted" stand where the ARN
				// would: there is nothing to ask about.
				if snsSubConfirmation(id) != snsSubConfirmed {
					return nil
				}
				out, err := api.GetSubscriptionAttributes(ctx, &sns.GetSubscriptionAttributesInput{SubscriptionArn: &id})
				if err != nil {
					return err
				}
				if v, ok := out.Attributes["FilterPolicy"]; ok {
					s.FilterPolicy = parseJSONOrRaw(v)
				}
				if v, ok := out.Attributes["RedrivePolicy"]; ok {
					s.RedrivePolicy = parseJSONOrRaw(v)
				}
				s.FilterPolicyScope, s.RawMessageDelivery = out.Attributes["FilterPolicyScope"], out.Attributes["RawMessageDelivery"]
				return nil
			}),
		}},
	})
}
