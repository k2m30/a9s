// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fakes

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"

	"github.com/k2m30/a9s/v3/core/demo/fixtures"
)

// SNSFake implements aws.SNSAPI against fixture data loaded at construction time.
type SNSFake struct {
	fix *fixtures.SNSFixtures
}

// NewSNS constructs an SNSFake backed by fixture data from the fixtures package.
func NewSNS() *SNSFake {
	return &SNSFake{fix: fixtures.NewSNSFixtures()}
}

func (f *SNSFake) ListTopics(_ context.Context, _ *sns.ListTopicsInput, _ ...func(*sns.Options)) (*sns.ListTopicsOutput, error) {
	return &sns.ListTopicsOutput{Topics: f.fix.Topics}, nil
}

func (f *SNSFake) ListSubscriptions(_ context.Context, _ *sns.ListSubscriptionsInput, _ ...func(*sns.Options)) (*sns.ListSubscriptionsOutput, error) {
	return &sns.ListSubscriptionsOutput{Subscriptions: f.fix.Subscriptions}, nil
}

func (f *SNSFake) ListSubscriptionsByTopic(_ context.Context, input *sns.ListSubscriptionsByTopicInput, _ ...func(*sns.Options)) (*sns.ListSubscriptionsByTopicOutput, error) {
	var topicARN string
	if input != nil && input.TopicArn != nil {
		if err := validateARN(*input.TopicArn); err != nil {
			return nil, err
		}
		topicARN = *input.TopicArn
	}
	return &sns.ListSubscriptionsByTopicOutput{Subscriptions: f.fix.SubscriptionsByTopic[topicARN]}, nil
}

// GetTopicAttributes returns the topic's attributes from fixture data. Backs
// the sns:kms and sns:role related-panel pivots (checkSNSKMS / checkSNSRole).
func (f *SNSFake) GetTopicAttributes(_ context.Context, input *sns.GetTopicAttributesInput, _ ...func(*sns.Options)) (*sns.GetTopicAttributesOutput, error) {
	var topicARN string
	if input != nil && input.TopicArn != nil {
		topicARN = *input.TopicArn
	}
	if !f.hasTopic(topicARN) {
		return nil, &snstypes.NotFoundException{Message: notFoundMessage("Topic", topicARN)}
	}
	return &sns.GetTopicAttributesOutput{Attributes: f.fix.TopicAttributes[topicARN]}, nil
}

// GetSubscriptionAttributes returns the fixture's attributes of the
// subscription; one it does not model has no filter or redrive policy.
func (f *SNSFake) GetSubscriptionAttributes(_ context.Context, input *sns.GetSubscriptionAttributesInput, _ ...func(*sns.Options)) (*sns.GetSubscriptionAttributesOutput, error) {
	attrs := f.fix.SubscriptionAttributes[aws.ToString(input.SubscriptionArn)]
	if attrs == nil {
		attrs = map[string]string{"RawMessageDelivery": "false"}
	}
	return &sns.GetSubscriptionAttributesOutput{Attributes: attrs}, nil
}

// ListTagsForResource returns an empty tag list.
func (f *SNSFake) ListTagsForResource(_ context.Context, _ *sns.ListTagsForResourceInput, _ ...func(*sns.Options)) (*sns.ListTagsForResourceOutput, error) {
	return &sns.ListTagsForResourceOutput{}, nil
}

// hasTopic reports whether the fixtures register this topic ARN.
func (f *SNSFake) hasTopic(arn string) bool {
	return slices.ContainsFunc(f.fix.Topics, func(t snstypes.Topic) bool {
		return aws.ToString(t.TopicArn) == arn
	})
}
