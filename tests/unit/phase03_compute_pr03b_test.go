package unit_test

// Wave 1 findings for the compute types
// lambda, eks, asg, eb, ebs, ami, eip, eni, ebs-snap.
//
// Contract:
//   - Fetchers write no Resource.Status for lifecycle states.
//   - Fetchers EMIT canonical Finding entries (Source: "wave1") for non-healthy,
//     non-terminal states.
//   - Each type has a corresponding core/aws/<svc>_codes.go with constants.
//   - Each type's Color func reads Findings first, then falls back to structural fields.
//
// Per-type vocabulary (derived from Color func in types_compute.go /
// types_containers.go / types_networking.go):
//
//   lambda: Active→healthy, Pending→SevWarn, Failed→SevBroken, Inactive→SevDim
//           (ListFunctions carries no State; the wave-2 GetFunction read
//           writes Fields["state"] and emits the Finding for non-Active)
//   eks:    ACTIVE→healthy, CREATING/UPDATING→SevWarn, FAILED→SevBroken,
//           DELETING→no Finding (lifecycle terminal)
//   asg:    ""→healthy, "Delete in progress"→SevWarn (only Status source);
//           in_service_count<min_size→SevBroken (CodeASGUnderprovisioned),
//           unhealthy instances→SevWarn, suspended Launch/Terminate/HealthCheck
//           processes→SevWarn — each of these branches emits a wave1
//           Finding mirroring colorASG's own structural read.
//   eb:     Green→healthy, Yellow→SevWarn, Red→SevBroken, Grey→SevWarn
//           (fetcher emits Finding for non-Green)
//   ebs:    in-use/available→healthy, creating→SevWarn, error→SevBroken,
//           deleting→no Finding (lifecycle terminal)
//   ami:    available→healthy, pending/transient→SevWarn, failed/error/invalid→SevBroken,
//           deregistered/disabled→no Finding (lifecycle terminal)
//   eip:    association_id!=nil→healthy; no association_id AND no instance_id→SevWarn
//   eni:    in-use→healthy, available→SevWarn (or Healthy for requester-managed),
//           attaching/detaching→SevWarn
//   ebs-snap: completed→healthy, pending→SevWarn, error/recoverable/recovering→SevBroken

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	autoscalingsvc "github.com/aws/aws-sdk-go-v2/service/autoscaling"
	autoscalingtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	ec2svc "github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ekssvc "github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	ebsvc "github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk/types"
	lambdasvc "github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	a9sruntime "github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/tests/unit"
)

// =============================================================================
// LAMBDA
// =============================================================================

// TestPR03b_LambdaFetcher_ActiveEmitsNoFinding asserts that an Active lambda
// function with a configured DLQ emits no Finding and no Status — Active
// state and deprecated-runtime are both healthy here, so
// only the no-DLQ fallback branch could otherwise fire; giving the fixture a
// DeadLetterConfig isolates the Active-state assertion from that unrelated
// structural check (see TestPR03b_LambdaFetcher_NoDLQEmitsWarnFinding for
// that branch on its own).
func TestPR03b_LambdaFetcher_ActiveEmitsNoFinding(t *testing.T) {
	r := pr03bLambdaRow(t, lambdatypes.FunctionConfiguration{
		FunctionName: aws.String("my-api-handler"),
		Runtime:      lambdatypes.RuntimeNodejs24x,
		State:        lambdatypes.StateActive,
		DeadLetterConfig: &lambdatypes.DeadLetterConfig{
			TargetArn: aws.String("arn:aws:sqs:us-east-1:123456789012:my-api-handler-dlq"),
		},
	})

	if len(r.Findings) != 0 {
		t.Errorf("Findings: got %d, want 0 for Active state", len(r.Findings))
	}
	if r.Fields["state"] != "Active" {
		t.Errorf("Fields[\"state\"]: got %q, want %q", r.Fields["state"], "Active")
	}
}

// A function with neither a dead-letter queue nor an on-failure destination
// drops asynchronous events that exhaust their retries: one SevWarn Wave 2
// finding. Lambda accepts an on-failure destination "in addition to or
// instead of a dead-letter queue", so a function that has one is healthy.
func TestPR03b_LambdaFetcher_NoDLQEmitsWarnFinding(t *testing.T) {
	r := pr03bLambdaRow(t, lambdatypes.FunctionConfiguration{
		FunctionName: aws.String("no-dlq-handler"),
		Runtime:      lambdatypes.RuntimeNodejs24x,
		State:        lambdatypes.StateActive,
	})
	if len(r.Findings) != 1 {
		t.Fatalf("Findings: got %+v, want one CodeLambdaNoDLQ", r.Findings)
	}
	f := r.Findings[0]
	if f.Code != awsclient.CodeLambdaNoDLQ {
		t.Errorf("Findings[0].Code: got %q, want %q", f.Code, awsclient.CodeLambdaNoDLQ)
	}
	if f.Severity != domain.SevWarn {
		t.Errorf("Findings[0].Severity: got %v, want %v (SevWarn)", f.Severity, domain.SevWarn)
	}
	if !strings.HasPrefix(f.Source, "wave2") {
		t.Errorf("Findings[0].Source: got %q, want a wave2 source", f.Source)
	}

	fn := lambdatypes.FunctionConfiguration{
		FunctionName: aws.String("on-failure-handler"),
		Runtime:      lambdatypes.RuntimeNodejs24x,
		State:        lambdatypes.StateActive,
	}
	onFailureOn := func(qualifiedARN string) lambdatypes.FunctionEventInvokeConfig {
		return lambdatypes.FunctionEventInvokeConfig{
			FunctionArn: aws.String(qualifiedARN),
			DestinationConfig: &lambdatypes.DestinationConfig{
				OnFailure: &lambdatypes.OnFailure{Destination: aws.String("arn:aws:sqs:us-east-1:123456789012:on-failure-handler-failed")},
			},
		}
	}
	const fnARN = "arn:aws:lambda:us-east-1:123456789012:function:on-failure-handler"

	for _, arn := range []string{fnARN, fnARN + ":$LATEST"} {
		if got := pr03bLambdaRow(t, fn, onFailureOn(arn)); len(got.Findings) != 0 {
			t.Errorf("on-failure destination on %s, no DeadLetterConfig: Findings = %+v, want none", arn, got.Findings)
		}
	}

	// The listed row is the unpublished version; a destination configured on
	// an alias covers invocations through that alias only.
	alias := pr03bLambdaRow(t, fn, onFailureOn(fnARN+":live"))
	if len(alias.Findings) != 1 || alias.Findings[0].Code != awsclient.CodeLambdaNoDLQ {
		t.Errorf("on-failure destination on alias live only: Findings = %+v, want one %s", alias.Findings, awsclient.CodeLambdaNoDLQ)
	}
}

// TestPR03b_LambdaFetcher_FailedEmitsBrokenFinding asserts that a Failed lambda
// function emits one SevBroken Finding with CodeLambdaStateFailed, from the
// wave-2 GetFunction read.
func TestPR03b_LambdaFetcher_FailedEmitsBrokenFinding(t *testing.T) {
	r := pr03bLambdaRow(t, lambdatypes.FunctionConfiguration{
		FunctionName: aws.String("broken-processor"),
		Runtime:      lambdatypes.RuntimePython312,
		State:        lambdatypes.StateFailed,
		StateReason:  aws.String("function failed to deploy"),
		DeadLetterConfig: &lambdatypes.DeadLetterConfig{
			TargetArn: aws.String("arn:aws:sqs:us-east-1:123456789012:broken-processor-dlq"),
		},
	})

	if len(r.Findings) != 1 {
		t.Fatalf("Findings: got %d, want 1 for Failed state", len(r.Findings))
	}
	f := r.Findings[0]
	if f.Code != awsclient.CodeLambdaStateFailed {
		t.Errorf("Findings[0].Code: got %q, want %q", f.Code, awsclient.CodeLambdaStateFailed)
	}
	if f.Severity != domain.SevBroken {
		t.Errorf("Findings[0].Severity: got %v, want domain.SevBroken", f.Severity)
	}
	if !strings.HasPrefix(f.Source, "wave2") {
		t.Errorf("Findings[0].Source: got %q, want a wave2 source", f.Source)
	}
}

// ---------------------------------------------------------------------------
// lambda mock
// ---------------------------------------------------------------------------

// pr03bLambdaMock answers as Lambda does: ListFunctions without State or
// LastUpdateStatus, GetFunction with them, no resource policy, no URL, and
// the asynchronous invocation configs it holds.
type pr03bLambdaMock struct {
	awsclient.LambdaAPI
	fns           []lambdatypes.FunctionConfiguration
	invokeConfigs []lambdatypes.FunctionEventInvokeConfig
}

func (m *pr03bLambdaMock) ListFunctionEventInvokeConfigs(_ context.Context, _ *lambdasvc.ListFunctionEventInvokeConfigsInput, _ ...func(*lambdasvc.Options)) (*lambdasvc.ListFunctionEventInvokeConfigsOutput, error) {
	return &lambdasvc.ListFunctionEventInvokeConfigsOutput{FunctionEventInvokeConfigs: m.invokeConfigs}, nil
}

func (m *pr03bLambdaMock) ListFunctions(
	_ context.Context,
	_ *lambdasvc.ListFunctionsInput,
	_ ...func(*lambdasvc.Options),
) (*lambdasvc.ListFunctionsOutput, error) {
	out := make([]lambdatypes.FunctionConfiguration, len(m.fns))
	for i, fn := range m.fns {
		fn.State, fn.StateReason, fn.LastUpdateStatus = "", nil, ""
		out[i] = fn
	}
	return &lambdasvc.ListFunctionsOutput{Functions: out}, nil
}

func (m *pr03bLambdaMock) GetFunction(_ context.Context, in *lambdasvc.GetFunctionInput, _ ...func(*lambdasvc.Options)) (*lambdasvc.GetFunctionOutput, error) {
	for _, fn := range m.fns {
		if aws.ToString(fn.FunctionName) == aws.ToString(in.FunctionName) {
			return &lambdasvc.GetFunctionOutput{Configuration: &fn}, nil
		}
	}
	return nil, lambdaNotFound()
}

func (m *pr03bLambdaMock) GetPolicy(_ context.Context, _ *lambdasvc.GetPolicyInput, _ ...func(*lambdasvc.Options)) (*lambdasvc.GetPolicyOutput, error) {
	return nil, lambdaNotFound()
}

func (m *pr03bLambdaMock) ListFunctionUrlConfigs(_ context.Context, _ *lambdasvc.ListFunctionUrlConfigsInput, _ ...func(*lambdasvc.Options)) (*lambdasvc.ListFunctionUrlConfigsOutput, error) {
	return &lambdasvc.ListFunctionUrlConfigsOutput{}, nil
}

// pr03bLambdaRow fetches fn through the list call and folds the type's wave-2
// pass onto the row, the way the app does.
func pr03bLambdaRow(t *testing.T, fn lambdatypes.FunctionConfiguration, invokeConfigs ...lambdatypes.FunctionEventInvokeConfig) resource.Resource {
	t.Helper()
	mock := &pr03bLambdaMock{fns: []lambdatypes.FunctionConfiguration{fn}, invokeConfigs: invokeConfigs}
	result, err := awsclient.FetchLambdaFunctionsPage(context.Background(), mock, "")
	if err != nil {
		t.Fatalf("FetchLambdaFunctionsPage: unexpected error: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}
	wave2, err := awsclient.EnrichLambdaPosture(context.Background(), &awsclient.ServiceClients{Lambda: mock}, result.Resources, nil)
	if err != nil {
		t.Fatalf("EnrichLambdaPosture: unexpected error: %v", err)
	}
	r := result.Resources[0]
	r.Fields = maps.Clone(r.Fields)
	maps.Copy(r.Fields, wave2.FieldUpdates[r.ID])
	td := resource.FindResourceType("lambda")
	a9sruntime.ApplyWave2ToRow(&r, *td, wave2.Findings, wave2.AttentionDetails)
	return r
}

// =============================================================================
// EKS
// =============================================================================

// TestPR03b_EKSFetcher_ActiveEmitsNoFinding asserts that an ACTIVE EKS cluster
// emits no Finding and no Status.
func TestPR03b_EKSFetcher_ActiveEmitsNoFinding(t *testing.T) {
	listMock := &pr03bEKSListMock{clusters: []string{"prod-cluster"}}
	describeMock := &pr03bEKSDescribeMock{
		clusters: map[string]*ekstypes.Cluster{
			"prod-cluster": {
				Name:    aws.String("prod-cluster"),
				Status:  ekstypes.ClusterStatusActive,
				Version: aws.String("1.29"),
			},
		},
	}

	result, err := unit.BindPage("eks")(awsclient.FetchEKSClustersPage(context.Background(), &awsclient.ServiceClients{EKS: &pr03bEKSFake{listMock, describeMock}}, ""))
	if err != nil {
		t.Fatalf("FetchEKSClustersPage: unexpected error: %v", err)
	}
	resources := result.Resources
	if len(resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(resources))
	}
	r := resources[0]

	// Posture signals share the slice, and this fixture declares no
	// control-plane logging and no encryption configuration, so it
	// legitimately carries those two. The lifecycle contract is that an
	// ACTIVE cluster gets no state finding.
	for _, f := range r.Findings {
		if f.Code == awsclient.CodeEKSStateCreating || f.Code == awsclient.CodeEKSStateUpdating ||
			f.Code == awsclient.CodeEKSStateFailed {
			t.Errorf("Findings: ACTIVE cluster carries lifecycle finding %q (all: %+v)", f.Code, r.Findings)
		}
	}
}

// TestPR03b_EKSFetcher_FailedEmitsBrokenFinding asserts that a FAILED EKS
// cluster emits one SevBroken Finding with CodeEKSStateFailed.
func TestPR03b_EKSFetcher_FailedEmitsBrokenFinding(t *testing.T) {
	listMock := &pr03bEKSListMock{clusters: []string{"failed-cluster"}}
	describeMock := &pr03bEKSDescribeMock{
		clusters: map[string]*ekstypes.Cluster{
			"failed-cluster": {
				Name:    aws.String("failed-cluster"),
				Status:  ekstypes.ClusterStatusFailed,
				Version: aws.String("1.28"),
			},
		},
	}

	result, err := unit.BindPage("eks")(awsclient.FetchEKSClustersPage(context.Background(), &awsclient.ServiceClients{EKS: &pr03bEKSFake{listMock, describeMock}}, ""))
	if err != nil {
		t.Fatalf("FetchEKSClustersPage: unexpected error: %v", err)
	}
	resources := result.Resources
	if len(resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(resources))
	}
	r := resources[0]

	// Posture signals share the slice and this fixture declares neither
	// logging nor encryption, so the lifecycle finding is not alone or
	// necessarily first. The contract is that it is present and Broken,
	// looked up by code.
	var f domain.Finding
	var found bool
	for _, candidate := range r.Findings {
		if candidate.Code == awsclient.CodeEKSStateFailed {
			f, found = candidate, true
			break
		}
	}
	if !found {
		t.Fatalf("Findings: FAILED cluster carries no %q (all: %+v)", awsclient.CodeEKSStateFailed, r.Findings)
	}
	if f.Severity != domain.SevBroken {
		t.Errorf("Findings[0].Severity: got %v, want domain.SevBroken", f.Severity)
	}
	if f.Source != "wave1" {
		t.Errorf("Findings[0].Source: got %q, want %q", f.Source, "wave1")
	}
}

// ---------------------------------------------------------------------------
// eks mocks
// ---------------------------------------------------------------------------

type pr03bEKSListMock struct {
	clusters []string
}

func (m *pr03bEKSListMock) ListClusters(
	_ context.Context,
	_ *ekssvc.ListClustersInput,
	_ ...func(*ekssvc.Options),
) (*ekssvc.ListClustersOutput, error) {
	return &ekssvc.ListClustersOutput{Clusters: m.clusters}, nil
}

type pr03bEKSDescribeMock struct {
	clusters map[string]*ekstypes.Cluster
}

func (m *pr03bEKSDescribeMock) DescribeCluster(
	_ context.Context,
	input *ekssvc.DescribeClusterInput,
	_ ...func(*ekssvc.Options),
) (*ekssvc.DescribeClusterOutput, error) {
	name := ""
	if input.Name != nil {
		name = *input.Name
	}
	return &ekssvc.DescribeClusterOutput{Cluster: m.clusters[name]}, nil
}

// pr03bEKSFake composes pr03bEKSListMock and pr03bEKSDescribeMock into one
// awsclient.EKSAPI value — FetchEKSClustersPage reads both operations off a
// single *ServiceClients.EKS field. ListNodegroups/DescribeNodegroup are
// stubbed empty since these EKS-cluster tests never touch node groups.
type pr03bEKSFake struct {
	*pr03bEKSListMock
	*pr03bEKSDescribeMock
}

func (f *pr03bEKSFake) ListNodegroups(
	_ context.Context, _ *ekssvc.ListNodegroupsInput, _ ...func(*ekssvc.Options),
) (*ekssvc.ListNodegroupsOutput, error) {
	return &ekssvc.ListNodegroupsOutput{}, nil
}

func (f *pr03bEKSFake) DescribeNodegroup(
	_ context.Context, _ *ekssvc.DescribeNodegroupInput, _ ...func(*ekssvc.Options),
) (*ekssvc.DescribeNodegroupOutput, error) {
	return &ekssvc.DescribeNodegroupOutput{}, nil
}

// =============================================================================
// ASG
// =============================================================================

// TestPR03b_ASGFetcher_HealthyEmitsNoFinding asserts that an ASG with empty
// status emits no Finding and no Status.
func TestPR03b_ASGFetcher_HealthyEmitsNoFinding(t *testing.T) {
	mock := &pr03bASGMock{
		asgs: []autoscalingtypes.AutoScalingGroup{
			{
				AutoScalingGroupName: aws.String("prod-asg"),
				MinSize:              aws.Int32(2),
				MaxSize:              aws.Int32(10),
				DesiredCapacity:      aws.Int32(4),
				// Two zones so the single-AZ resilience rule stays silent; the
				// group is behind no load balancer and uses no launch
				// configuration, so those two rules do not apply here.
				AvailabilityZones: []string{"us-east-1a", "us-east-1b"},
				// Status is nil → healthy (no "Delete in progress").
				// 4 healthy InService instances so in_service_count(4) >= min_size(2)
				// and instances_unhealthy_count == 0 — otherwise the underprovisioned
				// branch fires by construction (Instances defaults to empty).
				Instances: []autoscalingtypes.Instance{
					{InstanceId: aws.String("i-0aaaaaaaaaaaaaaaa"), LifecycleState: autoscalingtypes.LifecycleStateInService, HealthStatus: aws.String("Healthy")},
					{InstanceId: aws.String("i-0bbbbbbbbbbbbbbbb"), LifecycleState: autoscalingtypes.LifecycleStateInService, HealthStatus: aws.String("Healthy")},
					{InstanceId: aws.String("i-0cccccccccccccccc"), LifecycleState: autoscalingtypes.LifecycleStateInService, HealthStatus: aws.String("Healthy")},
					{InstanceId: aws.String("i-0dddddddddddddddd"), LifecycleState: autoscalingtypes.LifecycleStateInService, HealthStatus: aws.String("Healthy")},
				},
			},
		},
	}

	result, err := unit.BindPage("asg")(awsclient.FetchAutoScalingGroupsPage(context.Background(), mock, ""))
	if err != nil {
		t.Fatalf("FetchAutoScalingGroupsPage: unexpected error: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}
	r := result.Resources[0]

	if len(r.Findings) != 0 {
		t.Errorf("Findings: got %d, want 0 for healthy ASG", len(r.Findings))
	}
}

// TestPR03b_ASGFetcher_DeletingEmitsWarnFinding asserts that an ASG with
// "Delete in progress" status emits one SevWarn Finding with CodeASGStateDeleting.
//
// NOTE: "Delete in progress" takes precedence over the underprovisioned check
// in the fetcher's switch (see core/aws/asg.go), so a deleting ASG with
// MinSize/DesiredCapacity both 0 emits only CodeASGStateDeleting, not
// CodeASGUnderprovisioned.
func TestPR03b_ASGFetcher_DeletingEmitsWarnFinding(t *testing.T) {
	mock := &pr03bASGMock{
		asgs: []autoscalingtypes.AutoScalingGroup{
			{
				AutoScalingGroupName: aws.String("retiring-asg"),
				MinSize:              aws.Int32(0),
				MaxSize:              aws.Int32(0),
				DesiredCapacity:      aws.Int32(0),
				Status:               aws.String("Delete in progress"),
			},
		},
	}

	result, err := unit.BindPage("asg")(awsclient.FetchAutoScalingGroupsPage(context.Background(), mock, ""))
	if err != nil {
		t.Fatalf("FetchAutoScalingGroupsPage: unexpected error: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}
	r := result.Resources[0]

	if len(r.Findings) != 1 {
		t.Fatalf("Findings: got %d, want 1 for deleting ASG", len(r.Findings))
	}
	f := r.Findings[0]
	if f.Code != awsclient.CodeASGStateDeleting {
		t.Errorf("Findings[0].Code: got %q, want %q", f.Code, awsclient.CodeASGStateDeleting)
	}
	if f.Severity != domain.SevWarn {
		t.Errorf("Findings[0].Severity: got %v, want domain.SevWarn", f.Severity)
	}
	if f.Source != "wave1" {
		t.Errorf("Findings[0].Source: got %q, want %q", f.Source, "wave1")
	}
}

// ---------------------------------------------------------------------------
// asg mock
// ---------------------------------------------------------------------------

type pr03bASGMock struct {
	asgs []autoscalingtypes.AutoScalingGroup
}

func (m *pr03bASGMock) DescribeAutoScalingGroups(
	_ context.Context,
	_ *autoscalingsvc.DescribeAutoScalingGroupsInput,
	_ ...func(*autoscalingsvc.Options),
) (*autoscalingsvc.DescribeAutoScalingGroupsOutput, error) {
	return &autoscalingsvc.DescribeAutoScalingGroupsOutput{AutoScalingGroups: m.asgs}, nil
}

// =============================================================================
// EB (Elastic Beanstalk)
// =============================================================================

// TestPR03b_EBFetcher_GreenEmitsNoFinding asserts that a Green Elastic Beanstalk
// environment emits no Finding and no Status.
func TestPR03b_EBFetcher_GreenEmitsNoFinding(t *testing.T) {
	mock := &pr03bEBMock{
		envs: []ebtypes.EnvironmentDescription{
			{
				EnvironmentName: aws.String("my-app-prod"),
				EnvironmentId:   aws.String("e-abc123xyz"),
				ApplicationName: aws.String("my-app"),
				Health:          ebtypes.EnvironmentHealthGreen,
				Status:          ebtypes.EnvironmentStatusReady,
				VersionLabel:    aws.String("v1.0.0"),
			},
		},
	}

	result, err := unit.BindPage("eb")(awsclient.FetchEBEnvironmentsPage(context.Background(), mock, ""))
	if err != nil {
		t.Fatalf("FetchEBEnvironmentsPage: unexpected error: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}
	r := result.Resources[0]

	if len(r.Findings) != 0 {
		t.Errorf("Findings: got %d, want 0 for Green environment", len(r.Findings))
	}
}

// ---------------------------------------------------------------------------
// eb mock
// ---------------------------------------------------------------------------

type pr03bEBMock struct {
	envs []ebtypes.EnvironmentDescription
}

func (m *pr03bEBMock) DescribeEnvironments(
	_ context.Context,
	_ *ebsvc.DescribeEnvironmentsInput,
	_ ...func(*ebsvc.Options),
) (*ebsvc.DescribeEnvironmentsOutput, error) {
	return &ebsvc.DescribeEnvironmentsOutput{Environments: m.envs}, nil
}

// =============================================================================
// EBS Volumes
// =============================================================================

// TestPR03b_EBSFetcher_InUseEmitsNoFinding asserts that an in-use EBS volume
// emits no Finding and no Status.
func TestPR03b_EBSFetcher_InUseEmitsNoFinding(t *testing.T) {
	mock := &pr03bEBSVolMock{
		vols: []ec2types.Volume{
			{
				VolumeId:   aws.String("vol-0abc123def456"),
				State:      ec2types.VolumeStateInUse,
				Size:       aws.Int32(100),
				Encrypted:  aws.Bool(true),
				VolumeType: ec2types.VolumeTypeGp3,
			},
		},
	}

	result, err := awsclient.FetchEBSVolumesPage(context.Background(), mock, "")
	if err != nil {
		t.Fatalf("FetchEBSVolumesPage: unexpected error: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}
	r := result.Resources[0]

	if len(r.Findings) != 0 {
		t.Errorf("Findings: got %d, want 0 for in-use volume", len(r.Findings))
	}
	if r.Fields["state"] != "in-use" {
		t.Errorf("Fields[\"state\"]: got %q, want %q", r.Fields["state"], "in-use")
	}
}

// TestPR03b_EBSFetcher_ErrorEmitsBrokenFinding asserts that an error-state
// EBS volume emits one SevBroken Finding with CodeEBSStateError.
func TestPR03b_EBSFetcher_ErrorEmitsBrokenFinding(t *testing.T) {
	mock := &pr03bEBSVolMock{
		vols: []ec2types.Volume{
			{
				VolumeId:   aws.String("vol-0def789ghi012"),
				State:      ec2types.VolumeStateError,
				Size:       aws.Int32(50),
				Encrypted:  aws.Bool(true),
				VolumeType: ec2types.VolumeTypeGp2,
			},
		},
	}

	result, err := awsclient.FetchEBSVolumesPage(context.Background(), mock, "")
	if err != nil {
		t.Fatalf("FetchEBSVolumesPage: unexpected error: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}
	r := result.Resources[0]

	if len(r.Findings) != 1 {
		t.Fatalf("Findings: got %d, want 1 for error volume", len(r.Findings))
	}
	f := r.Findings[0]
	if f.Code != awsclient.CodeEBSStateError {
		t.Errorf("Findings[0].Code: got %q, want %q", f.Code, awsclient.CodeEBSStateError)
	}
	if f.Severity != domain.SevBroken {
		t.Errorf("Findings[0].Severity: got %v, want domain.SevBroken", f.Severity)
	}
	if f.Source != "wave1" {
		t.Errorf("Findings[0].Source: got %q, want %q", f.Source, "wave1")
	}
}

// ---------------------------------------------------------------------------
// ebs volume mock
// ---------------------------------------------------------------------------

type pr03bEBSVolMock struct {
	vols []ec2types.Volume
}

func (m *pr03bEBSVolMock) DescribeVolumes(
	_ context.Context,
	_ *ec2svc.DescribeVolumesInput,
	_ ...func(*ec2svc.Options),
) (*ec2svc.DescribeVolumesOutput, error) {
	return &ec2svc.DescribeVolumesOutput{Volumes: m.vols}, nil
}

// =============================================================================
// AMI
// =============================================================================

// TestPR03b_AMIFetcher_AvailableEmitsNoFinding asserts that an available AMI
// emits no Finding and no Status.
func TestPR03b_AMIFetcher_AvailableEmitsNoFinding(t *testing.T) {
	mock := &pr03bAMIMock{
		images: []ec2types.Image{
			{
				ImageId:      aws.String("ami-0abcdef1234567890"),
				Name:         aws.String("my-golden-ami-v1"),
				State:        ec2types.ImageStateAvailable,
				Architecture: ec2types.ArchitectureValuesX8664,
				OwnerId:      aws.String("000000000000"),
				Public:       aws.Bool(false),
			},
		},
	}

	resources, err := collectAllPages(func(token string) (resource.FetchResult, error) {
		return unit.BindPage("ami")(awsclient.FetchAMIsPage(context.Background(), mock, token))
	})
	if err != nil {
		t.Fatalf("FetchAMIs: unexpected error: %v", err)
	}
	if len(resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(resources))
	}
	r := resources[0]

	if len(r.Findings) != 0 {
		t.Errorf("Findings: got %d, want 0 for available AMI", len(r.Findings))
	}
	if r.Fields["state"] != "available" {
		t.Errorf("Fields[\"state\"]: got %q, want %q", r.Fields["state"], "available")
	}
}

// TestPR03b_AMIFetcher_FailedEmitsBrokenFinding asserts that a failed AMI
// emits one SevBroken Finding with CodeAMIStateFailed.
func TestPR03b_AMIFetcher_FailedEmitsBrokenFinding(t *testing.T) {
	mock := &pr03bAMIMock{
		images: []ec2types.Image{
			{
				ImageId:      aws.String("ami-0fffaaabbbcccddd0"),
				Name:         aws.String("broken-build-ami"),
				State:        ec2types.ImageStateFailed,
				Architecture: ec2types.ArchitectureValuesX8664,
				OwnerId:      aws.String("000000000000"),
				Public:       aws.Bool(false),
			},
		},
	}

	resources, err := collectAllPages(func(token string) (resource.FetchResult, error) {
		return unit.BindPage("ami")(awsclient.FetchAMIsPage(context.Background(), mock, token))
	})
	if err != nil {
		t.Fatalf("FetchAMIs: unexpected error: %v", err)
	}
	if len(resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(resources))
	}
	r := resources[0]

	if len(r.Findings) != 1 {
		t.Fatalf("Findings: got %d, want 1 for failed AMI", len(r.Findings))
	}
	f := r.Findings[0]
	if f.Code != awsclient.CodeAMIStateFailed {
		t.Errorf("Findings[0].Code: got %q, want %q", f.Code, awsclient.CodeAMIStateFailed)
	}
	if f.Severity != domain.SevBroken {
		t.Errorf("Findings[0].Severity: got %v, want domain.SevBroken", f.Severity)
	}
	if f.Source != "wave1" {
		t.Errorf("Findings[0].Source: got %q, want %q", f.Source, "wave1")
	}
}

// ---------------------------------------------------------------------------
// ami mock
// ---------------------------------------------------------------------------

type pr03bAMIMock struct {
	images []ec2types.Image
}

func (m *pr03bAMIMock) DescribeImages(
	_ context.Context,
	_ *ec2svc.DescribeImagesInput,
	_ ...func(*ec2svc.Options),
) (*ec2svc.DescribeImagesOutput, error) {
	return &ec2svc.DescribeImagesOutput{Images: m.images}, nil
}

// =============================================================================
// EIP (Elastic IPs)
// =============================================================================

// TestPR03b_EIPFetcher_AssociatedEmitsNoFinding asserts that an EIP that is
// associated with an instance emits no Finding and no Status.
//
// The fetcher emits a CodeEIPUnassociated finding only when the EIP is
// unattached.
func TestPR03b_EIPFetcher_AssociatedEmitsNoFinding(t *testing.T) {
	mock := &pr03bEIPMock{
		addrs: []ec2types.Address{
			{
				AllocationId:  aws.String("eipalloc-0abc123def456789"),
				PublicIp:      aws.String("54.240.192.1"),
				Domain:        ec2types.DomainTypeVpc,
				AssociationId: aws.String("eipassoc-0abc123def456789"),
				InstanceId:    aws.String("i-0abc1234def56789"),
			},
		},
	}

	resources, err := awsclient.FetchElasticIPs(context.Background(), mock)
	if err != nil {
		t.Fatalf("FetchElasticIPs: unexpected error: %v", err)
	}
	if len(resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(resources))
	}
	r := resources[0]

	if len(r.Findings) != 0 {
		t.Errorf("Findings: got %d, want 0 for associated EIP", len(r.Findings))
	}
}

// TestPR03b_EIPFetcher_UnassociatedEmitsWarnFinding asserts that an EIP with
// no association, no instance, and no ENI emits one SevWarn Finding with
// CodeEIPUnassociated (cost-waste signal).
//
// Unassociated is the worst EIP state, and it maps to SevWarn (cost waste,
// not service failure).
func TestPR03b_EIPFetcher_UnassociatedEmitsWarnFinding(t *testing.T) {
	mock := &pr03bEIPMock{
		addrs: []ec2types.Address{
			{
				AllocationId: aws.String("eipalloc-0def456ghi789012"),
				PublicIp:     aws.String("52.95.110.1"),
				Domain:       ec2types.DomainTypeVpc,
				// No AssociationId, InstanceId, or NetworkInterfaceId → UNATTACHED
			},
		},
	}

	resources, err := awsclient.FetchElasticIPs(context.Background(), mock)
	if err != nil {
		t.Fatalf("FetchElasticIPs: unexpected error: %v", err)
	}
	if len(resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(resources))
	}
	r := resources[0]

	if len(r.Findings) != 1 {
		t.Fatalf("Findings: got %d, want 1 for unassociated EIP", len(r.Findings))
	}
	f := r.Findings[0]
	if f.Code != awsclient.CodeEIPUnassociated {
		t.Errorf("Findings[0].Code: got %q, want %q", f.Code, awsclient.CodeEIPUnassociated)
	}
	if f.Severity != domain.SevWarn {
		t.Errorf("Findings[0].Severity: got %v, want domain.SevWarn", f.Severity)
	}
	if f.Source != "wave1" {
		t.Errorf("Findings[0].Source: got %q, want %q", f.Source, "wave1")
	}
}

// ---------------------------------------------------------------------------
// eip mock
// ---------------------------------------------------------------------------

type pr03bEIPMock struct {
	addrs []ec2types.Address
}

func (m *pr03bEIPMock) DescribeAddresses(
	_ context.Context,
	_ *ec2svc.DescribeAddressesInput,
	_ ...func(*ec2svc.Options),
) (*ec2svc.DescribeAddressesOutput, error) {
	return &ec2svc.DescribeAddressesOutput{Addresses: m.addrs}, nil
}

// =============================================================================
// ENI (Network Interfaces)
// =============================================================================

// TestPR03b_ENIFetcher_InUseEmitsNoFinding asserts that an in-use ENI
// emits no Finding and no Status.
func TestPR03b_ENIFetcher_InUseEmitsNoFinding(t *testing.T) {
	mock := &pr03bENIMock{
		enis: []ec2types.NetworkInterface{
			{
				NetworkInterfaceId: aws.String("eni-0abc123def456789a"),
				Status:             ec2types.NetworkInterfaceStatusInUse,
				InterfaceType:      ec2types.NetworkInterfaceTypeInterface,
				VpcId:              aws.String("vpc-0abc1234"),
				PrivateIpAddress:   aws.String("10.0.1.50"),
			},
		},
	}

	result, err := unit.BindPage("eni")(awsclient.FetchNetworkInterfacesPage(context.Background(), mock, ""))
	if err != nil {
		t.Fatalf("FetchNetworkInterfacesPage: unexpected error: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}
	r := result.Resources[0]

	if len(r.Findings) != 0 {
		t.Errorf("Findings: got %d, want 0 for in-use ENI", len(r.Findings))
	}
}

// TestPR03b_ENIFetcher_AttachingEmitsWarnFinding asserts that an ENI in the
// "attaching" state emits one SevWarn Finding with CodeENIStateAttaching.
//
// NOTE: ENI has no SevBroken lifecycle state — attaching/detaching are the
// non-healthy states and both map to SevWarn (transitional).
func TestPR03b_ENIFetcher_AttachingEmitsWarnFinding(t *testing.T) {
	mock := &pr03bENIMock{
		enis: []ec2types.NetworkInterface{
			{
				NetworkInterfaceId: aws.String("eni-0def456ghi789012b"),
				Status:             ec2types.NetworkInterfaceStatusAttaching,
				InterfaceType:      ec2types.NetworkInterfaceTypeInterface,
				VpcId:              aws.String("vpc-0def5678"),
				PrivateIpAddress:   aws.String("10.0.2.20"),
			},
		},
	}

	result, err := unit.BindPage("eni")(awsclient.FetchNetworkInterfacesPage(context.Background(), mock, ""))
	if err != nil {
		t.Fatalf("FetchNetworkInterfacesPage: unexpected error: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}
	r := result.Resources[0]

	if len(r.Findings) != 1 {
		t.Fatalf("Findings: got %d, want 1 for attaching ENI", len(r.Findings))
	}
	f := r.Findings[0]
	if f.Code != awsclient.CodeENIStateAttaching {
		t.Errorf("Findings[0].Code: got %q, want %q", f.Code, awsclient.CodeENIStateAttaching)
	}
	if f.Severity != domain.SevWarn {
		t.Errorf("Findings[0].Severity: got %v, want domain.SevWarn", f.Severity)
	}
	if f.Source != "wave1" {
		t.Errorf("Findings[0].Source: got %q, want %q", f.Source, "wave1")
	}
}

// ---------------------------------------------------------------------------
// eni mock
// ---------------------------------------------------------------------------

type pr03bENIMock struct {
	enis []ec2types.NetworkInterface
}

func (m *pr03bENIMock) DescribeNetworkInterfaces(
	_ context.Context,
	_ *ec2svc.DescribeNetworkInterfacesInput,
	_ ...func(*ec2svc.Options),
) (*ec2svc.DescribeNetworkInterfacesOutput, error) {
	return &ec2svc.DescribeNetworkInterfacesOutput{NetworkInterfaces: m.enis}, nil
}

// =============================================================================
// EBS Snapshots
// =============================================================================

// TestPR03b_EBSSnapFetcher_CompletedEmitsNoFinding asserts that a completed
// EBS snapshot emits no Finding and no Status.
func TestPR03b_EBSSnapFetcher_CompletedEmitsNoFinding(t *testing.T) {
	mock := &pr03bEBSSnapMock{
		snaps: []ec2types.Snapshot{
			{
				SnapshotId: aws.String("snap-0abc123def456789a"),
				VolumeId:   aws.String("vol-0abc123def456789"),
				State:      ec2types.SnapshotStateCompleted,
				Encrypted:  aws.Bool(true),
				VolumeSize: aws.Int32(100),
				OwnerId:    aws.String("000000000000"),
			},
		},
	}

	result, err := awsclient.FetchEBSSnapshotsPage(context.Background(), mock, "")
	if err != nil {
		t.Fatalf("FetchEBSSnapshotsPage: unexpected error: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}
	r := result.Resources[0]

	if len(r.Findings) != 0 {
		t.Errorf("Findings: got %d, want 0 for completed snapshot", len(r.Findings))
	}
	if r.Fields["state"] != "completed" {
		t.Errorf("Fields[\"state\"]: got %q, want %q", r.Fields["state"], "completed")
	}
}

// TestPR03b_EBSSnapFetcher_ErrorEmitsBrokenFinding asserts that an error-state
// EBS snapshot emits one SevBroken Finding with CodeEBSSnapStateError.
func TestPR03b_EBSSnapFetcher_ErrorEmitsBrokenFinding(t *testing.T) {
	mock := &pr03bEBSSnapMock{
		snaps: []ec2types.Snapshot{
			{
				SnapshotId: aws.String("snap-0def456ghi789012b"),
				VolumeId:   aws.String("vol-0def456ghi789012"),
				State:      ec2types.SnapshotStateError,
				Encrypted:  aws.Bool(true),
				VolumeSize: aws.Int32(200),
				OwnerId:    aws.String("000000000000"),
			},
		},
	}

	result, err := awsclient.FetchEBSSnapshotsPage(context.Background(), mock, "")
	if err != nil {
		t.Fatalf("FetchEBSSnapshotsPage: unexpected error: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}
	r := result.Resources[0]

	if len(r.Findings) != 1 {
		t.Fatalf("Findings: got %d, want 1 for error snapshot", len(r.Findings))
	}
	f := r.Findings[0]
	if f.Code != awsclient.CodeEBSSnapStateError {
		t.Errorf("Findings[0].Code: got %q, want %q", f.Code, awsclient.CodeEBSSnapStateError)
	}
	if f.Severity != domain.SevBroken {
		t.Errorf("Findings[0].Severity: got %v, want domain.SevBroken", f.Severity)
	}
	if f.Source != "wave1" {
		t.Errorf("Findings[0].Source: got %q, want %q", f.Source, "wave1")
	}
}

// ---------------------------------------------------------------------------
// ebs snapshot mock
// ---------------------------------------------------------------------------

type pr03bEBSSnapMock struct {
	snaps []ec2types.Snapshot
}

func (m *pr03bEBSSnapMock) DescribeSnapshots(
	_ context.Context,
	_ *ec2svc.DescribeSnapshotsInput,
	_ ...func(*ec2svc.Options),
) (*ec2svc.DescribeSnapshotsOutput, error) {
	return &ec2svc.DescribeSnapshotsOutput{Snapshots: m.snaps}, nil
}

// =============================================================================
// Additional pins
// =============================================================================

// TestPR03b_LambdaColor_BrokenOverridesWave1 pins that a higher-precedence
// Broken signal wins over a lower-precedence Warn one.
//
// colorLambda is colorFromAnyFinding-only — the real fetcher
// (core/aws/lambda.go) enforces precedence itself via a single switch
// that emits exactly ONE Finding (last-update-failed > deprecated-runtime >
// lifecycle state > no-DLQ), so the test attaches the
// CodeLambdaDeprecatedRuntime / CodeLambdaLastUpdateFailed Finding the real
// fetcher would have chosen.
func TestPR03b_LambdaColor_BrokenOverridesWave1(t *testing.T) {
	td := resource.FindResourceType("lambda")
	if td == nil {
		t.Fatal("lambda type def missing")
	}

	// Inactive function with deprecated runtime → must be Broken (deprecated wins).
	r := resource.Resource{
		Type: "lambda",
		Findings: []domain.Finding{
			{Code: awsclient.CodeLambdaDeprecatedRuntime, Phrase: "runtime is end-of-life", Severity: domain.SevBroken, Source: "wave1"},
		},
		Fields: map[string]string{"state": "Inactive", "runtime": "python3.7"},
	}
	if got := td.Color(r); got != resource.ColorBroken {
		t.Errorf("inactive + deprecated runtime: Color = %v, want ColorBroken (deprecated runtime overrides wave1 SevWarn)", got)
	}

	// Pending function with last_update_status=Failed → must be Broken.
	r2 := resource.Resource{
		Type: "lambda",
		Findings: []domain.Finding{
			{Code: awsclient.CodeLambdaLastUpdateFailed, Phrase: "last update failed to apply", Severity: domain.SevBroken, Source: "wave1"},
		},
		Fields: map[string]string{"state": "Pending", "last_update_status": "Failed"},
	}
	if got := td.Color(r2); got != resource.ColorBroken {
		t.Errorf("pending + last_update_status=Failed: Color = %v, want ColorBroken", got)
	}
}

// TestPR03b_ENIFetcher_RequesterManagedSuppressesAvailableFinding pins that
// AWS-managed ENIs flagged via the RequesterManaged *bool field do NOT emit a
// CodeENIStateAvailable Finding even when Status is "available".
//
// AWS-managed ENIs (EFS, VPC endpoints, ELB) can carry InterfaceType
// "interface" with RequesterManaged true, so InterfaceType alone does not
// identify them.
func TestPR03b_ENIFetcher_RequesterManagedSuppressesAvailableFinding(t *testing.T) {
	// ENI with Status=available, RequesterManaged=true, InterfaceType="interface"
	// — this represents a real AWS-managed ENI (e.g. EFS mount target) that has
	// InterfaceType="interface" but is controlled by AWS via RequesterManaged.
	mock := &pr03bENIMock{
		enis: []ec2types.NetworkInterface{
			{
				NetworkInterfaceId: aws.String("eni-0123abcdef456789a"),
				Status:             ec2types.NetworkInterfaceStatusAvailable,
				InterfaceType:      ec2types.NetworkInterfaceTypeInterface,
				RequesterManaged:   aws.Bool(true),
				VpcId:              aws.String("vpc-0abc1234"),
				PrivateIpAddress:   aws.String("10.0.3.10"),
			},
		},
	}

	result, err := unit.BindPage("eni")(awsclient.FetchNetworkInterfacesPage(context.Background(), mock, ""))
	if err != nil {
		t.Fatalf("FetchNetworkInterfacesPage: unexpected error: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}
	r := result.Resources[0]

	// AWS-managed ENI: must NOT emit a warning finding
	if len(r.Findings) != 0 {
		t.Errorf("Findings count = %d, want 0 — RequesterManaged=true ENI must not emit CodeENIStateAvailable (AWS controls this interface)", len(r.Findings))
	}
}

// TestPR03b_ENIFetcher_AvailableNonRequesterEmitsFinding pins the inverse:
// non-requester-managed ENIs in available state DO get the cost-waste warning.
func TestPR03b_ENIFetcher_AvailableNonRequesterEmitsFinding(t *testing.T) {
	// ENI with Status=available, RequesterManaged=false — user-owned idle ENI
	mock := &pr03bENIMock{
		enis: []ec2types.NetworkInterface{
			{
				NetworkInterfaceId: aws.String("eni-0abc987def654321b"),
				Status:             ec2types.NetworkInterfaceStatusAvailable,
				InterfaceType:      ec2types.NetworkInterfaceTypeInterface,
				RequesterManaged:   aws.Bool(false),
				VpcId:              aws.String("vpc-0def5678"),
				PrivateIpAddress:   aws.String("10.0.4.20"),
			},
		},
	}

	result, err := unit.BindPage("eni")(awsclient.FetchNetworkInterfacesPage(context.Background(), mock, ""))
	if err != nil {
		t.Fatalf("FetchNetworkInterfacesPage: unexpected error: %v", err)
	}
	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}
	r := result.Resources[0]

	if len(r.Findings) != 1 {
		t.Fatalf("Findings count = %d, want 1 — non-requester-managed available ENI must emit CodeENIStateAvailable", len(r.Findings))
	}
	if r.Findings[0].Code != awsclient.CodeENIStateAvailable {
		t.Errorf("Findings[0].Code = %q, want %q", r.Findings[0].Code, awsclient.CodeENIStateAvailable)
	}
	if r.Findings[0].Severity != domain.SevWarn {
		t.Errorf("Findings[0].Severity = %v, want domain.SevWarn", r.Findings[0].Severity)
	}
	if r.Findings[0].Source != "wave1" {
		t.Errorf("Findings[0].Source = %q, want wave1", r.Findings[0].Source)
	}
}

// TestPR03b_EBFetcher_EmitsHealthAsWave1Finding: the EB fetcher emits a
// wave1 Finding for Yellow/Red/Grey health, because colorEB is
// colorFromAnyFinding-first (core/aws/catalog_compute.go) — it needs a
// Finding to color from, not a bare Fields["health"] read;
// ebEnvironmentFindings (core/aws/eb_codes.go) mirrors colorEB's own
// precedence. See qa_color_findings_conformance_test.go for the standing
// architectural gate.
func TestPR03b_EBFetcher_EmitsHealthAsWave1Finding(t *testing.T) {
	cases := []struct {
		name         string
		health       ebtypes.EnvironmentHealth
		status       ebtypes.EnvironmentStatus
		wantCode     domain.FindingCode
		wantSeverity domain.Severity
	}{
		{"Yellow", ebtypes.EnvironmentHealthYellow, ebtypes.EnvironmentStatusReady, awsclient.CodeEBHealthYellow, domain.SevWarn},
		{"Red", ebtypes.EnvironmentHealthRed, ebtypes.EnvironmentStatusReady, awsclient.CodeEBHealthRed, domain.SevBroken},
		{"Grey", ebtypes.EnvironmentHealthGrey, ebtypes.EnvironmentStatusReady, awsclient.CodeEBHealthGrey, domain.SevWarn},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mock := &pr03bEBMock{
				envs: []ebtypes.EnvironmentDescription{
					{
						EnvironmentName: aws.String("my-app-env"),
						EnvironmentId:   aws.String("e-abc123xyz"),
						ApplicationName: aws.String("my-app"),
						Health:          tc.health,
						Status:          tc.status,
						VersionLabel:    aws.String("v1.0.0"),
					},
				},
			}

			result, err := unit.BindPage("eb")(awsclient.FetchEBEnvironmentsPage(context.Background(), mock, ""))
			if err != nil {
				t.Fatalf("FetchEBEnvironmentsPage: unexpected error: %v", err)
			}
			if len(result.Resources) != 1 {
				t.Fatalf("expected 1 resource, got %d", len(result.Resources))
			}
			r := result.Resources[0]

			if len(r.Findings) != 1 {
				t.Fatalf("health=%s: Findings: got %d, want 1 (colorEB needs its own Finding to color from)", tc.name, len(r.Findings))
			}
			if r.Findings[0].Code != tc.wantCode {
				t.Errorf("health=%s: Findings[0].Code = %q, want %q", tc.name, r.Findings[0].Code, tc.wantCode)
			}
			if r.Findings[0].Severity != tc.wantSeverity {
				t.Errorf("health=%s: Findings[0].Severity = %v, want %v", tc.name, r.Findings[0].Severity, tc.wantSeverity)
			}
			if r.Findings[0].Source != "wave1" {
				t.Errorf("health=%s: Findings[0].Source = %q, want wave1", tc.name, r.Findings[0].Source)
			}
			// Fields["health"] carries the raw health value for detail
			// rendering.
			if r.Fields["health"] != tc.name {
				t.Errorf("health=%s: Fields[\"health\"]: got %q, want %q", tc.name, r.Fields["health"], tc.name)
			}
		})
	}
}

// =============================================================================
// Lambda Inactive emits a SevDim Finding
// =============================================================================

// TestPR03b_LambdaFetcher_InactiveEmitsDimFinding pins that Lambda Inactive
// state is treated as lifecycle-class: it is surfaced as a SevDim wave2
// Finding (CodeLambdaInactive), not SevWarn/SevBroken. SevDim keeps it out
// of the issue badge / ctrl+z filter (those only count SevBroken) while
// still making the state visible on the list/Attention surfaces.
func TestPR03b_LambdaFetcher_InactiveEmitsDimFinding(t *testing.T) {
	r := pr03bLambdaRow(t, lambdatypes.FunctionConfiguration{
		FunctionName: aws.String("evicted-worker"),
		Runtime:      lambdatypes.RuntimeNodejs24x,
		State:        lambdatypes.StateInactive,
		StateReason:  aws.String("The function was not invoked for 14 days"),
		DeadLetterConfig: &lambdatypes.DeadLetterConfig{
			TargetArn: aws.String("arn:aws:sqs:us-east-1:123456789012:evicted-worker-dlq"),
		},
	})

	if len(r.Findings) != 1 {
		t.Errorf("Inactive function: Findings = %d, want 1 (CodeLambdaInactive, SevDim)", len(r.Findings))
	}
	// The Color func reads the state field to return ColorDim.
	if r.Fields["state"] != "Inactive" {
		t.Errorf("Fields[\"state\"] = %q, want \"Inactive\"", r.Fields["state"])
	}
}

// =============================================================================
// EC2 state_reason_code registered in GetFieldKeys
// =============================================================================

// TestPR03b_EC2Fields_StateReasonCodeRegistered asserts that "state_reason_code"
// is declared in the EC2 SetFieldKeysForTest call. The EC2 fetcher writes this key
// (used by Color's Server.* branch), so it must be registered to appear in view
// column projections and pass the TestColumnKeysHaveProducers check.
func TestPR03b_EC2Fields_StateReasonCodeRegistered(t *testing.T) {
	keys := resource.GetFieldKeys("ec2")
	for _, k := range keys {
		if k == "state_reason_code" {
			return
		}
	}
	t.Errorf("ec2 SetFieldKeysForTest must include \"state_reason_code\" (written by FetchEC2Instances per PR-03b); registered keys: %v", keys)
}

// =============================================================================
// Lambda state registered in GetFieldKeys
// =============================================================================

// ListFunctions returns no State, so the wave-2 GetFunction read is its only
// writer, and a wave-1 rows write must carry it rather than blank it.
func TestPR03b_LambdaFields_StateRegistered(t *testing.T) {
	if keys := resource.GetIssueEnricherFieldKeys("lambda"); !slices.Contains(keys, "state") {
		t.Errorf("lambda IssueEnricherFieldKeys must include \"state\"; registered keys: %v", keys)
	}
	if keys := resource.GetFieldKeys("lambda"); slices.Contains(keys, "state") {
		t.Errorf("lambda FieldKeys must not include \"state\", which no wave-1 fetch writes; registered keys: %v", keys)
	}
}
