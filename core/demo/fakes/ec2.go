// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package fakes provides in-process fake implementations of AWS service
// interfaces for use in demo mode and tests.
package fakes

import (
	"context"
	"encoding/base64"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/demo/fixtures"
)

// demoUserData is a short, realistic cloud-init bootstrap script returned by
// DescribeInstanceAttribute for every fixture instance, base64-encoded to
// match the real API's on-the-wire shape.
const demoUserData = `#!/bin/bash
set -euo pipefail
yum update -y
amazon-linux-extras install -y docker
systemctl enable --now docker
`

// EC2Fake implements aws.EC2API against fixture data loaded at construction time.
type EC2Fake struct {
	fix     *fixtures.EC2Fixtures
	lt      *fixtures.LTFixtures
	vpcPeer *fixtures.VpcPeerFixtures
}

// NewEC2 constructs an EC2Fake backed by fixture data from the fixtures package.
func NewEC2() *EC2Fake {
	return &EC2Fake{fix: fixtures.NewEC2Fixtures(), lt: fixtures.NewLTFixtures(), vpcPeer: fixtures.NewVpcPeerFixtures()}
}

// DescribeInstances honours the tag:<key> and instance-state-name filters the
// way AWS does — every filter must hold, any of its values may — so a read
// that asks for one cluster's nodes is not handed the whole account's.
func (f *EC2Fake) DescribeInstances(_ context.Context, input *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	if input == nil || len(input.Filters) == 0 {
		return &ec2.DescribeInstancesOutput{Reservations: f.fix.Reservations}, nil
	}
	for _, filter := range input.Filters {
		if name := aws.ToString(filter.Name); name != "instance-state-name" && !strings.HasPrefix(name, "tag:") {
			return nil, &smithy.GenericAPIError{Code: "InvalidParameterValue", Message: "demo DescribeInstances does not model the filter " + name}
		}
	}
	var out []ec2types.Reservation
	for _, r := range f.fix.Reservations {
		var kept []ec2types.Instance
		for _, inst := range r.Instances {
			if instanceMatches(inst, input.Filters) {
				kept = append(kept, inst)
			}
		}
		if len(kept) > 0 {
			r.Instances = kept
			out = append(out, r)
		}
	}
	return &ec2.DescribeInstancesOutput{Reservations: out}, nil
}

func instanceMatches(inst ec2types.Instance, filters []ec2types.Filter) bool {
	for _, filter := range filters {
		name := aws.ToString(filter.Name)
		if name == "instance-state-name" {
			if inst.State == nil || !slices.Contains(filter.Values, string(inst.State.Name)) {
				return false
			}
			continue
		}
		key := strings.TrimPrefix(name, "tag:")
		if !slices.ContainsFunc(inst.Tags, func(t ec2types.Tag) bool {
			return aws.ToString(t.Key) == key && slices.Contains(filter.Values, aws.ToString(t.Value))
		}) {
			return false
		}
	}
	return true
}

func (f *EC2Fake) DescribeInstanceStatus(_ context.Context, input *ec2.DescribeInstanceStatusInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstanceStatusOutput, error) {
	if len(input.InstanceIds) == 0 {
		return &ec2.DescribeInstanceStatusOutput{InstanceStatuses: f.fix.InstanceStatuses}, nil
	}
	want := make(map[string]struct{}, len(input.InstanceIds))
	for _, id := range input.InstanceIds {
		want[id] = struct{}{}
	}
	var out []ec2types.InstanceStatus
	for _, s := range f.fix.InstanceStatuses {
		if s.InstanceId == nil {
			continue
		}
		if _, ok := want[*s.InstanceId]; ok {
			out = append(out, s)
		}
	}
	return &ec2.DescribeInstanceStatusOutput{InstanceStatuses: out}, nil
}

func (f *EC2Fake) DescribeVpcs(_ context.Context, _ *ec2.DescribeVpcsInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcsOutput, error) {
	return &ec2.DescribeVpcsOutput{Vpcs: f.fix.Vpcs}, nil
}

func (f *EC2Fake) DescribeVpcAttribute(_ context.Context, input *ec2.DescribeVpcAttributeInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcAttributeOutput, error) {
	id := aws.ToString(input.VpcId)
	if !slices.ContainsFunc(f.fix.Vpcs, func(v ec2types.Vpc) bool { return aws.ToString(v.VpcId) == id }) {
		return nil, &smithy.GenericAPIError{Code: "InvalidVpcID.NotFound", Message: "The vpc ID '" + id + "' does not exist", Fault: smithy.FaultClient}
	}
	out := &ec2.DescribeVpcAttributeOutput{VpcId: input.VpcId}
	switch input.Attribute {
	case ec2types.VpcAttributeNameEnableDnsSupport:
		out.EnableDnsSupport = &ec2types.AttributeBooleanValue{Value: aws.Bool(true)}
	case ec2types.VpcAttributeNameEnableDnsHostnames:
		out.EnableDnsHostnames = &ec2types.AttributeBooleanValue{Value: aws.Bool(!slices.Contains(f.fix.VPCsWithoutDNSHostnames, id))}
	default:
		return nil, &smithy.GenericAPIError{Code: "InvalidParameterValue", Message: "Value (" + string(input.Attribute) + ") for parameter attribute is invalid", Fault: smithy.FaultClient}
	}
	return out, nil
}

func (f *EC2Fake) DescribeSecurityGroups(_ context.Context, _ *ec2.DescribeSecurityGroupsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSecurityGroupsOutput, error) {
	return &ec2.DescribeSecurityGroupsOutput{SecurityGroups: f.fix.SecurityGroups}, nil
}

// DescribeSubnets honours the vpc-id filter the way AWS does. Answering with
// every subnet regardless would hand each VPC the whole account's subnet ids,
// and a check that reads them — the flow-log scope, for one — would then see
// another VPC's coverage as its own.
func (f *EC2Fake) DescribeSubnets(_ context.Context, input *ec2.DescribeSubnetsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSubnetsOutput, error) {
	var wanted map[string]bool
	if input != nil {
		for _, filter := range input.Filters {
			if filter.Name != nil && *filter.Name == "vpc-id" {
				wanted = toSet(filter.Values)
			}
		}
	}
	if len(wanted) == 0 {
		return &ec2.DescribeSubnetsOutput{Subnets: f.fix.Subnets}, nil
	}
	var out []ec2types.Subnet
	for _, sn := range f.fix.Subnets {
		if sn.VpcId != nil && wanted[*sn.VpcId] {
			out = append(out, sn)
		}
	}
	return &ec2.DescribeSubnetsOutput{Subnets: out}, nil
}

func (f *EC2Fake) DescribeRouteTables(_ context.Context, _ *ec2.DescribeRouteTablesInput, _ ...func(*ec2.Options)) (*ec2.DescribeRouteTablesOutput, error) {
	return &ec2.DescribeRouteTablesOutput{RouteTables: f.fix.RouteTables}, nil
}

func (f *EC2Fake) DescribeVpcPeeringConnections(_ context.Context, _ *ec2.DescribeVpcPeeringConnectionsInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcPeeringConnectionsOutput, error) {
	return &ec2.DescribeVpcPeeringConnectionsOutput{VpcPeeringConnections: f.vpcPeer.Connections}, nil
}

func (f *EC2Fake) DescribeNatGateways(_ context.Context, _ *ec2.DescribeNatGatewaysInput, _ ...func(*ec2.Options)) (*ec2.DescribeNatGatewaysOutput, error) {
	return &ec2.DescribeNatGatewaysOutput{NatGateways: f.fix.NatGateways}, nil
}

func (f *EC2Fake) DescribeInternetGateways(_ context.Context, _ *ec2.DescribeInternetGatewaysInput, _ ...func(*ec2.Options)) (*ec2.DescribeInternetGatewaysOutput, error) {
	return &ec2.DescribeInternetGatewaysOutput{InternetGateways: f.fix.InternetGateways}, nil
}

func (f *EC2Fake) DescribeAddresses(_ context.Context, _ *ec2.DescribeAddressesInput, _ ...func(*ec2.Options)) (*ec2.DescribeAddressesOutput, error) {
	return &ec2.DescribeAddressesOutput{Addresses: f.fix.Addresses}, nil
}

func (f *EC2Fake) DescribeTransitGateways(_ context.Context, _ *ec2.DescribeTransitGatewaysInput, _ ...func(*ec2.Options)) (*ec2.DescribeTransitGatewaysOutput, error) {
	return &ec2.DescribeTransitGatewaysOutput{TransitGateways: f.fix.TransitGateways}, nil
}

// DescribeTransitGatewayAttachments filters by transit-gateway-id, resource-id
// and resource-type when those filters are present (matching the live
// checkTGWVPC and checkVPCTGW call patterns).
func (f *EC2Fake) DescribeTransitGatewayAttachments(_ context.Context, input *ec2.DescribeTransitGatewayAttachmentsInput, _ ...func(*ec2.Options)) (*ec2.DescribeTransitGatewayAttachmentsOutput, error) {
	if len(input.Filters) == 0 {
		return &ec2.DescribeTransitGatewayAttachmentsOutput{TransitGatewayAttachments: f.fix.TGWAttachments}, nil
	}

	var tgwIDs, resourceIDs, resourceTypes []string
	for _, filter := range input.Filters {
		if filter.Name == nil {
			continue
		}
		switch *filter.Name {
		case "transit-gateway-id":
			tgwIDs = filter.Values
		case "resource-id":
			resourceIDs = filter.Values
		case "resource-type":
			resourceTypes = filter.Values
		}
	}

	tgwSet := toSet(tgwIDs)
	ridSet := toSet(resourceIDs)
	rtSet := toSet(resourceTypes)

	var out []ec2types.TransitGatewayAttachment
	for _, att := range f.fix.TGWAttachments {
		if len(tgwSet) > 0 {
			if att.TransitGatewayId == nil || !tgwSet[*att.TransitGatewayId] {
				continue
			}
		}
		if len(ridSet) > 0 {
			if att.ResourceId == nil || !ridSet[*att.ResourceId] {
				continue
			}
		}
		if len(rtSet) > 0 {
			if !rtSet[string(att.ResourceType)] {
				continue
			}
		}
		out = append(out, att)
	}
	return &ec2.DescribeTransitGatewayAttachmentsOutput{TransitGatewayAttachments: out}, nil
}

func (f *EC2Fake) DescribeVpcEndpoints(_ context.Context, _ *ec2.DescribeVpcEndpointsInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcEndpointsOutput, error) {
	return &ec2.DescribeVpcEndpointsOutput{VpcEndpoints: f.fix.VpcEndpoints}, nil
}

// DescribeNetworkInterfaces filters by description and group-id when those
// filters are present (matching the checkDBIENI call pattern). AWS matches
// group-id against any of the interface's security groups.
func (f *EC2Fake) DescribeNetworkInterfaces(_ context.Context, input *ec2.DescribeNetworkInterfacesInput, _ ...func(*ec2.Options)) (*ec2.DescribeNetworkInterfacesOutput, error) {
	if len(input.Filters) == 0 {
		return &ec2.DescribeNetworkInterfacesOutput{NetworkInterfaces: f.fix.NetworkInterfaces}, nil
	}

	var descriptions, groupIDs []string
	for _, filter := range input.Filters {
		if filter.Name == nil {
			continue
		}
		switch *filter.Name {
		case "description":
			descriptions = filter.Values
		case "group-id":
			groupIDs = filter.Values
		}
	}

	descSet := toSet(descriptions)
	groupSet := toSet(groupIDs)

	var out []ec2types.NetworkInterface
	for _, ni := range f.fix.NetworkInterfaces {
		if len(descSet) > 0 {
			if ni.Description == nil || !descSet[*ni.Description] {
				continue
			}
		}
		if len(groupSet) > 0 && !slices.ContainsFunc(ni.Groups, func(g ec2types.GroupIdentifier) bool {
			return g.GroupId != nil && groupSet[*g.GroupId]
		}) {
			continue
		}
		out = append(out, ni)
	}
	return &ec2.DescribeNetworkInterfacesOutput{NetworkInterfaces: out}, nil
}

func (f *EC2Fake) DescribeVolumes(_ context.Context, _ *ec2.DescribeVolumesInput, _ ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error) {
	return &ec2.DescribeVolumesOutput{Volumes: f.fix.Volumes}, nil
}

// DescribeSnapshots honours RestorableByUserIds, the filter the ebs-snap
// Wave-2 enricher uses to ask, in one account-wide call, which snapshots are
// restorable by everyone. Without it the caller would see every snapshot as
// public.
func (f *EC2Fake) DescribeSnapshots(_ context.Context, input *ec2.DescribeSnapshotsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSnapshotsOutput, error) {
	if input == nil || !slices.Contains(input.RestorableByUserIds, "all") {
		return &ec2.DescribeSnapshotsOutput{Snapshots: f.fix.Snapshots}, nil
	}
	public := toSet(f.fix.PublicSnapshotIDs)
	var out []ec2types.Snapshot
	for _, snap := range f.fix.Snapshots {
		if snap.SnapshotId != nil && public[*snap.SnapshotId] {
			out = append(out, snap)
		}
	}
	return &ec2.DescribeSnapshotsOutput{Snapshots: out}, nil
}

// GetEbsEncryptionByDefault answers that the demo Region does not encrypt new
// EBS volumes by default, so a launch template's explicit Encrypted=false
// stands.
func (f *EC2Fake) GetEbsEncryptionByDefault(_ context.Context, _ *ec2.GetEbsEncryptionByDefaultInput, _ ...func(*ec2.Options)) (*ec2.GetEbsEncryptionByDefaultOutput, error) {
	return &ec2.GetEbsEncryptionByDefaultOutput{EbsEncryptionByDefault: aws.Bool(false)}, nil
}

func (f *EC2Fake) GetSnapshotBlockPublicAccessState(_ context.Context, _ *ec2.GetSnapshotBlockPublicAccessStateInput, _ ...func(*ec2.Options)) (*ec2.GetSnapshotBlockPublicAccessStateOutput, error) {
	return &ec2.GetSnapshotBlockPublicAccessStateOutput{State: fixtures.EBSSnapshotBlockState, ManagedBy: ec2types.ManagedByAccount}, nil
}

func (f *EC2Fake) DescribeVpcBlockPublicAccessOptions(_ context.Context, _ *ec2.DescribeVpcBlockPublicAccessOptionsInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcBlockPublicAccessOptionsOutput, error) {
	opts := fixtures.VPCBlockPublicAccess
	return &ec2.DescribeVpcBlockPublicAccessOptionsOutput{VpcBlockPublicAccessOptions: &opts}, nil
}

func (f *EC2Fake) DescribeVpcBlockPublicAccessExclusions(_ context.Context, _ *ec2.DescribeVpcBlockPublicAccessExclusionsInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcBlockPublicAccessExclusionsOutput, error) {
	return &ec2.DescribeVpcBlockPublicAccessExclusionsOutput{VpcBlockPublicAccessExclusions: slices.Clone(fixtures.VPCBlockPublicAccessExclusions)}, nil
}

// GetInstanceMetadataDefaults answers that the demo account states no
// account-level instance metadata defaults, so launch settings and AMIs
// decide.
func (f *EC2Fake) GetInstanceMetadataDefaults(_ context.Context, _ *ec2.GetInstanceMetadataDefaultsInput, _ ...func(*ec2.Options)) (*ec2.GetInstanceMetadataDefaultsOutput, error) {
	return &ec2.GetInstanceMetadataDefaultsOutput{AccountLevel: &ec2types.InstanceMetadataDefaultsResponse{}}, nil
}

func (f *EC2Fake) DescribeImages(_ context.Context, input *ec2.DescribeImagesInput, _ ...func(*ec2.Options)) (*ec2.DescribeImagesOutput, error) {
	ids := input.ImageIds
	for _, flt := range input.Filters {
		if aws.ToString(flt.Name) == "image-id" {
			ids = append(slices.Clone(ids), flt.Values...)
		}
	}
	if len(ids) == 0 {
		return &ec2.DescribeImagesOutput{Images: f.fix.Images}, nil
	}
	want := toSet(ids)
	var out []ec2types.Image
	for _, img := range f.fix.Images {
		if img.ImageId != nil && want[*img.ImageId] {
			out = append(out, img)
		}
	}
	return &ec2.DescribeImagesOutput{Images: out}, nil
}

// DescribeVolumeStatus backs the Wave 2 EnrichEBSVolumeStatus enrichment
// (ebs.volume-io-degraded). Filters fixture statuses by VolumeIds when given,
// matching DescribeInstanceStatus's filter-or-all-on-empty convention.
func (f *EC2Fake) DescribeVolumeStatus(_ context.Context, input *ec2.DescribeVolumeStatusInput, _ ...func(*ec2.Options)) (*ec2.DescribeVolumeStatusOutput, error) {
	if input == nil || len(input.VolumeIds) == 0 {
		return &ec2.DescribeVolumeStatusOutput{VolumeStatuses: f.fix.VolumeStatuses}, nil
	}
	want := make(map[string]struct{}, len(input.VolumeIds))
	for _, id := range input.VolumeIds {
		want[id] = struct{}{}
	}
	var out []ec2types.VolumeStatusItem
	for _, s := range f.fix.VolumeStatuses {
		if s.VolumeId == nil {
			continue
		}
		if _, ok := want[*s.VolumeId]; ok {
			out = append(out, s)
		}
	}
	return &ec2.DescribeVolumeStatusOutput{VolumeStatuses: out}, nil
}

// DescribeFlowLogs filters the fixture-registered FlowLogsByResourceID map by
// the "resource-id" filter value. Required for the vpce:logs related-panel
// pivot (checkVPCELogs).
func (f *EC2Fake) DescribeFlowLogs(_ context.Context, input *ec2.DescribeFlowLogsInput, _ ...func(*ec2.Options)) (*ec2.DescribeFlowLogsOutput, error) {
	if input == nil {
		return &ec2.DescribeFlowLogsOutput{}, nil
	}
	for _, filter := range input.Filter {
		if filter.Name == nil || *filter.Name != "resource-id" {
			continue
		}
		var out []ec2types.FlowLog
		for _, resourceID := range filter.Values {
			out = append(out, f.fix.FlowLogsByResourceID[resourceID]...)
		}
		return &ec2.DescribeFlowLogsOutput{FlowLogs: out}, nil
	}
	return &ec2.DescribeFlowLogsOutput{}, nil
}

// DescribeTransitGatewayVpcAttachments filters the shared TGWAttachments
// fixture data by transit-gateway-id, mirroring DescribeTransitGatewayAttachments
// above. Backs the tgw→vpc and tgw→subnet related-panel pivots (checkTGWVPC /
// checkTGWSubnet), which call this API directly.
func (f *EC2Fake) DescribeTransitGatewayVpcAttachments(_ context.Context, input *ec2.DescribeTransitGatewayVpcAttachmentsInput, _ ...func(*ec2.Options)) (*ec2.DescribeTransitGatewayVpcAttachmentsOutput, error) {
	var tgwIDs []string
	for _, filter := range input.Filters {
		if filter.Name != nil && *filter.Name == "transit-gateway-id" {
			tgwIDs = filter.Values
		}
	}
	tgwSet := toSet(tgwIDs)

	var out []ec2types.TransitGatewayVpcAttachment
	for _, att := range f.fix.TGWAttachments {
		if att.ResourceType != ec2types.TransitGatewayAttachmentResourceTypeVpc {
			continue
		}
		if len(tgwSet) > 0 && (att.TransitGatewayId == nil || !tgwSet[*att.TransitGatewayId]) {
			continue
		}
		out = append(out, ec2types.TransitGatewayVpcAttachment{
			TransitGatewayAttachmentId: att.TransitGatewayAttachmentId,
			TransitGatewayId:           att.TransitGatewayId,
			VpcId:                      att.ResourceId,
			State:                      att.State,
			SubnetIds:                  f.fix.TGWVpcAttachmentSubnets[aws.ToString(att.TransitGatewayAttachmentId)],
			CreationTime:               att.CreationTime,
			Tags:                       att.Tags,
		})
	}
	return &ec2.DescribeTransitGatewayVpcAttachmentsOutput{TransitGatewayVpcAttachments: out}, nil
}

// DescribeTransitGatewayRouteTables is a no-op stub satisfying EC2DescribeTransitGatewayRouteTablesAPI.
func (f *EC2Fake) DescribeTransitGatewayRouteTables(_ context.Context, _ *ec2.DescribeTransitGatewayRouteTablesInput, _ ...func(*ec2.Options)) (*ec2.DescribeTransitGatewayRouteTablesOutput, error) {
	return &ec2.DescribeTransitGatewayRouteTablesOutput{}, nil
}

// DescribeLaunchTemplates returns the lt.go fixture list. No caller sets
// LaunchTemplateIds/LaunchTemplateNames, so this is unconditional.
func (f *EC2Fake) DescribeLaunchTemplates(_ context.Context, _ *ec2.DescribeLaunchTemplatesInput, _ ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplatesOutput, error) {
	return &ec2.DescribeLaunchTemplatesOutput{LaunchTemplates: f.lt.LaunchTemplates}, nil
}

// DescribeLaunchTemplateVersions returns the "$Default" version fixture for
// the requested LaunchTemplateId (lt.go's DefaultVersions map). Unknown ids
// return an empty result, matching DescribeImages's not-found-is-empty
// convention.
func (f *EC2Fake) DescribeLaunchTemplateVersions(_ context.Context, input *ec2.DescribeLaunchTemplateVersionsInput, _ ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplateVersionsOutput, error) {
	if input == nil || input.LaunchTemplateId == nil {
		return &ec2.DescribeLaunchTemplateVersionsOutput{}, nil
	}
	version, ok := f.lt.DefaultVersions[*input.LaunchTemplateId]
	if !ok {
		return &ec2.DescribeLaunchTemplateVersionsOutput{}, nil
	}
	return &ec2.DescribeLaunchTemplateVersionsOutput{
		LaunchTemplateVersions: []ec2types.LaunchTemplateVersion{version},
	}, nil
}

// DescribeInstanceAttribute backs the on-demand ec2 detail enricher
// (enrichEc2). Only the UserData attribute is modeled — the only one a9s
// requests. Returns the same demoUserData script, base64-encoded, for any
// InstanceId.
func (f *EC2Fake) DescribeInstanceAttribute(_ context.Context, input *ec2.DescribeInstanceAttributeInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstanceAttributeOutput, error) {
	if input == nil {
		return &ec2.DescribeInstanceAttributeOutput{}, nil
	}
	// The instance is checked before the attribute: an id the account does not
	// hold is not found whichever attribute was asked for.
	if id := aws.ToString(input.InstanceId); !f.hasInstance(id) {
		return nil, &smithy.GenericAPIError{
			Code:    "InvalidInstanceID.NotFound",
			Message: "The instance ID '" + id + "' does not exist",
			Fault:   smithy.FaultClient,
		}
	}
	if input.Attribute != ec2types.InstanceAttributeNameUserData {
		return &ec2.DescribeInstanceAttributeOutput{}, nil
	}
	script := demoUserData
	if custom, ok := f.fix.UserDataByInstanceID[aws.ToString(input.InstanceId)]; ok {
		script = custom
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(script))
	return &ec2.DescribeInstanceAttributeOutput{
		InstanceId: input.InstanceId,
		UserData:   &ec2types.AttributeValue{Value: &encoded},
	}, nil
}

// toSet converts a string slice into a lookup map.
func toSet(ss []string) map[string]bool {
	m := make(map[string]bool, len(ss))
	for _, s := range ss {
		m[s] = true
	}
	return m
}

// validateARN returns an error when val is set but does not look like an AWS ARN.
// Accepts the three standard AWS partition prefixes: arn:aws:, arn:aws-us-gov:, arn:aws-cn:.
// Returns nil when val is empty (caller is responsible for nil-guarding the pointer).
func validateARN(val string) error {
	if val == "" {
		return nil
	}
	if len(val) >= 8 && val[:8] == "arn:aws:" {
		return nil
	}
	if len(val) >= 16 && val[:16] == "arn:aws-us-gov:" {
		return nil
	}
	if len(val) >= 11 && val[:11] == "arn:aws-cn:" {
		return nil
	}
	return &smithy.GenericAPIError{
		Code:    "ValidationError",
		Message: "'" + val + "' is not a valid ARN",
	}
}

// hasInstance reports whether the fixtures register this instance id, across
// every reservation the account holds.
func (f *EC2Fake) hasInstance(id string) bool {
	return slices.ContainsFunc(f.fix.Reservations, func(r ec2types.Reservation) bool {
		return slices.ContainsFunc(r.Instances, func(i ec2types.Instance) bool {
			return aws.ToString(i.InstanceId) == id
		})
	})
}
