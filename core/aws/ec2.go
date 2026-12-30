// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// FetchEC2InstancesPage calls the EC2 DescribeInstances API and returns
// a single page of instances. Pass an empty continuationToken for the first page.
func FetchEC2InstancesPage(ctx context.Context, api EC2FetchInstancesAPI, continuationToken string) (resource.FetchResult, error) {
	input := &ec2.DescribeInstancesInput{
		MaxResults: aws.Int32(DefaultPageSize),
	}
	if continuationToken != "" {
		input.NextToken = &continuationToken
	}

	output, err := api.DescribeInstances(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("fetching EC2 instances: %w", err)
	}

	var resources []resource.Resource
	for _, reservation := range output.Reservations {
		for _, inst := range reservation.Instances {
			resources = append(resources, ec2InstanceToResource(inst))
		}
	}

	statusErr := enrichEC2StatusChecks(ctx, api, resources)

	nextToken := ""
	isTruncated := false
	if output.NextToken != nil {
		nextToken = *output.NextToken
		isTruncated = true
	}

	totalHint := len(resources)
	if isTruncated {
		totalHint = -1
	}

	return resource.FetchResult{
		Resources: resources,
		Pagination: &resource.PaginationMeta{
			IsTruncated: isTruncated,
			NextToken:   nextToken,
			PageSize:    len(resources),
			TotalHint:   totalHint,
		},
	}, statusErr
}

// ec2InstanceGone reads the ec2 state table, so the pivots below and the
// posture rules agree on which instances are still there.
func ec2InstanceGone(state string) bool {
	return !LifecycleClassOf("ec2", state).Live()
}

// ec2InstanceLive is ec2InstanceGone over the SDK struct, for the pivots
// that count an instance as a node or member: a shutting-down instance "is
// preparing to be terminated", and a terminated one "remains visible ... for a
// short while" with its tags
// (https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2-instance-lifecycle.html).
func ec2InstanceLive(inst ec2types.Instance) bool {
	return inst.State == nil || !ec2InstanceGone(string(inst.State.Name))
}

// liveInstanceStates is every instance-state-name ec2InstanceGone keeps, for
// a DescribeInstances filter.
func liveInstanceStates() []string {
	var live []string
	for _, s := range ec2types.InstanceStateName("").Values() {
		if !ec2InstanceGone(string(s)) {
			live = append(live, string(s))
		}
	}
	return live
}

// ec2InstanceToResource builds the canonical EC2 instance Resource (same
// Fields keys, Findings rules) from one SDK Instance — shared by
// FetchEC2InstancesPage and FetchEC2InstancesByIDs so the two paths can
// never drift in shape (mirrors ami.go's imageResource /
// FetchAMIsPage+FetchAMIsByIDs convention).
func ec2InstanceToResource(inst ec2types.Instance) resource.Resource {
	instanceID := ""
	if inst.InstanceId != nil {
		instanceID = *inst.InstanceId
	}

	name := ""
	for _, tag := range inst.Tags {
		if tag.Key != nil && *tag.Key == "Name" {
			if tag.Value != nil {
				name = *tag.Value
			}
			break
		}
	}

	state := ""
	if inst.State != nil {
		state = string(inst.State.Name)
	}
	instanceType := string(inst.InstanceType)

	privateIP := ""
	if inst.PrivateIpAddress != nil {
		privateIP = *inst.PrivateIpAddress
	}

	publicIP := ""
	if inst.PublicIpAddress != nil {
		publicIP = *inst.PublicIpAddress
	}

	// EC2 sets Ipv6Address only for an address flagged primary; an instance
	// can hold IPv6 addresses on its interfaces without one.
	ipv6 := aws.ToString(inst.Ipv6Address)
	for _, eni := range inst.NetworkInterfaces {
		if ipv6 == "" && len(eni.Ipv6Addresses) > 0 {
			ipv6 = aws.ToString(eni.Ipv6Addresses[0].Ipv6Address)
		}
	}

	launchTime := ""
	if inst.LaunchTime != nil {
		launchTime = domain.TimeValue(*inst.LaunchTime)
	}

	lifecycle := "on-demand"
	if inst.InstanceLifecycle != "" {
		lifecycle = string(inst.InstanceLifecycle)
	}

	imageID := ""
	if inst.ImageId != nil {
		imageID = *inst.ImageId
	}
	vpcID := ""
	if inst.VpcId != nil {
		vpcID = *inst.VpcId
	}

	stateReasonCode := ""
	if inst.StateReason != nil && inst.StateReason.Code != nil {
		stateReasonCode = *inst.StateReason.Code
	}

	r := resource.Resource{
		ID:   instanceID,
		Name: name,
		Fields: map[string]string{
			"instance_id":       instanceID,
			"name":              name,
			"state":             state,
			"type":              instanceType,
			"private_ip":        privateIP,
			"public_ip":         publicIP,
			"ipv6_address":      ipv6,
			"launch_time":       launchTime,
			"lifecycle":         lifecycle,
			"image_id":          imageID,
			"vpc_id":            vpcID,
			"state_reason_code": stateReasonCode,
		},
		RawStruct: inst,
	}

	var posture []domain.Finding
	if strings.HasPrefix(stateReasonCode, "Server.") {
		posture = append(posture, wave1Finding(CodeEC2StateStoppedServer))
	}
	// HttpEndpoint == disabled means the metadata service is unreachable
	// entirely; HttpTokens is moot and produces no signal regardless of its
	// value.
	if inst.MetadataOptions != nil && inst.MetadataOptions.HttpTokens == ec2types.HttpTokensStateOptional &&
		inst.MetadataOptions.HttpEndpoint != ec2types.InstanceMetadataEndpointStateDisabled {
		posture = append(posture, wave1Finding(CodeEC2IMDSv1Allowed))
	}
	if publicIP != "" {
		posture = append(posture, wave1Finding(CodeEC2PublicIP))
	}
	r = withWave1(r, withState("ec2", state, posture)...)
	if hasFinding(r.Findings, CodeEC2IMDSv1Allowed) {
		addWave1Rows(&r, CodeEC2IMDSv1Allowed, domain.DetailRow{Label: "Metadata tokens", Value: "optional", Tier: "~"})
	}
	if hasFinding(r.Findings, CodeEC2PublicIP) {
		addWave1Rows(&r, CodeEC2PublicIP, domain.DetailRow{Label: "Public address", Value: publicIP, Tier: "~"})
	}
	return r
}

// enrichEC2StatusChecks calls DescribeInstanceStatus for the page's resources
// and merges system_status/instance_status into each resource's Fields map. An
// instance whose status was not read keeps its row, and is a failure of the
// page's.
func enrichEC2StatusChecks(ctx context.Context, api EC2DescribeInstanceStatusAPI, resources []resource.Resource) error {
	ids := make([]string, 0, len(resources))
	for _, r := range resources {
		if r.ID != "" {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}

	statusMap := make(map[string][2]string, len(ids))
	var failures []Failure

	// DescribeInstanceStatus accepts max 100 IDs per call.
	const batchSize = 100
	for _, got := range readEach(ctx, slices.Collect(slices.Chunk(ids, batchSize)), func(ctx context.Context, batch []string) (*ec2.DescribeInstanceStatusOutput, error) {
		return api.DescribeInstanceStatus(ctx, &ec2.DescribeInstanceStatusInput{
			InstanceIds:         batch,
			IncludeAllInstances: aws.Bool(true),
		})
	}) {
		if got.err != nil {
			for _, id := range got.item {
				failures = append(failures, FailedCall(id, got.err))
			}
			continue
		}

		for _, s := range got.answer.InstanceStatuses {
			if s.InstanceId == nil {
				continue
			}
			sysStatus := ""
			instStatus := ""
			if s.SystemStatus != nil {
				sysStatus = string(s.SystemStatus.Status)
			}
			if s.InstanceStatus != nil {
				instStatus = string(s.InstanceStatus.Status)
			}
			statusMap[*s.InstanceId] = [2]string{sysStatus, instStatus}
		}
	}

	for i, r := range resources {
		if pair, ok := statusMap[r.ID]; ok {
			if resources[i].Fields == nil {
				resources[i].Fields = make(map[string]string)
			}
			sysStatus := pair[0]
			instStatus := pair[1]
			if sysStatus != "" {
				resources[i].Fields["system_status"] = sysStatus
			}
			if instStatus != "" {
				resources[i].Fields["instance_status"] = instStatus
			}
		}
	}
	return AggregateFailures("ec2: DescribeInstanceStatus", failures, len(ids))
}
