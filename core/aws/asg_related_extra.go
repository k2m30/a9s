// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// checkASGSubnets parses VPCZoneIdentifier (comma-separated subnet IDs) from the ASG.
func checkASGSubnets(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	asg, ok := assertStruct[asgtypes.AutoScalingGroup](res.RawStruct)
	if !ok {
		return NotRead("subnet")
	}
	if asg.VPCZoneIdentifier == nil || *asg.VPCZoneIdentifier == "" {
		return foundNone("subnet", "asg.VPCZoneIdentifier")
	}
	parts := strings.Split(*asg.VPCZoneIdentifier, ",")
	var ids []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			ids = append(ids, p)
		}
	}
	if len(ids) == 0 {
		return foundNone("subnet", "ids")
	}
	return namedRelated(ctx, clients, cache, "subnet", ids)
}

// checkASGTG checks the cache for target groups referencing this ASG via TargetGroupARNs.
func checkASGTG(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	asg, ok := assertStruct[asgtypes.AutoScalingGroup](res.RawStruct)
	if !ok {
		return NotRead("tg")
	}
	if len(asg.TargetGroupARNs) == 0 {
		return foundNone("tg", "asg.TargetGroupARNs")
	}

	arnSet := map[string]bool{}
	for _, arn := range asg.TargetGroupARNs {
		if arn != "" {
			arnSet[arn] = true
		}
	}

	tgList, truncated, err := relatedResourcesFor(ctx, clients, cache, "tg")
	if err != nil {
		return ReadFailed("tg", err)
	}
	if tgList == nil {
		return NotRead("tg")
	}

	var ids []string
	for _, tgRes := range tgList {
		raw, ok := assertStruct[elbv2types.TargetGroup](tgRes.RawStruct)
		if ok && raw.TargetGroupArn != nil && arnSet[*raw.TargetGroupArn] {
			ids = append(ids, tgRes.ID)
		}
	}
	return relatedResultTrunc("tg", ids, truncated)
}

// checkASGSG reports the security groups the group's launch sources launch
// with: a launch configuration's SecurityGroups, a template's
// SecurityGroupIds and its network interfaces' Groups.
func checkASGSG(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	asg, ok := assertStruct[asgtypes.AutoScalingGroup](res.RawStruct)
	if !ok {
		return NotRead("sg")
	}
	launch, read := readASGLaunch(ctx, clients, asg)
	return relatedAnswer("sg", joinReads(read, namedTargets(ctx, clients, cache, "sg", launch.securityGroups)))
}

// checkASGSNS resolves SNS topics associated with this ASG via notification and lifecycle hook configurations.
// autoscaling:DescribeNotificationConfigurations.TopicARN
// autoscaling:DescribeLifecycleHooks.NotificationTargetARN (if it's an SNS ARN)
func checkASGSNS(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	asg, ok := assertStruct[asgtypes.AutoScalingGroup](res.RawStruct)
	if !ok {
		return NotRead("sns")
	}
	asgName := ""
	if asg.AutoScalingGroupName != nil {
		asgName = *asg.AutoScalingGroupName
	}
	if asgName == "" {
		asgName = res.ID
	}
	if asgName == "" {
		return keyMissing("sns", "asgName")
	}

	asgAPI, ok := serviceClient(clients, func(c *ServiceClients) ASGAPI { return c.AutoScaling })
	if !ok {
		return NotRead("sns")
	}

	notifs, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]asgtypes.NotificationConfiguration, *string, error) {
		out, err := asgAPI.DescribeNotificationConfigurations(ctx, &autoscaling.DescribeNotificationConfigurationsInput{
			AutoScalingGroupNames: []string{asgName},
			NextToken:             token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.NotificationConfigurations, out.NextToken, nil
	})
	var topics []string
	for _, n := range notifs {
		topics = append(topics, aws.ToString(n.TopicARN))
	}
	notifications := joinReads(namedTargets(ctx, clients, cache, "sns", topics), pagedRead(complete, err))

	hookOut, err := asgAPI.DescribeLifecycleHooks(ctx, &autoscaling.DescribeLifecycleHooksInput{
		AutoScalingGroupName: aws.String(asgName),
	})
	if err != nil {
		return relatedAnswer("sns", joinReads(notifications, unreadBy(err)))
	}
	topics = nil
	for _, h := range hookOut.LifecycleHooks {
		// A hook may notify a queue instead.
		if _, isTopic := ARNForService(aws.ToString(h.NotificationTargetARN), "sns"); isTopic {
			topics = append(topics, *h.NotificationTargetARN)
		}
	}
	return relatedAnswer("sns", joinReads(notifications, namedTargets(ctx, clients, cache, "sns", topics)))
}

// checkASGVPC resolves VPCs associated with this ASG via VPCZoneIdentifier.
// VPCZoneIdentifier is a comma-separated list of subnet IDs; each subnet belongs to one VPC.
// ec2:DescribeSubnets(SubnetIds=[...]) → deduplicated VpcId values.
func checkASGVPC(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	asg, ok := assertStruct[asgtypes.AutoScalingGroup](res.RawStruct)
	if !ok {
		return NotRead("vpc")
	}
	if asg.VPCZoneIdentifier == nil || *asg.VPCZoneIdentifier == "" {
		return foundNone("vpc", "asg.VPCZoneIdentifier")
	}
	var subnetIDs []string
	for s := range strings.SplitSeq(*asg.VPCZoneIdentifier, ",") {
		s = strings.TrimSpace(s)
		if s != "" {
			subnetIDs = append(subnetIDs, s)
		}
	}
	if len(subnetIDs) == 0 {
		return foundNone("vpc", "subnetIDs")
	}

	ec2API, ok := serviceClient(clients, func(c *ServiceClients) EC2API { return c.EC2 })
	if !ok {
		return NotRead("vpc")
	}

	subnets, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]ec2types.Subnet, *string, error) {
		out, err := ec2API.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{SubnetIds: subnetIDs, NextToken: token})
		if err != nil {
			return nil, nil, err
		}
		return out.Subnets, out.NextToken, nil
	})
	var refs []string
	for _, sn := range subnets {
		refs = append(refs, aws.ToString(sn.VpcId))
	}
	return relatedAnswer("vpc", joinReads(namedTargets(ctx, clients, cache, "vpc", refs), pagedRead(complete, err)))
}
