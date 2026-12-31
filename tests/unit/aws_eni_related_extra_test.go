package unit_test

import (
	"context"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	_ "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

func TestRelated_ENI_VPC_Found(t *testing.T) {
	source := resource.Resource{
		ID:     "eni-0abc1234567890001",
		Fields: map[string]string{"vpc_id": "vpc-0a1b2c3d4e5f60001"},
	}
	checker := eniCheckerByTarget(t, "vpc")
	result := checker(context.Background(), nil, source, withRows(resource.ResourceCache{}, "vpc", "vpc-0a1b2c3d4e5f60001"))

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
	if result.ResourceIDs()[0] != "vpc-0a1b2c3d4e5f60001" {
		t.Errorf("ResourceIDs[0] = %q, want vpc-0a1b2c3d4e5f60001", result.ResourceIDs()[0])
	}
}

func TestRelated_ENI_VPC_EmptyVPCId(t *testing.T) {
	source := resource.Resource{
		ID:     "eni-0abc1234567890001",
		Fields: map[string]string{"vpc_id": ""},
	}
	checker := eniCheckerByTarget(t, "vpc")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (empty vpc_id field)", result.Count())
	}
}

func TestRelated_ENI_VPC_NoFields(t *testing.T) {
	source := resource.Resource{ID: "eni-0abc1234567890001"}
	checker := eniCheckerByTarget(t, "vpc")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (no vpc_id field)", result.Count())
	}
}

func TestRelated_ENI_Subnet_Found(t *testing.T) {
	source := resource.Resource{
		ID: "eni-0abc1234567890001",
		RawStruct: ec2types.NetworkInterface{
			NetworkInterfaceId: aws.String("eni-0abc1234567890001"),
			SubnetId:           aws.String("subnet-0abc001"),
		},
	}
	checker := eniCheckerByTarget(t, "subnet")
	result := checker(context.Background(), nil, source, withRows(resource.ResourceCache{}, "subnet", "subnet-0abc001"))

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
	if result.ResourceIDs()[0] != "subnet-0abc001" {
		t.Errorf("ResourceIDs[0] = %q, want subnet-0abc001", result.ResourceIDs()[0])
	}
}

func TestRelated_ENI_Subnet_NilSubnetId(t *testing.T) {
	source := resource.Resource{
		ID: "eni-0abc1234567890001",
		RawStruct: ec2types.NetworkInterface{
			NetworkInterfaceId: aws.String("eni-0abc1234567890001"),
			SubnetId:           nil,
		},
	}
	checker := eniCheckerByTarget(t, "subnet")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (nil SubnetId)", result.Count())
	}
}

func TestRelated_ENI_Subnet_WrongRawStruct(t *testing.T) {
	source := resource.Resource{ID: "eni-0abc1234567890001", RawStruct: "not-a-eni"}
	checker := eniCheckerByTarget(t, "subnet")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.State() != domain.RelatedUnknown {
		t.Errorf("Count = %d, want -1 (wrong RawStruct)", result.Count())
	}
}

func TestRelated_ENI_ELB_ALBDescription(t *testing.T) {
	source := resource.Resource{
		ID: "eni-0abc1234567890001",
		RawStruct: ec2types.NetworkInterface{
			NetworkInterfaceId: aws.String("eni-0abc1234567890001"),
			RequesterId:        aws.String("amazon-elb"),
			Description:        aws.String("ELB app/acme-prod-web/abcdef1234567890"),
		},
	}
	checker := eniCheckerByTarget(t, "elb")
	result := checker(context.Background(), nil, source, withRows(resource.ResourceCache{}, "elb", "acme-prod-web"))

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
	if result.ResourceIDs()[0] != "acme-prod-web" {
		t.Errorf("ResourceIDs[0] = %q, want acme-prod-web", result.ResourceIDs()[0])
	}
}

func TestRelated_ENI_ELB_NotELBOwned(t *testing.T) {
	source := resource.Resource{
		ID: "eni-0abc1234567890001",
		RawStruct: ec2types.NetworkInterface{
			NetworkInterfaceId: aws.String("eni-0abc1234567890001"),
			RequesterId:        aws.String("amazon-ec2"),
			Description:        aws.String("some other description"),
		},
	}
	checker := eniCheckerByTarget(t, "elb")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (not ELB-owned)", result.Count())
	}
}

func TestRelated_ENI_ELB_ELBOwnedNoDescription(t *testing.T) {
	source := resource.Resource{
		ID: "eni-0abc1234567890001",
		RawStruct: ec2types.NetworkInterface{
			NetworkInterfaceId: aws.String("eni-0abc1234567890001"),
			RequesterId:        aws.String("amazon-elb"),
			Description:        nil,
		},
	}
	checker := eniCheckerByTarget(t, "elb")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.State() != domain.RelatedUnknown {
		t.Errorf("Count = %d, want -1 (ELB-owned but no description)", result.Count())
	}
}

func TestRelated_ENI_ELB_DescriptionNotELBPrefix(t *testing.T) {
	source := resource.Resource{
		ID: "eni-0abc1234567890001",
		RawStruct: ec2types.NetworkInterface{
			NetworkInterfaceId: aws.String("eni-0abc1234567890001"),
			RequesterId:        aws.String("amazon-elb"),
			Description:        aws.String("internal network interface"),
		},
	}
	checker := eniCheckerByTarget(t, "elb")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (description lacks 'ELB ' prefix)", result.Count())
	}
}

func TestRelated_ENI_ELB_WrongRawStruct(t *testing.T) {
	source := resource.Resource{ID: "eni-0abc1234567890001", RawStruct: "not-a-eni"}
	checker := eniCheckerByTarget(t, "elb")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.State() != domain.RelatedUnknown {
		t.Errorf("Count = %d, want -1 (wrong RawStruct)", result.Count())
	}
}

// A Hyperplane ENI serves every function attached to its subnet with its
// exact set of security groups (docs.aws.amazon.com/lambda/latest/dg/
// configuration-vpc.html); the function its description names is one of them.
// With the function list not loaded, which functions share it is unknown.
func TestRelated_ENI_Lambda_FunctionsSharingItsSubnetAndGroups(t *testing.T) {
	source := resource.Resource{
		ID: "eni-0a1b2c3d4e5f60101",
		RawStruct: ec2types.NetworkInterface{
			NetworkInterfaceId: aws.String("eni-0a1b2c3d4e5f60101"),
			InterfaceType:      ec2types.NetworkInterfaceTypeLambda,
			RequesterId:        aws.String("123456789012:awslambda_us-east-1"),
			Description:        aws.String("AWS Lambda VPC ENI-process-orders-1a2b3c4d-5e6f-7a8b-9c0d-1e2f3a4b5c6d"),
			SubnetId:           aws.String("subnet-0a1b2c3d4e5f60001"),
			Groups:             []ec2types.GroupIdentifier{{GroupId: aws.String("sg-0a1b2c3d4e5f60001"), GroupName: aws.String("orders")}},
		},
	}
	fn := func(name string, sgs ...string) resource.Resource {
		return resource.Resource{ID: name, Name: name, RawStruct: lambdatypes.FunctionConfiguration{
			FunctionName: aws.String(name), FunctionArn: aws.String("arn:aws:lambda:us-east-1:123456789012:function:" + name),
			VpcConfig: &lambdatypes.VpcConfigResponse{SubnetIds: []string{"subnet-0a1b2c3d4e5f60001"}, SecurityGroupIds: sgs, VpcId: aws.String("vpc-0a1b2c3d4e5f60001")},
		}}
	}
	checker := eniCheckerByTarget(t, "lambda")

	if unlisted := checker(context.Background(), nil, source, resource.ResourceCache{}); unlisted.State() != domain.RelatedUnknown {
		t.Errorf("eni → lambda with no lambda list = state %v ids %v, want unknown", unlisted.State(), unlisted.ResourceIDs())
	}
	cache := resource.ResourceCache{"lambda": {Resources: []resource.Resource{
		fn("process-orders", "sg-0a1b2c3d4e5f60001"),
		fn("process-refunds", "sg-0a1b2c3d4e5f60001"),
		fn("process-payments", "sg-0a1b2c3d4e5f60001", "sg-0a1b2c3d4e5f60002"),
	}}}
	result := checker(context.Background(), nil, source, cache)
	if ids := sortedIDs(result); !slices.Equal(ids, []string{"process-orders", "process-refunds"}) {
		t.Errorf("eni → lambda = %v, want [process-orders process-refunds]", ids)
	}
}

func TestRelated_ENI_Lambda_NotLambdaOwnedReturnsZero(t *testing.T) {
	source := resource.Resource{
		ID: "eni-other-001",
		RawStruct: ec2types.NetworkInterface{
			NetworkInterfaceId: aws.String("eni-other-001"),
			RequesterId:        aws.String("amazon-ec2"),
			Description:        aws.String("primary network interface"),
		},
	}
	checker := eniCheckerByTarget(t, "lambda")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (not Lambda-owned)", result.Count())
	}
}

func TestRelated_ENI_Lambda_WrongRawStruct(t *testing.T) {
	source := resource.Resource{ID: "eni-bad", RawStruct: 42}
	checker := eniCheckerByTarget(t, "lambda")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.State() != domain.RelatedUnknown {
		t.Errorf("Count = %d, want -1 (wrong RawStruct)", result.Count())
	}
}

func TestRelated_ENI_NAT_Found(t *testing.T) {
	const eniID = "eni-0abc1234567890001"
	source := resource.Resource{
		ID: eniID,
		RawStruct: ec2types.NetworkInterface{
			NetworkInterfaceId: aws.String(eniID),
		},
	}
	natRes := resource.Resource{
		ID: "nat-0a1b2c3d4e5f60001",
		RawStruct: ec2types.NatGateway{
			NatGatewayId: aws.String("nat-0a1b2c3d4e5f60001"),
			NatGatewayAddresses: []ec2types.NatGatewayAddress{
				{NetworkInterfaceId: aws.String(eniID)},
			},
		},
	}
	cache := resource.ResourceCache{
		"nat": resource.ResourceCacheEntry{Resources: []resource.Resource{natRes}},
	}

	checker := eniCheckerByTarget(t, "nat")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
	if result.ResourceIDs()[0] != "nat-0a1b2c3d4e5f60001" {
		t.Errorf("ResourceIDs[0] = %q, want nat-0a1b2c3d4e5f60001", result.ResourceIDs()[0])
	}
}

func TestRelated_ENI_NAT_NoMatch(t *testing.T) {
	source := resource.Resource{
		ID:        "eni-0abc1234567890001",
		RawStruct: ec2types.NetworkInterface{NetworkInterfaceId: aws.String("eni-0abc1234567890001")},
	}
	natRes := resource.Resource{
		ID: "nat-other",
		RawStruct: ec2types.NatGateway{
			NatGatewayId: aws.String("nat-other"),
			NatGatewayAddresses: []ec2types.NatGatewayAddress{
				{NetworkInterfaceId: aws.String("eni-other")},
			},
		},
	}
	cache := resource.ResourceCache{
		"nat": resource.ResourceCacheEntry{Resources: []resource.Resource{natRes}},
	}

	checker := eniCheckerByTarget(t, "nat")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0", result.Count())
	}
}

func TestRelated_ENI_NAT_EmptyIDReturnsZero(t *testing.T) {
	source := resource.Resource{
		ID:        "",
		RawStruct: ec2types.NetworkInterface{},
	}
	checker := eniCheckerByTarget(t, "nat")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (empty ENI ID)", result.Count())
	}
}

func TestRelated_ENI_NAT_NilCacheNoClients(t *testing.T) {
	source := resource.Resource{
		ID:        "eni-0abc1234567890001",
		RawStruct: ec2types.NetworkInterface{NetworkInterfaceId: aws.String("eni-0abc1234567890001")},
	}
	checker := eniCheckerByTarget(t, "nat")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.State() != domain.RelatedUnknown {
		t.Errorf("Count = %d, want -1 (empty cache, nil clients)", result.Count())
	}
}

func TestRelated_ENI_VPCE_Found(t *testing.T) {
	const eniID = "eni-0abc1234567890001"
	source := resource.Resource{
		ID:        eniID,
		RawStruct: ec2types.NetworkInterface{NetworkInterfaceId: aws.String(eniID)},
	}
	vpceRes := resource.Resource{
		ID: "vpce-0a1b2c3d4e5f60001",
		RawStruct: ec2types.VpcEndpoint{
			VpcEndpointId:       aws.String("vpce-0a1b2c3d4e5f60001"),
			NetworkInterfaceIds: []string{eniID},
		},
	}
	cache := resource.ResourceCache{
		"vpce": resource.ResourceCacheEntry{Resources: []resource.Resource{vpceRes}},
	}

	checker := eniCheckerByTarget(t, "vpce")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
	if result.ResourceIDs()[0] != "vpce-0a1b2c3d4e5f60001" {
		t.Errorf("ResourceIDs[0] = %q, want vpce-0a1b2c3d4e5f60001", result.ResourceIDs()[0])
	}
}

func TestRelated_ENI_VPCE_NoMatch(t *testing.T) {
	source := resource.Resource{
		ID:        "eni-0abc1234567890001",
		RawStruct: ec2types.NetworkInterface{NetworkInterfaceId: aws.String("eni-0abc1234567890001")},
	}
	vpceRes := resource.Resource{
		ID: "vpce-other",
		RawStruct: ec2types.VpcEndpoint{
			VpcEndpointId:       aws.String("vpce-other"),
			NetworkInterfaceIds: []string{"eni-other"},
		},
	}
	cache := resource.ResourceCache{
		"vpce": resource.ResourceCacheEntry{Resources: []resource.Resource{vpceRes}},
	}

	checker := eniCheckerByTarget(t, "vpce")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0", result.Count())
	}
}

func TestRelated_ENI_VPCE_EmptyIDReturnsZero(t *testing.T) {
	source := resource.Resource{ID: "", RawStruct: ec2types.NetworkInterface{}}
	checker := eniCheckerByTarget(t, "vpce")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (empty ENI ID)", result.Count())
	}
}

func TestRelated_ENI_VPCE_NilCacheNoClients(t *testing.T) {
	source := resource.Resource{
		ID:        "eni-0abc1234567890001",
		RawStruct: ec2types.NetworkInterface{NetworkInterfaceId: aws.String("eni-0abc1234567890001")},
	}
	checker := eniCheckerByTarget(t, "vpce")
	result := checker(context.Background(), nil, source, resource.ResourceCache{})

	if result.State() != domain.RelatedUnknown {
		t.Errorf("Count = %d, want -1 (empty cache, nil clients)", result.Count())
	}
}
