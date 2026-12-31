// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// TopicEnriched wraps snstypes.Topic with the topic's attributes from
// GetTopicAttributes — the list call (ListTopics) only carries TopicArn.
type TopicEnriched struct {
	snstypes.Topic
	Attributes map[string]any `json:"Attributes,omitempty" yaml:"Attributes,omitempty"`
}

// enrichSns fetches topic attributes via GetTopicAttributes, parsing JSON
// values (Policy, DeliveryPolicy, EffectiveDeliveryPolicy) into structured
// data via parseJSONOrRaw for readable YAML/JSON rendering. Uncached: a
// single cheap call, and SubscriptionsConfirmed/SubscriptionsPending drift
// as subscribers (un)confirm during a session.
func enrichSns(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[TopicEnriched]{
		id: func(t TopicEnriched, _ resource.Resource) (string, error) {
			return firstID("topic has no ARN", t.TopicArn)
		},
		reads: []detailRead[TopicEnriched]{{
			op: "GetTopicAttributes", members: []string{"Attributes"},
			read: readWith(func(c *ServiceClients) any { return c.SNS }, func(ctx context.Context, api SNSGetTopicAttributesAPI, id string, topic *TopicEnriched) error {
				out, err := api.GetTopicAttributes(ctx, &sns.GetTopicAttributesInput{TopicArn: &id})
				if err != nil {
					return err
				}
				attrs := make(map[string]any, len(out.Attributes))
				for k, v := range out.Attributes {
					// Structure only object/array values: SNS returns scalars as
					// strings too (SubscriptionsConfirmed "3", a display name), and
					// handing those to a JSON parse would retype them. Leading
					// whitespace is legal JSON, so trim before the shape test —
					// while parsing the ORIGINAL value, so the raw-string fallback
					// preserves it byte for byte.
					if t := strings.TrimLeft(v, " \t\r\n"); t != "" && (t[0] == '{' || t[0] == '[') {
						attrs[k] = parseJSONOrRaw(v)
						continue
					}
					attrs[k] = v
				}
				topic.Attributes = attrs
				return nil
			}),
		}},
	})
}
