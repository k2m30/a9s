// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// tgw_related.go contains related-resource checker functions for Transit Gateways.
package aws

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// checkTGWVPC calls ec2:DescribeTransitGatewayVpcAttachments filtered by the
// TGW id and collects the VpcId of each returned attachment (Pattern A —
// direct API call). The owner of a shared transit gateway is answered with the
// attachments of every account, each naming its VpcOwnerId.
func checkTGWVPC(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	raw, ok := assertStruct[ec2types.TransitGateway](res.RawStruct)
	if !ok {
		return NotRead("vpc")
	}
	tgwID := res.ID
	if tgwID == "" && raw.TransitGatewayId != nil {
		tgwID = *raw.TransitGatewayId
	}
	if tgwID == "" {
		return keyMissing("vpc", "tgwID")
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.EC2 == nil {
		return NotRead("vpc")
	}
	api, ok := c.EC2.(EC2DescribeTransitGatewayVpcAttachmentsAPI)
	if !ok {
		return NotRead("vpc")
	}
	atts, complete, err := tgwVpcAttachments(ctx, api, tgwID)
	owners := map[string]string{}
	for _, att := range atts {
		owners[aws.ToString(att.VpcId)] = aws.ToString(att.VpcOwnerId)
	}
	return relatedAnswer("vpc", joinReads(ownedTargets(ctx, clients, cache, "vpc", owners), pagedRead(complete, err)))
}

// tgwVpcAttachments walks the live VPC attachments of one transit gateway.
func tgwVpcAttachments(ctx context.Context, api EC2DescribeTransitGatewayVpcAttachmentsAPI, tgwID string) ([]ec2types.TransitGatewayVpcAttachment, bool, error) {
	atts, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]ec2types.TransitGatewayVpcAttachment, *string, error) {
		out, err := api.DescribeTransitGatewayVpcAttachments(ctx, &ec2.DescribeTransitGatewayVpcAttachmentsInput{
			Filters:   []ec2types.Filter{{Name: aws.String("transit-gateway-id"), Values: []string{tgwID}}},
			NextToken: token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.TransitGatewayVpcAttachments, out.NextToken, nil
	})
	var live []ec2types.TransitGatewayVpcAttachment
	for _, a := range atts {
		if tgwAttachmentLive(a) {
			live = append(live, a)
		}
	}
	return live, complete, err
}

// tgwAttachmentLive is the one liveness predicate over an attachment's
// TransitGatewayAttachmentState. A failing or failed attachment never carried
// traffic, a rejecting or rejected one was refused, and a deleted one is gone;
// each stays listed for a while all the same
// (https://docs.aws.amazon.com/vpc/latest/tgw/tgw-vpc-attachments.html#vpc-attachment-lifecycle).
func tgwAttachmentLive(att any) bool {
	var state ec2types.TransitGatewayAttachmentState
	switch a := att.(type) {
	case ec2types.TransitGatewayVpcAttachment:
		state = a.State
	case ec2types.TransitGatewayAttachment:
		state = a.State
	}
	switch state {
	case ec2types.TransitGatewayAttachmentStateDeleted,
		ec2types.TransitGatewayAttachmentStateFailing, ec2types.TransitGatewayAttachmentStateFailed,
		ec2types.TransitGatewayAttachmentStateRejecting, ec2types.TransitGatewayAttachmentStateRejected:
		return false
	}
	return true
}

// checkTGWRTB checks the rtb cache for route tables that have routes
// targeting this transit gateway (Pattern C).
func checkTGWRTB(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	tgwID := res.ID
	if tgwID == "" {
		return keyMissing("rtb", "tgwID")
	}

	rtbList, truncated, err := relatedResourcesFor(ctx, clients, cache, "rtb")
	if err != nil {
		return ReadFailed("rtb", err)
	}
	if rtbList == nil {
		return NotRead("rtb")
	}

	var ids []string
	for _, rtbRes := range rtbList {
		rtb, ok := assertStruct[ec2types.RouteTable](rtbRes.RawStruct)
		if !ok {
			continue
		}
		if slices.ContainsFunc(rtb.Routes, func(r ec2types.Route) bool { return routeTargetsGateway(r, tgwID) }) {
			ids = append(ids, rtbRes.ID)
		}
	}
	return relatedResultTrunc("rtb", ids, truncated)
}

// checkTGWRole offers the Transit Gateway service-linked role, which the
// account's transit gateways share.
func checkTGWRole(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	if res.ID == "" {
		return NotRead("role")
	}

	read := namedTargets(ctx, clients, cache, "role", []string{"AWSServiceRoleForVPCTransitGateway"})
	read.heuristic = true
	return relatedAnswer("role", read)
}

// checkTGWSubnet reports subnets this transit gateway is attached to via VPC
// attachments. Pattern C: one ec2:DescribeTransitGatewayVpcAttachments call
// filtered by the TGW id.
func checkTGWSubnet(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	tgwID := res.ID
	if tgwID == "" {
		return keyMissing("subnet", "tgwID")
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.EC2 == nil {
		return NotRead("subnet")
	}
	api, ok := c.EC2.(EC2DescribeTransitGatewayVpcAttachmentsAPI)
	if !ok {
		return NotRead("subnet")
	}
	atts, complete, err := tgwVpcAttachments(ctx, api, tgwID)
	owners := map[string]string{}
	for _, att := range atts {
		for _, id := range att.SubnetIds {
			owners[id] = aws.ToString(att.VpcOwnerId)
		}
	}
	return relatedAnswer("subnet", joinReads(ownedTargets(ctx, clients, cache, "subnet", owners), pagedRead(complete, err)))
}
