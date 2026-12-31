// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// sns_related.go contains SNS topic related-resource checker functions.
package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/sns"

	"github.com/k2m30/a9s/v3/core/resource"
)

// snsGetTopicAttrs reads the topic's attributes with GetTopicAttributes.
func snsGetTopicAttrs(ctx context.Context, clients any, topicARN string) (map[string]string, error) {
	api, ok := serviceClient(clients, func(c *ServiceClients) SNSAPI { return c.SNS })
	if !ok {
		return nil, errClientMissing
	}
	attrAPI, ok := api.(SNSGetTopicAttributesAPI)
	if !ok {
		return nil, errClientMissing
	}
	out, err := attrAPI.GetTopicAttributes(ctx, &sns.GetTopicAttributesInput{TopicArn: &topicARN})
	if err != nil {
		return nil, err
	}
	if out == nil || out.Attributes == nil {
		return nil, UnusableAnswerErr{Call: "GetTopicAttributes", Field: "attributes"}
	}
	return out.Attributes, nil
}

// checkSNSAlarm reports the CloudWatch alarms on this topic's own metrics
// and the ones that notify it.
func checkSNSAlarm(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	return alarmIDsByDimension(ctx, clients, cache, "sns", res)
}

// checkSNSSub searches the sns-sub cache for subscriptions whose topic_arn
// matches this SNS topic's ARN (Pattern C — reverse lookup in sns-sub cache).
func checkSNSSub(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	topicARN := res.Fields["topic_arn"]
	if topicARN == "" {
		topicARN = res.ID
	}
	if topicARN == "" {
		return NotRead("sns-sub")
	}

	subList, truncated, err := FetchRelatedTarget(ctx, clients, cache, "sns-sub")
	if err != nil {
		return ReadFailed("sns-sub", err)
	}
	if subList == nil {
		return NotRead("sns-sub")
	}

	var ids []string
	for _, subRes := range subList {
		if subRes.Fields["topic_arn"] == topicARN {
			ids = append(ids, subRes.ID)
		}
	}
	return relatedResultTrunc("sns-sub", ids, truncated)
}

// checkSNSKMS resolves the KMS key used for at-rest encryption of this SNS topic
// via GetTopicAttributes (Pattern C: 1 API call, attribute "KmsMasterKeyId").
func checkSNSKMS(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	topicARN := res.Fields["topic_arn"]
	if topicARN == "" {
		topicARN = res.ID
	}
	if topicARN == "" {
		return keyMissing("kms", "topicARN")
	}
	attrs, err := snsGetTopicAttrs(ctx, clients, topicARN)
	if err != nil {
		return ReadFailed("kms", err)
	}
	keyID := attrs["KmsMasterKeyId"]
	if keyID == "" {
		return foundNone("kms", "keyID")
	}
	return namedByRegion(ctx, clients, cache, "kms", []string{keyID})
}

// checkSNSRole lists the IAM roles the SNS topic's access policy
// (GetTopicAttributes "Policy") grants. Pattern C: 1 API call.
func checkSNSRole(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	topicARN := res.Fields["topic_arn"]
	if topicARN == "" {
		topicARN = res.ID
	}
	if topicARN == "" {
		return keyMissing("role", "topicARN")
	}
	attrs, err := snsGetTopicAttrs(ctx, clients, topicARN)
	if err != nil {
		return ReadFailed("role", err)
	}
	policy := attrs["Policy"]
	if policy == "" {
		return foundNone("role", "policy")
	}
	rc := policyRefContext(clients, cache, "role", topicARN)
	refs, ok := grantedPrincipalRefs(policy, "role/")
	if !ok {
		return NotRead("role")
	}
	return relatedAnswer("role", namedTargetsAs(ctx, clients, cache, "role", refs, rc))
}
