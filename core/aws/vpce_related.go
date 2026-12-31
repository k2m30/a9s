// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// vpce_related.go contains VPC Endpoint related-resource checker functions.
package aws

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// checkVPCESubnet reads SubnetIds from the VpcEndpoint RawStruct directly.
// Pattern F: all data is in RawStruct.
func checkVPCESubnet(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	vpce, ok := assertStruct[ec2types.VpcEndpoint](res.RawStruct)
	if !ok {
		return NotRead("subnet")
	}
	if len(vpce.SubnetIds) == 0 {
		return foundNone("subnet", "vpce.SubnetIds")
	}
	return namedRelated(ctx, clients, cache, "subnet", vpce.SubnetIds)
}

// checkVPCESG reads Groups[].GroupId from the VpcEndpoint RawStruct directly.
// Pattern F: all data is in RawStruct.
func checkVPCESG(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	vpce, ok := assertStruct[ec2types.VpcEndpoint](res.RawStruct)
	if !ok {
		return NotRead("sg")
	}
	var ids []string
	for _, g := range vpce.Groups {
		if g.GroupId != nil && *g.GroupId != "" {
			ids = append(ids, *g.GroupId)
		}
	}
	if len(ids) == 0 {
		return foundNone("sg", "ids")
	}
	return namedRelated(ctx, clients, cache, "sg", ids)
}

// checkVPCERTB reads RouteTableIds from the VpcEndpoint RawStruct directly.
// Pattern F: all data is in RawStruct (gateway-type endpoints).
func checkVPCERTB(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	vpce, ok := assertStruct[ec2types.VpcEndpoint](res.RawStruct)
	if !ok {
		return NotRead("rtb")
	}
	if len(vpce.RouteTableIds) == 0 {
		return foundNone("rtb", "vpce.RouteTableIds")
	}
	return namedRelated(ctx, clients, cache, "rtb", vpce.RouteTableIds)
}

// checkVPCEENI reads NetworkInterfaceIds from the VpcEndpoint RawStruct directly.
// Pattern F: all data is in RawStruct (interface-type endpoints).
func checkVPCEENI(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	vpce, ok := assertStruct[ec2types.VpcEndpoint](res.RawStruct)
	if !ok {
		return NotRead("eni")
	}
	if len(vpce.NetworkInterfaceIds) == 0 {
		return foundNone("eni", "vpce.NetworkInterfaceIds")
	}
	return namedRelated(ctx, clients, cache, "eni", vpce.NetworkInterfaceIds)
}

// checkVPCEVPC returns the VPC this endpoint is attached to (Pattern F).
// Reads vpc_id from Fields which is populated by the VPC endpoints fetcher.
func checkVPCEVPC(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	vpcID := res.Fields["vpc_id"]
	if vpcID == "" {
		return foundNone("vpc", "vpcID")
	}
	return namedRelated(ctx, clients, cache, "vpc", []string{vpcID})
}

// checkVPCEAlarm reports CloudWatch alarms on this VPC endpoint.
// PrivateLink interface endpoints have per-endpoint alarms using dimension
// "VpcEndpointId". The endpoint ID is the res.ID; alarm cache is scanned.
func checkVPCEAlarm(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	return alarmIDsByDimension(ctx, clients, cache, "vpce", res)
}

// checkVPCELogs reports the CloudWatch Logs groups the flow logs of the
// endpoint's VPC, subnets and network interfaces deliver to: an endpoint owns
// no flow log, and a flow log monitors a VPC, a subnet, a network interface or
// a transit gateway
// (https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_CreateFlowLogs.html);
// an interface endpoint's own interfaces are VpcEndpoint.NetworkInterfaceIds
// (https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_VpcEndpoint.html).
// One ec2:DescribeFlowLogs filtered by those resource ids; each flow log's
// LogGroupName, or its LogDestination when that is a log group ARN.
func checkVPCELogs(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	vpce, ok := assertStruct[ec2types.VpcEndpoint](res.RawStruct)
	if !ok {
		return NotRead("logs")
	}
	scope := nonEmpty(slices.Concat([]string{aws.ToString(vpce.VpcId)}, vpce.SubnetIds, vpce.NetworkInterfaceIds)...)
	if len(scope) == 0 {
		return foundNone("logs", "VpcId")
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.EC2 == nil {
		return NotRead("logs")
	}
	flowLogs, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]ec2types.FlowLog, *string, error) {
		out, err := c.EC2.DescribeFlowLogs(ctx, &ec2.DescribeFlowLogsInput{
			Filter:    []ec2types.Filter{{Name: aws.String("resource-id"), Values: scope}},
			NextToken: token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.FlowLogs, out.NextToken, nil
	})
	var refs []string
	for _, fl := range flowLogs {
		switch {
		case fl.LogGroupName != nil && *fl.LogGroupName != "":
			refs = append(refs, *fl.LogGroupName)
		case fl.LogDestination != nil:
			if _, isLogs := ARNForService(*fl.LogDestination, "logs"); isLogs {
				refs = append(refs, *fl.LogDestination)
			}
		}
	}
	return alsoRead(namedRelated(ctx, clients, cache, "logs", refs), pagedRead(complete, err))
}

// checkVPCER53 reports Route 53 private hosted zones associated with this VPC
// endpoint's VPC. Pattern C: one route53:ListHostedZonesByVPC call for the
// endpoint's VpcId, which lists the zones "regardless of which AWS account or
// AWS service owns the hosted zones"
// (https://docs.aws.amazon.com/Route53/latest/APIReference/API_ListHostedZonesByVPC.html).
// A zone an AWS service owns is no zone of any account.
func checkVPCER53(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	vpcID := res.Fields["vpc_id"]
	if vpcID == "" {
		if vpce, ok := assertStruct[ec2types.VpcEndpoint](res.RawStruct); ok && vpce.VpcId != nil {
			vpcID = *vpce.VpcId
		}
	}
	if vpcID == "" {
		return foundNone("r53", "vpcID")
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.Route53 == nil {
		return NotRead("r53")
	}
	api, ok := c.Route53.(Route53ListHostedZonesByVPCAPI)
	if !ok {
		return NotRead("r53")
	}
	region := c.Region
	if region == "" {
		region = GetDefaultRegion("", "")
	}
	zones, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]r53types.HostedZoneSummary, *string, error) {
		out, err := api.ListHostedZonesByVPC(ctx, &route53.ListHostedZonesByVPCInput{
			VPCId:     &vpcID,
			VPCRegion: r53types.VPCRegion(region),
			NextToken: token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.HostedZoneSummaries, out.NextToken, nil
	})
	owners := map[string]string{}
	for _, z := range zones {
		var owner r53types.HostedZoneOwner
		if z.Owner != nil {
			owner = *z.Owner
		}
		if aws.ToString(owner.OwningService) == "" {
			owners[aws.ToString(z.HostedZoneId)] = aws.ToString(owner.OwningAccount)
		}
	}
	return relatedAnswer("r53", joinReads(ownedTargets(ctx, clients, cache, "r53", owners), pagedRead(complete, err)))
}
