package unit_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	wafv2types "github.com/aws/aws-sdk-go-v2/service/wafv2/types"
	"github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/resource"
)

// GetWebACL's Scope: "For an Amplify or Amazon Web Services Amplify Gen 3
// application, use CLOUDFRONT". Every other type of ListResourcesForWebACL is
// protected by a REGIONAL ACL. One resource of any type is an association.
func TestTquotaDev_AnyResourceTypeOfItsScopeIsAnAssociation(t *testing.T) {
	for _, rt := range append(wafv2types.ResourceType("").Values(), "") {
		t.Run(string(rt), func(t *testing.T) {
			for _, scope := range []wafv2types.Scope{wafv2types.ScopeRegional, wafv2types.ScopeCloudfront} {
				global := slices.Contains([]wafv2types.ResourceType{"AMPLIFY", "AMPLIFY_GEN_3"}, rt)
				if rt != "" && global != (scope == wafv2types.ScopeCloudfront) {
					continue
				}
				acl := tqDevACL(0)
				acl.Fields["scope"] = string(scope)
				fake := &tqDevWAF{attached: rt}
				res, err := awsclient.EnrichWAFLogging(t.Context(), &awsclient.ServiceClients{WAFv2: fake, CloudFront: &tqR2Distributions{}}, []resource.Resource{acl}, nil)
				if err != nil {
					t.Fatal(err)
				}
				if orphan := tqR2HasCode(res.Findings[acl.ID], "waf.orphan"); orphan != (rt == "") {
					t.Errorf("%s ACL: waf.orphan raised %v after %d calls", scope, orphan, fake.asked)
				}
			}
		})
	}
}

type tqR4Images struct {
	awsclient.EC2API
	err error

	mu    sync.Mutex
	asked [][]string
}

func (f *tqR4Images) DescribeImages(_ context.Context, in *ec2.DescribeImagesInput, _ ...func(*ec2.Options)) (*ec2.DescribeImagesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := in.Filters[0].Values
	f.asked = append(f.asked, ids)
	if f.err != nil {
		return nil, f.err
	}
	out := &ec2.DescribeImagesOutput{}
	for _, id := range ids {
		out.Images = append(out.Images, ec2types.Image{ImageId: aws.String(id), ImdsSupport: ec2types.ImdsSupportValuesV20})
	}
	return out, nil
}

func tqR4Template(id, image string, tokens ec2types.LaunchTemplateHttpTokensState) resource.Resource {
	return resource.Resource{ID: id, Name: id, Type: "lt", RawStruct: awsclient.LTRaw{DefaultVersion: ec2types.LaunchTemplateVersion{
		LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
			ImageId:         aws.String(image),
			MetadataOptions: &ec2types.LaunchTemplateInstanceMetadataOptions{HttpTokens: tokens},
		},
	}}}
}

// The metadata check and the deprecated-AMI check of a launch template pass
// read their images from EC2 in one request.
func TestTquotaDev_ALaunchTemplatePassReadsItsImagesOnce(t *testing.T) {
	const owned, shared, sharedToo = "ami-0a1b2c3d4e5f60001", "ami-0a1b2c3d4e5f60002", "ami-0a1b2c3d4e5f60003"
	required := ec2types.LaunchTemplateHttpTokensStateRequired
	cache := resource.ResourceCache{"ami": {Resources: []resource.Resource{{ID: owned, Type: "ami", RawStruct: ec2types.Image{ImageId: aws.String(owned)}}}}}
	denied := &smithy.OperationError{ServiceID: "EC2", OperationName: "DescribeImages", Err: &smithy.GenericAPIError{Code: "UnauthorizedOperation", Message: "not authorized"}}
	for _, tc := range []struct {
		name     string
		rows     []resource.Resource
		err      error
		want     []string
		failures int
	}{
		{"both checks need one image, denied", []resource.Resource{tqR4Template("lt-1", shared, "")}, denied, []string{shared}, 1},
		// lt-1 needs its image for the metadata check alone, lt-2 for the
		// deprecated-AMI check alone.
		{"each check needs its own", []resource.Resource{tqR4Template("lt-1", owned, ""), tqR4Template("lt-2", shared, required), tqR4Template("lt-3", sharedToo, "")}, nil, []string{owned, shared, sharedToo}, 0},
		{"no check needs one", []resource.Resource{tqR4Template("lt-1", owned, required)}, nil, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 50 {
				fake := &tqR4Images{err: tc.err}
				res, err := tqR3Enricher(t, "lt").Run(t.Context(), &awsclient.ServiceClients{EC2: fake, Region: "us-east-1"}, tc.rows, cache, false, nil)
				if (tc.want == nil) != (len(fake.asked) == 0) || len(fake.asked) > 1 || tc.want != nil && !slices.Equal(fake.asked[0], tc.want) {
					t.Fatalf("DescribeImages asked for %v, want once for %v", fake.asked, tc.want)
				}
				failures := 0
				if err != nil {
					failures = strings.Count(err.Error(), "DescribeImages")
				}
				if failures != tc.failures {
					t.Fatalf("%d failures reported, want %d: %v", failures, tc.failures, err)
				}
				if tc.err != nil && len(res.Marks["lt-1"]) != 2 {
					t.Fatalf("marks %v, want both checks marked", res.Marks)
				}
			}
		})
	}
}
