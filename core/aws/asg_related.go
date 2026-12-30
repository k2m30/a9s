// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"

	"github.com/k2m30/a9s/v3/core/resource"
)

// checkASGEC2 reads Instances[] from the ASG RawStruct and returns their IDs.
func checkASGEC2(_ context.Context, _ any, res resource.Resource, _ resource.ResourceCache) resource.RelatedCheckResult {
	asg, ok := assertStruct[asgtypes.AutoScalingGroup](res.RawStruct)
	if !ok {
		return NotRead("ec2")
	}
	return relatedResultTrunc("ec2", asgMembers(asg), false)
}

// checkASGAlarm searches the alarm cache for alarms with an "AutoScalingGroupName" dimension
// matching this ASG's name.
func checkASGAlarm(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	return alarmIDsByDimension(ctx, clients, cache, "asg", res)
}

// checkASGNG searches the node group cache for EKS node groups whose AutoScalingGroups
// include this ASG by name.
func checkASGNG(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	asgName := res.ID
	if asgName == "" {
		return keyMissing("ng", "asgName")
	}

	ngList, truncated, err := relatedResourcesFor(ctx, clients, cache, "ng")
	if err != nil {
		return ReadFailed("ng", err)
	}
	if ngList == nil {
		return NotRead("ng")
	}

	var ids []string
	for _, ngRes := range ngList {
		ng, ok := assertStruct[ekstypes.Nodegroup](ngRes.RawStruct)
		if !ok {
			continue
		}
		if ng.Resources == nil {
			continue
		}
		for _, asgItem := range ng.Resources.AutoScalingGroups {
			if asgItem.Name != nil && *asgItem.Name == asgName {
				ids = append(ids, ngRes.ID)
				break
			}
		}
	}
	return relatedAnswer("ng", relatedRead{ids: ids, partial: truncated, atMostOne: true})
}

// checkASGAMI reports the images the group's launch sources launch from.
func checkASGAMI(ctx context.Context, clients any, res resource.Resource, _ resource.ResourceCache) resource.RelatedCheckResult {
	asg, ok := assertStruct[asgtypes.AutoScalingGroup](res.RawStruct)
	if !ok {
		return NotRead("ami")
	}
	launch, read := readASGLaunch(ctx, clients, asg)
	ids, dropped := resolveRefs("ami", launch.images, refContext(clients, nil, "ami"))
	return relatedAnswer("ami", joinReads(read, relatedRead{ids: ids, partial: dropped}))
}

// checkASGELB resolves the ALB/NLB behind this ASG's TargetGroupARNs via
// elbv2:DescribeTargetGroups.LoadBalancerArns. Classic LoadBalancerNames name
// no row: the elb type holds ELBv2 load balancers only.
func checkASGELB(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	asg, ok := assertStruct[asgtypes.AutoScalingGroup](res.RawStruct)
	if !ok {
		return NotRead("elb")
	}
	if len(asg.TargetGroupARNs) == 0 {
		return foundNone("elb", "asg.TargetGroupARNs")
	}
	tgAPI, ok := serviceClient(clients, func(c *ServiceClients) ELBv2API { return c.ELBv2 })
	if !ok {
		return NotRead("elb")
	}
	tgs, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, marker *string) ([]elbv2types.TargetGroup, *string, error) {
		out, err := tgAPI.DescribeTargetGroups(ctx, &elbv2.DescribeTargetGroupsInput{
			TargetGroupArns: asg.TargetGroupARNs,
			Marker:          marker,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.TargetGroups, out.NextMarker, nil
	})
	var refs []string
	for _, tg := range tgs {
		refs = append(refs, tg.LoadBalancerArns...)
	}
	ids, dropped := resolveRefs("elb", refs, refContext(clients, cache, "elb"))
	return alsoRead(relatedResultTrunc("elb", ids, dropped), pagedRead(complete, err))
}

// checkASGRole reports the group's roles: its service-linked role, and the
// roles of the instance profiles its launch sources name, read with
// iam:GetInstanceProfile.
func checkASGRole(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	asg, ok := assertStruct[asgtypes.AutoScalingGroup](res.RawStruct)
	if !ok {
		return NotRead("role")
	}
	refs := []string{aws.ToString(asg.ServiceLinkedRoleARN)}
	launch, read := readASGLaunch(ctx, clients, asg)
	roles, profiles := instanceProfileRoles(ctx, clients, "asg-related: GetInstanceProfile", launch.profiles)
	ids, dropped := resolveRefs("role", append(refs, roles...), refContext(clients, cache, "role"))
	return relatedAnswer("role", joinReads(read, profiles, relatedRead{ids: ids, partial: dropped}))
}

// instanceProfileRoles is the role ARNs of the instance profiles, by name or
// ARN, and what was read: a profile that did not answer leaves the roles a
// lower bound.
func instanceProfileRoles(ctx context.Context, clients any, op string, profiles []string) ([]string, relatedRead) {
	profiles = distinct(profiles)
	var roles []string
	var failures []Failure
	var read relatedRead
	for _, got := range readEach(ctx, profiles, func(ctx context.Context, profile string) ([]string, error) {
		return asgInstanceProfileToRoles(ctx, clients, profile)
	}) {
		roles = append(roles, got.answer...)
		if got.err != nil {
			read.partial = true
			if !noCallMade(got.err) {
				failures = append(failures, FailedCall(got.item, got.err))
			}
		}
	}
	read.failure = AggregateFailures(op, failures, len(profiles))
	return roles, read
}

// asgInstanceProfileToRoles resolves a profile name or ARN to role ARNs via
// iam:GetInstanceProfile.
func asgInstanceProfileToRoles(ctx context.Context, clients any, profileNameOrARN string) ([]string, error) {
	api, ok := serviceClient(clients, func(c *ServiceClients) IAMGetInstanceProfileAPI { return c.IAM })
	if !ok {
		return nil, errClientMissing
	}
	profileName := instanceProfileName(profileNameOrARN)
	out, err := api.GetInstanceProfile(ctx, &iam.GetInstanceProfileInput{
		InstanceProfileName: aws.String(profileName),
	})
	if err != nil {
		return nil, err
	}
	if out.InstanceProfile == nil {
		return nil, UnusableAnswerErr{Call: "GetInstanceProfile", Field: "instance profile"}
	}
	var roleARNs []string
	for _, r := range out.InstanceProfile.Roles {
		if r.Arn != nil && *r.Arn != "" {
			roleARNs = append(roleARNs, *r.Arn)
		}
	}
	return roleARNs, nil
}

// launchConfigurations reads the named launch configuration.
func launchConfigurations(ctx context.Context, api ASGDescribeLaunchConfigurationsAPI, name string) ([]asgtypes.LaunchConfiguration, error) {
	lcs, _, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]asgtypes.LaunchConfiguration, *string, error) {
		out, err := api.DescribeLaunchConfigurations(ctx, &autoscaling.DescribeLaunchConfigurationsInput{
			LaunchConfigurationNames: []string{name},
			NextToken:                token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.LaunchConfigurations, out.NextToken, nil
	})
	return lcs, err
}
