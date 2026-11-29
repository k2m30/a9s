package unit

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/codebuild"
	cbtypes "github.com/aws/aws-sdk-go-v2/service/codebuild/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/resource"
)

type t7bASGLaunchFake struct {
	awsclient.ASGAPI
	mu    sync.Mutex
	asked []string
	// dropped names are left out of the answer, as for a configuration deleted after the list call.
	dropped map[string]bool
}

func (f *t7bASGLaunchFake) DescribeLaunchConfigurations(_ context.Context, in *autoscaling.DescribeLaunchConfigurationsInput, _ ...func(*autoscaling.Options)) (*autoscaling.DescribeLaunchConfigurationsOutput, error) {
	f.mu.Lock()
	f.asked = append(f.asked, in.LaunchConfigurationNames...)
	f.mu.Unlock()
	out := &autoscaling.DescribeLaunchConfigurationsOutput{}
	for _, n := range in.LaunchConfigurationNames {
		if f.dropped[n] {
			continue
		}
		out.LaunchConfigurations = append(out.LaunchConfigurations, asgtypes.LaunchConfiguration{
			LaunchConfigurationName: aws.String(n),
			MetadataOptions:         &asgtypes.InstanceMetadataOptions{HttpTokens: asgtypes.InstanceMetadataHttpTokensStateRequired},
		})
	}
	return out, nil
}

func t7bASGRow(i int) resource.Resource {
	name := fmt.Sprintf("group-%03d", i)
	return resource.Resource{
		ID: name, Name: name,
		Fields:    map[string]string{"status": "Active"},
		RawStruct: asgtypes.AutoScalingGroup{AutoScalingGroupName: aws.String(name), LaunchConfigurationName: aws.String(fmt.Sprintf("lc-%03d", i))},
	}
}

// Groups whose launch configuration falls past the cap are marked for the cap and no other group is;
// a configuration the answer leaves out marks nothing while the read is complete.
func TestT7bDevA_ASGLaunchConfigurationsCapMarksOnlyTheDroppedGroups(t *testing.T) {
	var rows []resource.Resource
	for i := range awsclient.EnrichmentCap + 5 {
		rows = append(rows, t7bASGRow(i))
	}
	fake := &t7bASGLaunchFake{dropped: map[string]bool{"lc-003": true}}
	res, err := awsclient.EnrichASGScalingActivities(context.Background(), &awsclient.ServiceClients{AutoScaling: fake}, rows, nil)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if len(fake.asked) != awsclient.EnrichmentCap {
		t.Errorf("DescribeLaunchConfigurations asked about %d names, want %d", len(fake.asked), awsclient.EnrichmentCap)
	}
	for i, r := range rows {
		got, marked := res.TruncatedIDs[r.ID]
		switch {
		case i >= awsclient.EnrichmentCap && got != awsclient.CheckCap:
			t.Errorf("%s past the cap: mark %q, want %q", r.ID, got, awsclient.CheckCap)
		case i < awsclient.EnrichmentCap && marked:
			t.Errorf("%s inside the cap is marked %q", r.ID, got)
		}
	}
}

type t7bCBFake struct {
	awsclient.CodeBuildAPI
}

func (t7bCBFake) ListBuildsForProject(_ context.Context, in *codebuild.ListBuildsForProjectInput, _ ...func(*codebuild.Options)) (*codebuild.ListBuildsForProjectOutput, error) {
	if aws.ToString(in.ProjectName) == "empty" {
		return &codebuild.ListBuildsForProjectOutput{}, nil
	}
	return &codebuild.ListBuildsForProjectOutput{Ids: []string{aws.ToString(in.ProjectName) + ":1"}}, nil
}

func (t7bCBFake) BatchGetBuilds(_ context.Context, in *codebuild.BatchGetBuildsInput, _ ...func(*codebuild.Options)) (*codebuild.BatchGetBuildsOutput, error) {
	return &codebuild.BatchGetBuildsOutput{BuildsNotFound: in.Ids, Builds: []cbtypes.Build{}}, nil
}

// A project with no builds is inspected and unmarked; a build deleted after the list call is not inspected.
func TestT7bDevA_CodeBuildNoBuildIsUnmarkedAndDeletedBuildIsMarked(t *testing.T) {
	rows := []resource.Resource{{ID: "empty", Name: "empty"}, {ID: "gone", Name: "gone"}}
	res, err := awsclient.EnrichCodeBuildStatus(context.Background(), &awsclient.ServiceClients{CodeBuild: t7bCBFake{}}, rows, nil)
	if err != nil {
		t.Fatalf("error: %v", err)
	}
	if got, marked := res.TruncatedIDs["empty"]; marked {
		t.Errorf("a project with no builds is marked %q", got)
	}
	if got := res.TruncatedIDs["gone"]; got != "BatchGetBuilds" {
		t.Errorf("a build deleted after the list call is marked %q, want BatchGetBuilds", got)
	}
}

func (f *t7bASGLaunchFake) DescribeScalingActivities(context.Context, *autoscaling.DescribeScalingActivitiesInput, ...func(*autoscaling.Options)) (*autoscaling.DescribeScalingActivitiesOutput, error) {
	return &autoscaling.DescribeScalingActivitiesOutput{}, nil
}
