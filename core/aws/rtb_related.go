// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// rtb_related.go contains Route Table related-resource checker functions.
package aws

import (
	"context"
	"slices"

	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// checkRTBSubnet searches the subnet cache for subnets associated with this
// route table. It extracts SubnetIds from ec2types.RouteTable.Associations[],
// and, for the VPC's main table, adds the subnets implicitly associated with
// it through subnetRouteTableIDs.
func checkRTBSubnet(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	rtb, ok := assertStruct[ec2types.RouteTable](res.RawStruct)
	if !ok {
		return NotRead("subnet")
	}
	var ids []string
	isMain := false
	for _, assoc := range rtb.Associations {
		if assoc.SubnetId != nil && *assoc.SubnetId != "" {
			ids = append(ids, *assoc.SubnetId)
		}
		if assoc.Main != nil && *assoc.Main {
			isMain = true
		}
	}
	if !isMain {
		return namedRelated(ctx, clients, cache, "subnet", ids)
	}

	explicit := namedTargets(ctx, clients, cache, "subnet", ids)
	subnetList, subnetTrunc, err := relatedResourcesFor(ctx, clients, cache, "subnet")
	if subnetList == nil {
		return relatedAnswer("subnet", joinReads(explicit, unreadBy(err)))
	}
	rtbList, rtbTrunc, err := relatedResourcesFor(ctx, clients, cache, "rtb")
	// Which subnets fall to this table implicitly is unreadable without
	// both lists: the subnets of its VPC, and the tables that name one
	// explicitly.
	if rtbList == nil {
		return relatedAnswer("subnet", joinReads(explicit, unreadBy(err)))
	}
	var implicit []string
	for _, subnetRes := range subnetList {
		if slices.Contains(ids, subnetRes.ID) {
			continue
		}
		if slices.Contains(subnetRouteTableIDs(subnetRes.ID, subnetRes.Fields["vpc_id"], rtbList, !rtbTrunc.Any()), res.ID) {
			implicit = append(implicit, subnetRes.ID)
		}
	}
	return relatedAnswer("subnet", joinReads(explicit, relatedRead{ids: implicit, gaps: slices.Concat(subnetTrunc, rtbTrunc)}))
}

// checkRTBNAT searches the nat cache for NAT gateways referenced in this route table's routes.
// It extracts NatGatewayIds from ec2types.RouteTable.Routes[].
func checkRTBNAT(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	rtb, ok := assertStruct[ec2types.RouteTable](res.RawStruct)
	if !ok {
		return NotRead("nat")
	}
	var ids []string
	for _, route := range rtb.Routes {
		if id := routeGatewayTarget(route, "nat"); id != "" {
			ids = append(ids, id)
		}
	}
	return namedRelated(ctx, clients, cache, "nat", ids)
}

// checkRTBIGW searches the igw cache for Internet Gateways referenced in this route table's routes.
// It extracts GatewayIds from Routes[] that start with "igw-".
func checkRTBIGW(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	rtb, ok := assertStruct[ec2types.RouteTable](res.RawStruct)
	if !ok {
		return NotRead("igw")
	}
	var ids []string
	for _, route := range rtb.Routes {
		if id := routeGatewayTarget(route, "igw"); id != "" {
			ids = append(ids, id)
		}
	}
	return namedRelated(ctx, clients, cache, "igw", ids)
}

// checkRTBCFN checks EC2 RouteTable tags for aws:cloudformation:stack-name
// and matches against the CFN stack cache.
func checkRTBCFN(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	stackName := rtbCFNStackName(res)
	if stackName == "" {
		return unreadZero(res, foundNone("cfn", "stackName"))
	}

	cfnList, truncated, err := relatedResourcesFor(ctx, clients, cache, "cfn")
	if err != nil {
		return ReadFailed("cfn", err)
	}
	if cfnList == nil {
		return NotRead("cfn")
	}

	var ids []string
	for _, cfnRes := range cfnList {
		if cfnRes.ID == stackName || cfnRes.Name == stackName || cfnRes.Fields["stack_name"] == stackName {
			ids = append(ids, cfnRes.ID)
			continue
		}
		raw, ok := assertStruct[cfntypes.Stack](cfnRes.RawStruct)
		if ok && raw.StackName != nil && *raw.StackName == stackName {
			ids = append(ids, cfnRes.ID)
		}
	}
	return unreadZeroScanned(res, len(cfnList), relatedResultTrunc("cfn", ids, truncated))
}

// rtbCFNStackName extracts the aws:cloudformation:stack-name tag value from the
// route table's EC2 Tags slice.
func rtbCFNStackName(res resource.Resource) string {
	rtb, ok := assertStruct[ec2types.RouteTable](res.RawStruct)
	if !ok {
		return ""
	}
	return tagValue(rtb.Tags, "aws:cloudformation:stack-name")
}

// checkRTBVPC returns the VPC this route table belongs to.
// Reads vpc_id from Fields which is populated by the route tables fetcher.
func checkRTBVPC(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	vpcID := res.Fields["vpc_id"]
	if vpcID == "" {
		return foundNone("vpc", "vpcID")
	}
	return namedRelated(ctx, clients, cache, "vpc", []string{vpcID})
}

// checkRTBENI searches the eni cache for interfaces referenced by this route
// table's routes via Routes[].NetworkInterfaceId.
func checkRTBENI(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	rtb, ok := assertStruct[ec2types.RouteTable](res.RawStruct)
	if !ok {
		return NotRead("eni")
	}
	// RouteTable.Routes[].NetworkInterfaceId are the referenced ENIs.
	// Skip blackhole routes — the target id is stale once the ENI is gone.
	var ids []string
	for _, route := range rtb.Routes {
		if route.State == ec2types.RouteStateBlackhole {
			continue
		}
		if route.NetworkInterfaceId != nil && *route.NetworkInterfaceId != "" {
			ids = append(ids, *route.NetworkInterfaceId)
		}
	}
	return namedRelated(ctx, clients, cache, "eni", ids)
}

// checkRTBTGW searches the tgw cache for transit gateways referenced by this
// route table's routes via Routes[].TransitGatewayId.
func checkRTBTGW(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	rtb, ok := assertStruct[ec2types.RouteTable](res.RawStruct)
	if !ok {
		return NotRead("tgw")
	}
	var ids []string
	for _, route := range rtb.Routes {
		if id := routeGatewayTarget(route, "tgw"); id != "" {
			ids = append(ids, id)
		}
	}
	return namedRelated(ctx, clients, cache, "tgw", ids)
}

// checkRTBVPCE searches the vpce cache for Gateway-type VPC endpoints that
// reference this route table via VpcEndpoint.RouteTableIds.
func checkRTBVPCE(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	rtbID := res.ID
	if rtbID == "" {
		return keyMissing("vpce", "rtbID")
	}

	vpceList, truncated, err := relatedResourcesFor(ctx, clients, cache, "vpce")
	if err != nil {
		return ReadFailed("vpce", err)
	}
	if vpceList == nil {
		return NotRead("vpce")
	}
	var ids []string
	for _, vpceRes := range vpceList {
		vpceRaw, ok := assertStruct[ec2types.VpcEndpoint](vpceRes.RawStruct)
		if !ok {
			continue
		}
		if slices.Contains(vpceRaw.RouteTableIds, rtbID) {
			ids = append(ids, vpceRes.ID)
		}
	}
	return relatedResultTrunc("vpce", ids, truncated)
}
