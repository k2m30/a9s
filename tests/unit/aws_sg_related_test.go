package unit_test

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	_ "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

func sgCheckerByTarget(t *testing.T, target string) resource.RelatedChecker {
	t.Helper()
	for _, def := range resource.GetRelated("sg") {
		if def.TargetType == target {
			if def.Checker == nil {
				t.Fatalf("sg related checker for %s is nil", target)
			}
			return def.Checker
		}
	}
	t.Fatalf("sg related checker for %s not found", target)
	return nil
}

func TestNavigableFields_SG_Registered(t *testing.T) {
	nav := resource.IsFieldNavigableForTest("sg", "VpcId")
	if nav == nil {
		t.Fatal("expected navigable field \"VpcId\" not found for sg")
	}
	if nav.TargetType != "vpc" {
		t.Errorf("VpcId TargetType = %q, want \"vpc\"", nav.TargetType)
	}
}

func TestRelated_SG_VPC_Found(t *testing.T) {
	source := resource.Resource{
		ID: "sg-test",
		Fields: map[string]string{
			"vpc_id": "vpc-123",
		},
	}
	cache := resource.ResourceCache{}

	checker := sgCheckerByTarget(t, "vpc")
	result := checker(context.Background(), nil, source, withRows(cache, "vpc", "vpc-123"))

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
	if len(result.ResourceIDs()) != 1 || result.ResourceIDs()[0] != "vpc-123" {
		t.Errorf("ResourceIDs = %v, want [\"vpc-123\"]", result.ResourceIDs())
	}
}

func TestRelated_SG_VPC_EmptyVpcID(t *testing.T) {
	source := resource.Resource{
		ID:     "sg-no-vpc",
		Fields: map[string]string{"vpc_id": ""},
	}
	cache := resource.ResourceCache{}

	checker := sgCheckerByTarget(t, "vpc")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0", result.Count())
	}
}

func TestRelated_SG_EC2_Found(t *testing.T) {
	source := resource.Resource{ID: "sg-test"}
	cache := resource.ResourceCache{
		"ec2": {Resources: []resource.Resource{
			{
				ID: "i-match",
				RawStruct: ec2types.Instance{
					InstanceId: aws.String("i-match"),
					SecurityGroups: []ec2types.GroupIdentifier{
						{GroupId: aws.String("sg-test"), GroupName: aws.String("test-sg")},
					},
				},
			},
		}},
	}

	checker := sgCheckerByTarget(t, "ec2")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
	if len(result.ResourceIDs()) == 0 {
		t.Error("ResourceIDs is empty, want at least one entry")
	}
}

func TestRelated_SG_EC2_NotFound(t *testing.T) {
	source := resource.Resource{ID: "sg-test"}
	cache := resource.ResourceCache{
		"ec2": {Resources: []resource.Resource{
			{
				ID: "i-nomatch",
				RawStruct: ec2types.Instance{
					InstanceId: aws.String("i-nomatch"),
					SecurityGroups: []ec2types.GroupIdentifier{
						{GroupId: aws.String("sg-other"), GroupName: aws.String("other-sg")},
					},
				},
			},
		}},
	}

	checker := sgCheckerByTarget(t, "ec2")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0", result.Count())
	}
}

func TestRelated_SG_EC2_CacheMissNoClients(t *testing.T) {
	source := resource.Resource{ID: "sg-test"}
	cache := resource.ResourceCache{}

	checker := sgCheckerByTarget(t, "ec2")
	result := checker(context.Background(), nil, source, cache)

	if result.State() != domain.RelatedUnknown {
		t.Errorf("Count = %d, want -1 (cache miss with nil clients)", result.Count())
	}
}

func TestRelated_SG_EC2_EmptySourceID(t *testing.T) {
	source := resource.Resource{ID: ""}
	cache := resource.ResourceCache{
		"ec2": {Resources: []resource.Resource{
			{
				ID: "i-any",
				RawStruct: ec2types.Instance{
					InstanceId: aws.String("i-any"),
					SecurityGroups: []ec2types.GroupIdentifier{
						{GroupId: aws.String("sg-test"), GroupName: aws.String("test-sg")},
					},
				},
			},
		}},
	}

	checker := sgCheckerByTarget(t, "ec2")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 for empty source ID", result.Count())
	}
}

func TestRelated_SG_ENI_Found(t *testing.T) {
	source := resource.Resource{ID: "sg-test"}
	cache := resource.ResourceCache{
		"eni": {Resources: []resource.Resource{
			{
				ID: "eni-match",
				RawStruct: ec2types.NetworkInterface{
					NetworkInterfaceId: aws.String("eni-match"),
					Groups: []ec2types.GroupIdentifier{
						{GroupId: aws.String("sg-test"), GroupName: aws.String("test-sg")},
					},
				},
			},
		}},
	}

	checker := sgCheckerByTarget(t, "eni")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
	if len(result.ResourceIDs()) == 0 {
		t.Error("ResourceIDs is empty, want at least one entry")
	}
}

func TestRelated_SG_ENI_NotFound(t *testing.T) {
	source := resource.Resource{ID: "sg-test"}
	cache := resource.ResourceCache{
		"eni": {Resources: []resource.Resource{
			{
				ID: "eni-nomatch",
				RawStruct: ec2types.NetworkInterface{
					NetworkInterfaceId: aws.String("eni-nomatch"),
					Groups: []ec2types.GroupIdentifier{
						{GroupId: aws.String("sg-other"), GroupName: aws.String("other-sg")},
					},
				},
			},
		}},
	}

	checker := sgCheckerByTarget(t, "eni")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0", result.Count())
	}
}

func TestRelated_SG_ENI_CacheMissNoClients(t *testing.T) {
	source := resource.Resource{ID: "sg-test"}
	cache := resource.ResourceCache{}

	checker := sgCheckerByTarget(t, "eni")
	result := checker(context.Background(), nil, source, cache)

	if result.State() != domain.RelatedUnknown {
		t.Errorf("Count = %d, want -1 (cache miss with nil clients)", result.Count())
	}
}

func TestRelated_SG_ELB_Found(t *testing.T) {
	source := resource.Resource{ID: "sg-test"}
	cache := resource.ResourceCache{
		"elb": {Resources: []resource.Resource{
			{
				ID: "arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/prod/abc",
				RawStruct: elbv2types.LoadBalancer{
					LoadBalancerArn: aws.String("arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/prod/abc"),
					SecurityGroups:  []string{"sg-test"},
				},
			},
		}},
	}

	checker := sgCheckerByTarget(t, "elb")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
	if len(result.ResourceIDs()) == 0 {
		t.Error("ResourceIDs is empty, want at least one entry")
	}
}

func TestRelated_SG_ELB_NotFound(t *testing.T) {
	source := resource.Resource{ID: "sg-test"}
	cache := resource.ResourceCache{
		"elb": {Resources: []resource.Resource{
			{
				ID: "arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/other/xyz",
				RawStruct: elbv2types.LoadBalancer{
					LoadBalancerArn: aws.String("arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/other/xyz"),
					SecurityGroups:  []string{"sg-other"},
				},
			},
		}},
	}

	checker := sgCheckerByTarget(t, "elb")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0", result.Count())
	}
}

func TestRelated_SG_ELB_CacheMissNoClients(t *testing.T) {
	source := resource.Resource{ID: "sg-test"}
	cache := resource.ResourceCache{}

	checker := sgCheckerByTarget(t, "elb")
	result := checker(context.Background(), nil, source, cache)

	if result.State() != domain.RelatedUnknown {
		t.Errorf("Count = %d, want -1 (cache miss with nil clients)", result.Count())
	}
}

func TestRelated_SG_CFN_Found(t *testing.T) {
	source := resource.Resource{
		ID: "sg-tagged",
		RawStruct: ec2types.SecurityGroup{
			GroupId: aws.String("sg-tagged"),
			Tags: []ec2types.Tag{
				{Key: aws.String("aws:cloudformation:stack-name"), Value: aws.String("my-stack")},
			},
		},
	}
	cache := resource.ResourceCache{}

	checker := sgCheckerByTarget(t, "cfn")
	result := checker(context.Background(), nil, source, withRows(cache, "cfn", "my-stack"))

	if result.Count() != 1 {
		t.Errorf("Count = %d, want 1", result.Count())
	}
	if len(result.ResourceIDs()) != 1 || result.ResourceIDs()[0] != "my-stack" {
		t.Errorf("ResourceIDs = %v, want [\"my-stack\"]", result.ResourceIDs())
	}
}

func TestRelated_SG_CFN_NoTag(t *testing.T) {
	source := resource.Resource{
		ID: "sg-untagged",
		RawStruct: ec2types.SecurityGroup{
			GroupId: aws.String("sg-untagged"),
			Tags:    []ec2types.Tag{},
		},
	}
	cache := resource.ResourceCache{}

	checker := sgCheckerByTarget(t, "cfn")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0", result.Count())
	}
}

// The sg -> sg pivot lists the groups this group's own rules name
// (IpPermissions[].UserIdGroupPairs[].GroupId), per docs/related-resources.md
// § sg.
func TestRelated_SG_SG_Found(t *testing.T) {
	source := resource.Resource{ID: "sg-source", RawStruct: ec2types.SecurityGroup{
		GroupId: aws.String("sg-source"),
		OwnerId: aws.String("123456789012"),
		IpPermissions: []ec2types.IpPermission{{
			IpProtocol:       aws.String("tcp"),
			FromPort:         aws.Int32(443),
			ToPort:           aws.Int32(443),
			UserIdGroupPairs: []ec2types.UserIdGroupPair{{GroupId: aws.String("sg-other"), UserId: aws.String("123456789012")}},
		}},
	}}
	cache := resource.ResourceCache{
		"sg": {Resources: []resource.Resource{
			{ID: "sg-other", RawStruct: ec2types.SecurityGroup{GroupId: aws.String("sg-other"), OwnerId: aws.String("123456789012")}},
			{ID: "sg-referencing", RawStruct: ec2types.SecurityGroup{
				GroupId: aws.String("sg-referencing"),
				OwnerId: aws.String("123456789012"),
				IpPermissions: []ec2types.IpPermission{{
					IpProtocol:       aws.String("tcp"),
					UserIdGroupPairs: []ec2types.UserIdGroupPair{{GroupId: aws.String("sg-source")}},
				}},
			}},
		}},
	}

	checker := sgCheckerByTarget(t, "sg")
	result := checker(context.Background(), nil, source, cache)

	if ids := result.ResourceIDs(); len(ids) != 1 || ids[0] != "sg-other" {
		t.Errorf("ResourceIDs = %v, want [sg-other]", ids)
	}
}

// Egress rules name groups too (IpPermissionsEgress[].UserIdGroupPairs).
func TestRelated_SG_SG_FoundInEgress(t *testing.T) {
	source := resource.Resource{ID: "sg-source", RawStruct: ec2types.SecurityGroup{
		GroupId: aws.String("sg-source"),
		OwnerId: aws.String("123456789012"),
		IpPermissionsEgress: []ec2types.IpPermission{{
			IpProtocol:       aws.String("-1"),
			UserIdGroupPairs: []ec2types.UserIdGroupPair{{GroupId: aws.String("sg-egress")}},
		}},
	}}
	cache := resource.ResourceCache{
		"sg": {Resources: []resource.Resource{
			{ID: "sg-egress", RawStruct: ec2types.SecurityGroup{GroupId: aws.String("sg-egress"), OwnerId: aws.String("123456789012")}},
		}},
	}

	checker := sgCheckerByTarget(t, "sg")
	result := checker(context.Background(), nil, source, cache)

	if ids := result.ResourceIDs(); len(ids) != 1 || ids[0] != "sg-egress" {
		t.Errorf("ResourceIDs = %v, want [sg-egress]", ids)
	}
}

// A rule naming the group itself (a self-referencing rule) is not another
// group.
func TestRelated_SG_SG_SkipsSelf(t *testing.T) {
	self := ec2types.SecurityGroup{
		GroupId: aws.String("sg-source"),
		OwnerId: aws.String("123456789012"),
		IpPermissions: []ec2types.IpPermission{{
			IpProtocol:       aws.String("-1"),
			UserIdGroupPairs: []ec2types.UserIdGroupPair{{GroupId: aws.String("sg-source")}},
		}},
	}
	source := resource.Resource{ID: "sg-source", RawStruct: self}
	cache := resource.ResourceCache{"sg": {Resources: []resource.Resource{source}}}

	checker := sgCheckerByTarget(t, "sg")
	result := checker(context.Background(), nil, source, cache)

	if result.State() != domain.RelatedResolved || result.Count() != 0 {
		t.Errorf("state = %v, Count = %d, want a resolved 0 (self-reference excluded)", result.State(), result.Count())
	}
}

// A group whose rules name no other group has none, whatever other groups'
// rules say about it.
func TestRelated_SG_SG_NotFound(t *testing.T) {
	source := resource.Resource{ID: "sg-source", RawStruct: ec2types.SecurityGroup{
		GroupId: aws.String("sg-source"),
		OwnerId: aws.String("123456789012"),
		IpPermissions: []ec2types.IpPermission{{
			IpProtocol: aws.String("tcp"),
			FromPort:   aws.Int32(22),
			ToPort:     aws.Int32(22),
			IpRanges:   []ec2types.IpRange{{CidrIp: aws.String("10.0.0.0/16")}},
		}},
	}}
	cache := resource.ResourceCache{
		"sg": {Resources: []resource.Resource{{
			ID: "sg-referencing",
			RawStruct: ec2types.SecurityGroup{
				GroupId: aws.String("sg-referencing"),
				IpPermissions: []ec2types.IpPermission{{
					UserIdGroupPairs: []ec2types.UserIdGroupPair{{GroupId: aws.String("sg-source")}},
				}},
			},
		}}},
	}

	checker := sgCheckerByTarget(t, "sg")
	result := checker(context.Background(), nil, source, cache)

	if result.State() != domain.RelatedResolved || result.Count() != 0 {
		t.Errorf("state = %v, Count = %d, want a resolved 0", result.State(), result.Count())
	}
}

func TestRelated_SG_SG_CacheMissNoClients(t *testing.T) {
	source := resource.Resource{ID: "sg-source"}
	cache := resource.ResourceCache{}

	checker := sgCheckerByTarget(t, "sg")
	result := checker(context.Background(), nil, source, cache)

	if result.State() != domain.RelatedUnknown {
		t.Errorf("Count = %d, want -1 (cache miss)", result.Count())
	}
}

func TestRelated_SG_SG_EmptySourceID(t *testing.T) {
	source := resource.Resource{ID: ""}
	cache := resource.ResourceCache{
		"sg": {Resources: []resource.Resource{
			{
				ID: "sg-other",
				RawStruct: ec2types.SecurityGroup{
					GroupId: aws.String("sg-other"),
					IpPermissions: []ec2types.IpPermission{
						{
							UserIdGroupPairs: []ec2types.UserIdGroupPair{
								{GroupId: aws.String("")},
							},
						},
					},
				},
			},
		}},
	}

	checker := sgCheckerByTarget(t, "sg")
	result := checker(context.Background(), nil, source, cache)

	if result.Count() != 0 {
		t.Errorf("Count = %d, want 0 (empty source ID)", result.Count())
	}
}
