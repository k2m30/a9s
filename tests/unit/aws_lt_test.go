package unit

// aws_lt_test.go — fetcher and issue-enrichment tests for EC2 Launch
// Templates (docs/resources/lt.md).
//
// lt is an in-fetcher N+1 (DescribeLaunchTemplates + DescribeLaunchTemplate-
// Versions per template, Versions=["$Default"]): details-denied is
// fetcher-written (Source "wave1"). The imdsv1 signal, which takes an unset
// HttpTokens from the AMI's ImdsSupport, the unencrypted signal, which needs
// the Region's EBS encryption-by-default setting, and the deprecated-ami
// signal live in the enricher EnrichLTDeprecatedAMI. RawStruct is
// *awsclient.LTRaw{Template, DefaultVersion} — the same type on healthy and
// degraded (details-denied) rows, with DefaultVersion zero-valued on the latter.

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	smithy "github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo/fakes"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// fetchLTDemoPage fetches the shared demo fixture page; every demo template's
// default version is readable, so any error fails the test.
func fetchLTDemoPage(t *testing.T) resource.FetchResult {
	t.Helper()
	result, err := BindPage("lt")(awsclient.FetchLaunchTemplatesPage(context.Background(), fakes.NewEC2(), ""))
	if err != nil {
		t.Fatalf("FetchLaunchTemplatesPage over the demo: %v", err)
	}
	return result
}

type LTDeniedTemplateEC2 struct{ *fakes.EC2Fake }

func NewLTDeniedTemplateEC2() *LTDeniedTemplateEC2 {
	return &LTDeniedTemplateEC2{fakes.NewEC2()}
}

func (f *LTDeniedTemplateEC2) DescribeLaunchTemplates(ctx context.Context, in *ec2.DescribeLaunchTemplatesInput, opts ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplatesOutput, error) {
	out, err := f.EC2Fake.DescribeLaunchTemplates(ctx, in, opts...)
	if err != nil {
		return out, err
	}
	cp := *out
	cp.LaunchTemplates = append(slices.Clone(out.LaunchTemplates), ec2types.LaunchTemplate{
		LaunchTemplateId:     aws.String(fixtures.WarnLTDeniedID),
		LaunchTemplateName:   aws.String("warn-lt-denied"),
		DefaultVersionNumber: aws.Int64(2),
		LatestVersionNumber:  aws.Int64(2),
		CreatedBy:            aws.String("arn:aws:iam::123456789012:user/acme-platform-admin"),
		CreateTime:           aws.Time(time.Date(2025, 5, 5, 8, 0, 0, 0, time.UTC)),
		Tags: []ec2types.Tag{
			{Key: aws.String("Name"), Value: aws.String("warn-lt-denied")},
			{Key: aws.String("Environment"), Value: aws.String("staging")},
		},
	})
	return &cp, nil
}

func (f *LTDeniedTemplateEC2) DescribeLaunchTemplateVersions(ctx context.Context, in *ec2.DescribeLaunchTemplateVersionsInput, opts ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplateVersionsOutput, error) {
	if aws.ToString(in.LaunchTemplateId) == fixtures.WarnLTDeniedID {
		return nil, &smithy.GenericAPIError{
			Code:    "UnauthorizedOperation",
			Message: "You are not authorized to perform this operation. User: arn:aws:sts::123456789012:assumed-role/example-readonly/session is not authorized to perform: ec2:DescribeLaunchTemplateVersions",
		}
	}
	return f.EC2Fake.DescribeLaunchTemplateVersions(ctx, in, opts...)
}

func fetchLTDeniedPage(t *testing.T) resource.FetchResult {
	t.Helper()
	result, err := BindPage("lt")(awsclient.FetchLaunchTemplatesPage(context.Background(), NewLTDeniedTemplateEC2(), ""))
	if err == nil || !strings.Contains(err.Error(), fixtures.WarnLTDeniedID) {
		t.Fatalf("expected the details-denied composite error naming %q, got %v", fixtures.WarnLTDeniedID, err)
	}
	return result
}

// mustFindLTResource returns the resource with the given ID from a slice of
// fetched resources, failing the test if absent.
func mustFindLTResource(t *testing.T, resources []resource.Resource, id string) resource.Resource {
	t.Helper()
	for _, r := range resources {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("resource %q not found in fetch result", id)
	return resource.Resource{}
}

// ltAsRaw asserts RawStruct is the *awsclient.LTRaw pointer shape — the same
// type on healthy and degraded rows.
func ltAsRaw(t *testing.T, raw any) *awsclient.LTRaw {
	t.Helper()
	v, ok := raw.(*awsclient.LTRaw)
	if !ok {
		t.Fatalf("RawStruct = %T, want *awsclient.LTRaw", raw)
	}
	return v
}

// ltEC2Fake is a minimal EC2API fake for isolated adversarial cases not
// covered by the shared demo fixture set. It embeds the interface so only
// the two LT-relevant operations need real implementations — any other
// method call panics loudly (nil embedded interface), which doubles as a
// scope-creep guard: the lt fetcher must never call anything else.
type ltEC2Fake struct {
	awsclient.EC2API
	listOut    *ec2.DescribeLaunchTemplatesOutput
	listErr    error
	versions   map[string]*ec2.DescribeLaunchTemplateVersionsOutput
	versionErr map[string]error
}

func (f *ltEC2Fake) DescribeLaunchTemplates(
	_ context.Context, _ *ec2.DescribeLaunchTemplatesInput, _ ...func(*ec2.Options),
) (*ec2.DescribeLaunchTemplatesOutput, error) {
	return f.listOut, f.listErr
}

func (f *ltEC2Fake) DescribeLaunchTemplateVersions(
	_ context.Context, params *ec2.DescribeLaunchTemplateVersionsInput, _ ...func(*ec2.Options),
) (*ec2.DescribeLaunchTemplateVersionsOutput, error) {
	id := aws.ToString(params.LaunchTemplateId)
	if err, ok := f.versionErr[id]; ok {
		return nil, err
	}
	out, ok := f.versions[id]
	if !ok {
		return nil, fmt.Errorf("launch template %q not found", id)
	}

	// Honor params.Versions the way the real EC2 API does — "$Default"
	// matches only the version flagged DefaultVersion=true; anything else is
	// matched by exact VersionNumber. A multi-version fixture then catches a
	// fetcher that reads whatever version sits at index 0 instead of
	// requesting Versions=["$Default"].
	wantDefault := false
	wantNumbers := map[int64]bool{}
	for _, v := range params.Versions {
		if v == "$Default" {
			wantDefault = true
			continue
		}
		var n int64
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
			wantNumbers[n] = true
		}
	}
	filtered := &ec2.DescribeLaunchTemplateVersionsOutput{}
	for _, v := range out.LaunchTemplateVersions {
		if (wantDefault && aws.ToBool(v.DefaultVersion)) || wantNumbers[aws.ToInt64(v.VersionNumber)] {
			filtered.LaunchTemplateVersions = append(filtered.LaunchTemplateVersions, v)
		}
	}
	return filtered, nil
}

var _ awsclient.EC2API = (*ltEC2Fake)(nil)

func TestFetchLaunchTemplatesPage_HealthySilence(t *testing.T) {
	result := fetchLTDemoPage(t)
	r := mustFindLTResource(t, result.Resources, fixtures.ProdWebLTID)

	if len(r.Findings) != 0 {
		t.Errorf("Findings: expected 0 for a healthy template, got %d: %+v", len(r.Findings), r.Findings)
	}
	if domain.StatusPhrase(r.Findings) != "" {
		t.Errorf(`Status cell = %q, want "" (S4 blank on a healthy row)`, domain.StatusPhrase(r.Findings))
	}
}

func TestFetchLaunchTemplatesPage_ResourceIDAndNameMapping(t *testing.T) {
	result := fetchLTDemoPage(t)
	r := mustFindLTResource(t, result.Resources, fixtures.ProdWebLTID)

	if r.ID != fixtures.ProdWebLTID {
		t.Errorf("ID = %q, want LaunchTemplateId %q", r.ID, fixtures.ProdWebLTID)
	}
	if r.Fields["name"] != "prod-web-lt" {
		t.Errorf(`Fields["name"] = %q, want %q (LaunchTemplateName)`, r.Fields["name"], "prod-web-lt")
	}
	raw := ltAsRaw(t, r.RawStruct)
	if aws.ToString(raw.Template.LaunchTemplateId) != fixtures.ProdWebLTID {
		t.Errorf("RawStruct.Template.LaunchTemplateId = %q, want %q", aws.ToString(raw.Template.LaunchTemplateId), fixtures.ProdWebLTID)
	}
}

// enrichLTDemoPage runs the lt Wave 2 enricher over the demo page against the
// demo EC2 fake, which answers DescribeImages for the templates' AMIs.
func enrichLTDemoPage(t *testing.T, result resource.FetchResult) awsclient.IssueEnricherResult {
	t.Helper()
	res, err := awsclient.EnrichLTDeprecatedAMI(context.Background(), &awsclient.ServiceClients{EC2: fakes.NewEC2()}, result.Resources, nil)
	if err != nil {
		t.Fatalf("EnrichLTDeprecatedAMI: %v", err)
	}
	return res
}

// An explicit HttpTokens=optional allows IMDSv1 whatever the AMI says; the
// Wave 2 enricher, which owns the IMDSv1 signal, raises it.
func TestFetchLaunchTemplatesPage_IMDSv1Explicit(t *testing.T) {
	result := fetchLTDemoPage(t)
	findings := enrichLTDemoPage(t, result).Findings[fixtures.WarnLTIMDSv1ID]

	if len(findings) != 1 {
		t.Fatalf("Findings: expected exactly 1, got %d: %+v", len(findings), findings)
	}
	f := findings[0]
	if f.Code != "lt.warn.imdsv1" {
		t.Errorf("Code = %q, want %q", f.Code, "lt.warn.imdsv1")
	}
	if f.Phrase != "IMDSv1 allowed" {
		t.Errorf("Phrase = %q, want %q", f.Phrase, "IMDSv1 allowed")
	}
	if f.Severity != domain.SevWarn {
		t.Errorf("Severity = %v, want SevWarn", f.Severity)
	}
	const wantDetail = "Instances launched from this template answer metadata requests without a session token, so a request-forgery bug in anything they run can read the attached role's credentials. Set the template's metadata options to require tokens, then launch a new version."
	if f.Detail != wantDetail {
		t.Errorf("Detail = %q, want %q", f.Detail, wantDetail)
	}
}

// MetadataOptions nil takes the AMI's default, and an AMI with no
// ImdsSupport leaves IMDSv1 allowed, so it fires the same finding as an
// explicit optional.

func TestFetchLaunchTemplatesPage_IMDSv1DefaultTrapWitness(t *testing.T) {
	result := fetchLTDemoPage(t)
	findings := enrichLTDemoPage(t, result).Findings[fixtures.WarnLTIMDSv1DefaultID]

	if len(findings) != 1 {
		t.Fatalf("Findings: expected exactly 1 (MetadataOptions nil on an AMI with no ImdsSupport), got %d: %+v", len(findings), findings)
	}
	f := findings[0]
	if f.Code != "lt.warn.imdsv1" {
		t.Errorf("Code = %q, want %q (nil MetadataOptions must fire the SAME imdsv1 finding as explicit optional)", f.Code, "lt.warn.imdsv1")
	}
	if f.Phrase != "IMDSv1 allowed" {
		t.Errorf("Phrase = %q, want %q", f.Phrase, "IMDSv1 allowed")
	}
	if f.Severity != domain.SevWarn {
		t.Errorf("Severity = %v, want SevWarn", f.Severity)
	}
}

// An explicit Encrypted=false gives an unencrypted volume only while the
// Region does not encrypt new volumes by default, so the verdict needs
// GetEbsEncryptionByDefault and arrives with Wave 2; the demo Region has it
// off.
func TestFetchLaunchTemplatesPage_UnencryptedExplicit(t *testing.T) {
	result := fetchLTDemoPage(t)
	findings := enrichLTDemoPage(t, result).Findings[fixtures.WarnLTUnencryptedID]

	if len(findings) != 1 {
		t.Fatalf("Findings: expected exactly 1, got %d: %+v", len(findings), findings)
	}
	f := findings[0]
	if f.Code != "lt.warn.unencrypted" {
		t.Errorf("Code = %q, want %q", f.Code, "lt.warn.unencrypted")
	}
	if f.Phrase != "EBS encryption disabled" {
		t.Errorf("Phrase = %q, want %q", f.Phrase, "EBS encryption disabled")
	}
	if f.Severity != domain.SevWarn {
		t.Errorf("Severity = %v, want SevWarn", f.Severity)
	}
	const wantDetail = "A block device in this template sets encryption off explicitly and the Region does not encrypt new EBS volumes by default, so every instance launched from it gets an unencrypted volume. Remove the override or set it to encrypted and publish a new template version, or turn on EBS encryption by default for the Region."
	if f.Detail != wantDetail {
		t.Errorf("Detail = %q, want %q", f.Detail, wantDetail)
	}
}

// nil Ebs.Encrypted is never treated as unencrypted: default-encryption
// accounts make nil legitimate.

func TestFetchLaunchTemplatesPage_UnencryptedNilSilent(t *testing.T) {
	const id = "lt-0nilencrypted0001a"
	fake := &ltEC2Fake{
		listOut: &ec2.DescribeLaunchTemplatesOutput{
			LaunchTemplates: []ec2types.LaunchTemplate{
				{
					LaunchTemplateId:     aws.String(id),
					LaunchTemplateName:   aws.String("nil-encrypted-witness"),
					DefaultVersionNumber: aws.Int64(1),
					LatestVersionNumber:  aws.Int64(1),
				},
			},
		},
		versions: map[string]*ec2.DescribeLaunchTemplateVersionsOutput{
			id: {
				LaunchTemplateVersions: []ec2types.LaunchTemplateVersion{
					{
						LaunchTemplateId: aws.String(id),
						VersionNumber:    aws.Int64(1),
						DefaultVersion:   aws.Bool(true),
						LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
							MetadataOptions: &ec2types.LaunchTemplateInstanceMetadataOptions{
								HttpTokens: ec2types.LaunchTemplateHttpTokensStateRequired,
							},
							BlockDeviceMappings: []ec2types.LaunchTemplateBlockDeviceMapping{
								{
									DeviceName: aws.String("/dev/xvda"),
									Ebs: &ec2types.LaunchTemplateEbsBlockDevice{
										// Encrypted intentionally left nil — must NOT be
										// treated as Encrypted=false.
										VolumeSize: aws.Int32(20),
									},
								},
							},
						},
					},
				},
			},
		},
	}
	result, err := BindPage("lt")(awsclient.FetchLaunchTemplatesPage(context.Background(), fake, ""))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	r := mustFindLTResource(t, result.Resources, id)
	if len(r.Findings) != 0 {
		t.Errorf("nil Ebs.Encrypted must not raise a finding, got Findings: %+v", r.Findings)
	}
}

// HttpEndpoint == disabled means the metadata service is unreachable
// entirely; HttpTokens is moot and does not fire the imdsv1 finding
// regardless of its value.

func TestFetchLaunchTemplatesPage_IMDSv1_EndpointDisabled_NoFinding(t *testing.T) {
	const id = "lt-0endpointdisabled01"
	fake := &ltEC2Fake{
		listOut: &ec2.DescribeLaunchTemplatesOutput{
			LaunchTemplates: []ec2types.LaunchTemplate{
				{
					LaunchTemplateId:     aws.String(id),
					LaunchTemplateName:   aws.String("endpoint-disabled-witness"),
					DefaultVersionNumber: aws.Int64(1),
					LatestVersionNumber:  aws.Int64(1),
				},
			},
		},
		versions: map[string]*ec2.DescribeLaunchTemplateVersionsOutput{
			id: {
				LaunchTemplateVersions: []ec2types.LaunchTemplateVersion{
					{
						LaunchTemplateId: aws.String(id),
						VersionNumber:    aws.Int64(1),
						DefaultVersion:   aws.Bool(true),
						LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
							MetadataOptions: &ec2types.LaunchTemplateInstanceMetadataOptions{
								// HttpTokens is deliberately the value that WOULD fire
								// imdsv1 on its own (optional, not required) — the only
								// thing suppressing the finding must be HttpEndpoint
								// being disabled.
								HttpTokens:   ec2types.LaunchTemplateHttpTokensStateOptional,
								HttpEndpoint: ec2types.LaunchTemplateInstanceMetadataEndpointStateDisabled,
							},
						},
					},
				},
			},
		},
	}
	result, err := BindPage("lt")(awsclient.FetchLaunchTemplatesPage(context.Background(), fake, ""))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	r := mustFindLTResource(t, result.Resources, id)
	if len(r.Findings) != 0 {
		t.Errorf("HttpEndpoint=disabled (metadata service unreachable) must suppress the imdsv1 finding regardless of HttpTokens=optional, got Findings: %+v", r.Findings)
	}
}

// IMDSv1 and unencrypted on one template: the fetcher writes neither, and the
// Wave 2 enricher raises both on the same row.

func TestFetchLaunchTemplatesPage_MultiStackOrdered(t *testing.T) {
	result := fetchLTDemoPage(t)
	r := mustFindLTResource(t, result.Resources, fixtures.WarnLTMultiID)
	if len(r.Findings) != 0 {
		t.Errorf("fetcher findings = %+v, want none: both signals need Wave 2 reads", r.Findings)
	}
	findings := enrichLTDemoPage(t, result).Findings[fixtures.WarnLTMultiID]
	for _, code := range []domain.FindingCode{"lt.warn.imdsv1", "lt.warn.unencrypted"} {
		if !hasCode(findings, code) {
			t.Errorf("%s: Wave 2 raised no %s: %+v", fixtures.WarnLTMultiID, code, findings)
		}
	}
}

// A denied DescribeLaunchTemplateVersions keeps the row, built from list
// fields (Fields["name"], Template.DefaultVersionNumber/LatestVersionNumber),
// with DefaultVersion zero-valued and the lt.warn.details_denied finding
// appended; the composite error names the id.

func TestFetchLaunchTemplatesPage_DetailsDeniedRich(t *testing.T) {
	result := fetchLTDeniedPage(t)
	r := mustFindLTResource(t, result.Resources, fixtures.WarnLTDeniedID)

	if r.Fields["name"] != "warn-lt-denied" {
		t.Errorf(`Fields["name"] = %q, want %q (list fields kept on a degraded row)`, r.Fields["name"], "warn-lt-denied")
	}

	raw := ltAsRaw(t, r.RawStruct)
	if aws.ToString(raw.Template.LaunchTemplateId) != fixtures.WarnLTDeniedID {
		t.Errorf("RawStruct.Template.LaunchTemplateId = %q, want %q", aws.ToString(raw.Template.LaunchTemplateId), fixtures.WarnLTDeniedID)
	}
	if aws.ToInt64(raw.Template.DefaultVersionNumber) != 2 {
		t.Errorf("RawStruct.Template.DefaultVersionNumber = %d, want 2 (list field kept)", aws.ToInt64(raw.Template.DefaultVersionNumber))
	}
	if aws.ToInt64(raw.Template.LatestVersionNumber) != 2 {
		t.Errorf("RawStruct.Template.LatestVersionNumber = %d, want 2 (list field kept)", aws.ToInt64(raw.Template.LatestVersionNumber))
	}
	if !reflect.DeepEqual(raw.DefaultVersion, ec2types.LaunchTemplateVersion{}) {
		t.Errorf("RawStruct.DefaultVersion = %+v, want the zero value (DescribeLaunchTemplateVersions was denied)", raw.DefaultVersion)
	}

	if len(r.Findings) != 1 {
		t.Fatalf("Findings: expected exactly 1 (details-denied only), got %d: %+v", len(r.Findings), r.Findings)
	}
	f := r.Findings[0]
	if f.Code != awsclient.DetailsDeniedCode("lt") {
		t.Errorf("Findings[0].Code = %q, want %q", f.Code, awsclient.DetailsDeniedCode("lt"))
	}
	if f.Phrase != "details denied" {
		t.Errorf("Findings[0].Phrase = %q, want %q", f.Phrase, "details denied")
	}
	if f.Severity != domain.SevWarn {
		t.Errorf("Findings[0].Severity = %v, want SevWarn", f.Severity)
	}
	const wantDetail = "Reading this template's default version was denied, so its metadata, block-device and image settings are unjudged rather than clean. Grant the role you browse with permission to read launch template versions, then refresh."
	if f.Detail != wantDetail {
		t.Errorf("Findings[0].Detail = %q, want %q (lt-specific S5 sentence, not the generic degraded_resource.go text)", f.Detail, wantDetail)
	}
	if domain.StatusPhrase(r.Findings) != "details denied" {
		t.Errorf(`Status cell = %q, want %q`, domain.StatusPhrase(r.Findings), "details denied")
	}
}

// AccessDenied on DescribeLaunchTemplates is an error, never an empty
// successful result.

func TestFetchLaunchTemplatesPage_ListDeniedIsError(t *testing.T) {
	fake := &ltEC2Fake{
		listErr: &smithy.GenericAPIError{
			Code:    "UnauthorizedOperation",
			Message: "You are not authorized to perform ec2:DescribeLaunchTemplates",
		},
	}
	result, err := BindPage("lt")(awsclient.FetchLaunchTemplatesPage(context.Background(), fake, ""))
	if err == nil {
		t.Fatal("FetchLaunchTemplatesPage must return a non-nil error when DescribeLaunchTemplates is denied — never an empty successful result")
	}
	if !strings.Contains(err.Error(), "UnauthorizedOperation") {
		t.Errorf("error = %q, want it to contain %q", err.Error(), "UnauthorizedOperation")
	}
	if len(result.Resources) != 0 {
		t.Errorf("Resources: expected 0 on error, got %d", len(result.Resources))
	}
}

// 5 listed, 2 DescribeLaunchTemplateVersions fail → 5 rows (2 degraded) and
// a composite error naming both, in "N of M" form.

func TestFetchLaunchTemplatesPage_PartialDescribe(t *testing.T) {
	ids := []string{"lt-partial-a", "lt-partial-b", "lt-partial-c", "lt-partial-denied", "lt-partial-missing"}
	listed := make([]ec2types.LaunchTemplate, len(ids))
	for i, id := range ids {
		listed[i] = ec2types.LaunchTemplate{
			LaunchTemplateId:     aws.String(id),
			LaunchTemplateName:   aws.String(id),
			DefaultVersionNumber: aws.Int64(1),
			LatestVersionNumber:  aws.Int64(1),
		}
	}
	healthyVersion := func(id string) *ec2.DescribeLaunchTemplateVersionsOutput {
		return &ec2.DescribeLaunchTemplateVersionsOutput{
			LaunchTemplateVersions: []ec2types.LaunchTemplateVersion{
				{
					LaunchTemplateId: aws.String(id),
					VersionNumber:    aws.Int64(1),
					DefaultVersion:   aws.Bool(true),
					LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
						MetadataOptions: &ec2types.LaunchTemplateInstanceMetadataOptions{
							HttpTokens: ec2types.LaunchTemplateHttpTokensStateRequired,
						},
					},
				},
			},
		}
	}
	fake := &ltEC2Fake{
		listOut: &ec2.DescribeLaunchTemplatesOutput{LaunchTemplates: listed},
		versions: map[string]*ec2.DescribeLaunchTemplateVersionsOutput{
			"lt-partial-a": healthyVersion("lt-partial-a"),
			"lt-partial-b": healthyVersion("lt-partial-b"),
			"lt-partial-c": healthyVersion("lt-partial-c"),
		},
		versionErr: map[string]error{
			"lt-partial-denied":  &smithy.GenericAPIError{Code: "UnauthorizedOperation", Message: "not authorized"},
			"lt-partial-missing": &smithy.GenericAPIError{Code: "InternalError", Message: "internal error"},
		},
	}
	result, err := BindPage("lt")(awsclient.FetchLaunchTemplatesPage(context.Background(), fake, ""))
	if err == nil {
		t.Fatal("FetchLaunchTemplatesPage must return a composite error when DescribeLaunchTemplateVersions fails for some templates")
	}
	seen := make(map[string]int, len(ids))
	for _, r := range result.Resources {
		seen[r.ID]++
	}
	for _, id := range ids {
		if seen[id] != 1 {
			t.Errorf("listed template %q: retained %d times, want exactly 1 — a denied/missing describe must never make a listed template vanish or duplicate", id, seen[id])
		}
	}
	if len(result.Resources) != len(ids) {
		t.Errorf("got %d resources, want %d (no extra rows beyond the listed set)", len(result.Resources), len(ids))
	}

	// lt-partial-denied → UnauthorizedOperation (EC2's authorization-denied
	// code) → "details denied"; lt-partial-missing → InternalError (non-auth)
	// → the neutral "details unavailable". A failed read must never read as
	// an IAM denial, and EC2 denials do not use the "AccessDenied" code.
	wantPhrase := map[string]string{"lt-partial-denied": "details denied", "lt-partial-missing": "details unavailable"}
	for _, r := range result.Resources {
		if phrase, ok := wantPhrase[r.ID]; ok {
			if len(r.Findings) != 1 || r.Findings[0].Phrase != phrase {
				t.Errorf("degraded row %q must carry exactly the %q finding, got %+v", r.ID, phrase, r.Findings)
			}
			continue
		}
		if len(r.Findings) != 0 {
			t.Errorf("healthy row %q: expected 0 findings, got %+v", r.ID, r.Findings)
		}
	}

	errStr := err.Error()
	for _, want := range []string{"lt-partial-denied", "lt-partial-missing", "UnauthorizedOperation", "InternalError", "2 of 5"} {
		if !strings.Contains(errStr, want) {
			t.Errorf("composite error must contain %q, got: %q", want, errStr)
		}
	}
}

// DescribeLaunchTemplateVersions can return more than one version; the
// fetcher uses the one flagged DefaultVersion=true. The non-default entry
// here is listed first and is IMDSv1-vulnerable, so a fetcher that reads
// index 0 would surface that finding on the wrong version.

func TestFetchLaunchTemplatesPage_UsesDefaultVersionNotFirstListed(t *testing.T) {
	const id = "lt-0defaultversion001a"
	fake := &ltEC2Fake{
		listOut: &ec2.DescribeLaunchTemplatesOutput{
			LaunchTemplates: []ec2types.LaunchTemplate{
				{
					LaunchTemplateId:     aws.String(id),
					LaunchTemplateName:   aws.String("default-version-witness"),
					DefaultVersionNumber: aws.Int64(2),
					LatestVersionNumber:  aws.Int64(3),
				},
			},
		},
		versions: map[string]*ec2.DescribeLaunchTemplateVersionsOutput{
			id: {
				LaunchTemplateVersions: []ec2types.LaunchTemplateVersion{
					{
						LaunchTemplateId: aws.String(id),
						VersionNumber:    aws.Int64(3),
						DefaultVersion:   aws.Bool(false),
						LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
							MetadataOptions: &ec2types.LaunchTemplateInstanceMetadataOptions{
								HttpTokens: ec2types.LaunchTemplateHttpTokensStateOptional,
							},
						},
					},
					{
						LaunchTemplateId: aws.String(id),
						VersionNumber:    aws.Int64(2),
						DefaultVersion:   aws.Bool(true),
						LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
							MetadataOptions: &ec2types.LaunchTemplateInstanceMetadataOptions{
								HttpTokens: ec2types.LaunchTemplateHttpTokensStateRequired,
							},
						},
					},
				},
			},
		},
	}
	result, err := BindPage("lt")(awsclient.FetchLaunchTemplatesPage(context.Background(), fake, ""))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	r := mustFindLTResource(t, result.Resources, id)
	raw := ltAsRaw(t, r.RawStruct)
	if got := aws.ToInt64(raw.DefaultVersion.VersionNumber); got != 2 {
		t.Fatalf("RawStruct.DefaultVersion.VersionNumber = %d, want 2 (the $Default version, not the first-listed version 3)", got)
	}
	if len(r.Findings) != 0 {
		t.Errorf("the $Default version (2) has HttpTokens=required and raises no finding; got %+v — the fetcher picked the wrong version", r.Findings)
	}
}

// A resolve:ssm: ImageId is a healthy, finding-free template.

func TestFetchLaunchTemplatesPage_SSMAmiReferenceProducesNoFinding(t *testing.T) {
	result := fetchLTDemoPage(t)
	r := mustFindLTResource(t, result.Resources, fixtures.SSMAmiLTID)

	if len(r.Findings) != 0 {
		t.Errorf("Findings: expected 0 for a healthy resolve:ssm: template, got %d: %+v", len(r.Findings), r.Findings)
	}
}

// default != latest with zero references never raises a finding on its own.

func TestFetchLaunchTemplatesPage_WaveThreeAntiTests(t *testing.T) {
	result := fetchLTDemoPage(t)

	forbidden := []string{"$Latest", "UserData", "GetInstanceProfile", "GetParameter", "DescribeImages"}
	for _, r := range result.Resources {
		for _, f := range r.Findings {
			for _, s := range forbidden {
				if strings.Contains(f.Phrase, s) || strings.Contains(f.Detail, s) {
					t.Errorf("resource %q: Finding %+v must never surface Wave-3 out-of-scope text %q", r.ID, f, s)
				}
			}
		}
	}

	// default(2) != latest(5), zero SG/BDM/NI references, healthy IMDSv2 —
	// a pending-rollout latest version is display-only, never an attention
	// signal.
	const id = "lt-0defaultnelatest01a"
	fake := &ltEC2Fake{
		listOut: &ec2.DescribeLaunchTemplatesOutput{
			LaunchTemplates: []ec2types.LaunchTemplate{
				{
					LaunchTemplateId:     aws.String(id),
					LaunchTemplateName:   aws.String("default-ne-latest-witness"),
					DefaultVersionNumber: aws.Int64(2),
					LatestVersionNumber:  aws.Int64(5),
				},
			},
		},
		versions: map[string]*ec2.DescribeLaunchTemplateVersionsOutput{
			id: {
				LaunchTemplateVersions: []ec2types.LaunchTemplateVersion{
					{
						LaunchTemplateId: aws.String(id),
						VersionNumber:    aws.Int64(2),
						DefaultVersion:   aws.Bool(true),
						LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
							MetadataOptions: &ec2types.LaunchTemplateInstanceMetadataOptions{
								HttpTokens: ec2types.LaunchTemplateHttpTokensStateRequired,
							},
						},
					},
				},
			},
		},
	}
	single, err := BindPage("lt")(awsclient.FetchLaunchTemplatesPage(context.Background(), fake, ""))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	r := mustFindLTResource(t, single.Resources, id)
	if len(r.Findings) != 0 {
		t.Errorf("default(2) != latest(5) with zero references must not raise a finding, got Findings: %+v", r.Findings)
	}
}

// EnrichLTDeprecatedAMI is a cache-scan enricher over the loaded "ami"
// ResourceCache, with zero SDK calls.

// ltAMICache builds an "ami" ResourceCache entry from the REAL demo AMI
// fixtures (FetchAMIsPage + fakes.NewEC2()), so the enricher tests exercise
// the actual shipped fixture graph rather than a synthetic stand-in.
func ltAMICache(t *testing.T) resource.ResourceCache {
	t.Helper()
	result, err := BindPage("ami")(awsclient.FetchAMIsPage(context.Background(), fakes.NewEC2(), ""))
	if err != nil {
		t.Fatalf("FetchAMIsPage: %v", err)
	}
	return resource.ResourceCache{
		"ami": resource.ResourceCacheEntry{Resources: result.Resources},
	}
}

func TestEnrichLTDeprecatedAMI_DeprecatedFindsFinding(t *testing.T) {
	demo := fetchLTDemoPage(t)
	lt := mustFindLTResource(t, demo.Resources, fixtures.WarnLTDeprecatedAMIID)

	clients := &awsclient.ServiceClients{EC2: fakes.NewEC2()}
	result, err := awsclient.EnrichLTDeprecatedAMI(context.Background(), clients, []resource.Resource{lt}, ltAMICache(t))
	if err != nil {
		t.Fatalf("EnrichLTDeprecatedAMI returned error: %v", err)
	}

	findings := result.Findings[fixtures.WarnLTDeprecatedAMIID]
	if len(findings) != 1 {
		t.Fatalf("Findings[%s]: expected exactly 1, got %d: %+v", fixtures.WarnLTDeprecatedAMIID, len(findings), findings)
	}
	f := findings[0]
	if f.Code != "lt.warn.deprecated_ami" {
		t.Errorf("Code = %q, want %q", f.Code, "lt.warn.deprecated_ami")
	}
	if f.Phrase != "deprecated AMI" {
		t.Errorf("Phrase = %q, want %q", f.Phrase, "deprecated AMI")
	}
	if f.Severity != domain.SevWarn {
		t.Errorf("Severity = %v, want SevWarn", f.Severity)
	}
	const wantDetail = "The template's default version launches an image AWS has deprecated, so every instance this template creates starts from something no longer maintained. Update the default version to a current image before the next scale-out uses it."
	if f.Detail != wantDetail {
		t.Errorf("Detail = %q, want %q", f.Detail, wantDetail)
	}
}

func TestEnrichLTDeprecatedAMI_CurrentAMINoFinding(t *testing.T) {
	demo := fetchLTDemoPage(t)
	lt := mustFindLTResource(t, demo.Resources, fixtures.ProdWebLTID)

	clients := &awsclient.ServiceClients{EC2: fakes.NewEC2()}
	result, err := awsclient.EnrichLTDeprecatedAMI(context.Background(), clients, []resource.Resource{lt}, ltAMICache(t))
	if err != nil {
		t.Fatalf("EnrichLTDeprecatedAMI returned error: %v", err)
	}
	if len(result.Findings[fixtures.ProdWebLTID]) != 0 {
		t.Errorf("Findings[%s]: expected 0 (ImageId present but not past DeprecationTime), got %+v",
			fixtures.ProdWebLTID, result.Findings[fixtures.ProdWebLTID])
	}
}

func TestEnrichLTDeprecatedAMI_SSMReferenceNoFinding(t *testing.T) {
	demo := fetchLTDemoPage(t)
	lt := mustFindLTResource(t, demo.Resources, fixtures.SSMAmiLTID)

	clients := &awsclient.ServiceClients{EC2: fakes.NewEC2()}
	result, err := awsclient.EnrichLTDeprecatedAMI(context.Background(), clients, []resource.Resource{lt}, ltAMICache(t))
	if err != nil {
		t.Fatalf("EnrichLTDeprecatedAMI returned error: %v", err)
	}
	if len(result.Findings[fixtures.SSMAmiLTID]) != 0 {
		t.Errorf("Findings[%s]: expected 0 (resolve:ssm: reference is never a pivot), got %+v",
			fixtures.SSMAmiLTID, result.Findings[fixtures.SSMAmiLTID])
	}
}

// TestEnrichLTDeprecatedAMI_DetailsDeniedRowNoPanic feeds the enricher the
// REAL details-denied degraded row (zero-valued DefaultVersion, nil
// LaunchTemplateData — see TestFetchLaunchTemplatesPage_DetailsDeniedRich)
// against a fully loaded, non-empty AMI cache: the nil-LaunchTemplateData
// guard must skip it silently, never panic on the nil ImageId dereference.
func TestEnrichLTDeprecatedAMI_DetailsDeniedRowNoPanic(t *testing.T) {
	demo := fetchLTDeniedPage(t)
	lt := mustFindLTResource(t, demo.Resources, fixtures.WarnLTDeniedID)
	raw := ltAsRaw(t, lt.RawStruct)
	if raw.DefaultVersion.LaunchTemplateData != nil {
		t.Fatalf("precondition: expected a nil LaunchTemplateData on the details-denied row, got %+v", raw.DefaultVersion.LaunchTemplateData)
	}

	clients := &awsclient.ServiceClients{EC2: fakes.NewEC2()}
	result, err := awsclient.EnrichLTDeprecatedAMI(context.Background(), clients, []resource.Resource{lt}, ltAMICache(t))
	if err != nil {
		t.Fatalf("EnrichLTDeprecatedAMI returned error: %v", err)
	}
	if len(result.Findings[fixtures.WarnLTDeniedID]) != 0 {
		t.Errorf("Findings[%s]: expected 0 (nil LaunchTemplateData must never produce a finding), got %+v",
			fixtures.WarnLTDeniedID, result.Findings[fixtures.WarnLTDeniedID])
	}
}

func TestEnrichLTDeprecatedAMI_ImageIDAbsentFromCacheNoFinding(t *testing.T) {
	const id = "lt-0unknownami000001a"
	lt := resource.Resource{
		ID: id,
		RawStruct: &awsclient.LTRaw{
			Template: ec2types.LaunchTemplate{LaunchTemplateId: aws.String(id)},
			DefaultVersion: ec2types.LaunchTemplateVersion{
				LaunchTemplateData: &ec2types.ResponseLaunchTemplateData{
					ImageId: aws.String("ami-0notinanycache0001"),
				},
			},
		},
	}

	clients := &awsclient.ServiceClients{EC2: fakes.NewEC2()}
	result, err := awsclient.EnrichLTDeprecatedAMI(context.Background(), clients, []resource.Resource{lt}, ltAMICache(t))
	if err != nil {
		t.Fatalf("EnrichLTDeprecatedAMI returned error: %v", err)
	}
	if len(result.Findings[id]) != 0 {
		t.Errorf("Findings[%s]: expected 0 (ImageId absent from the loaded ami cache is not deregistered), got %+v", id, result.Findings[id])
	}
}

func TestEnrichLTDeprecatedAMI_NoAMICacheLoadedSkipsSilently(t *testing.T) {
	demo := fetchLTDemoPage(t)
	lt := mustFindLTResource(t, demo.Resources, fixtures.WarnLTDeprecatedAMIID)

	clients := &awsclient.ServiceClients{EC2: fakes.NewEC2()}
	result, err := awsclient.EnrichLTDeprecatedAMI(context.Background(), clients, []resource.Resource{lt}, resource.ResourceCache{})
	if err != nil {
		t.Fatalf("EnrichLTDeprecatedAMI returned error: %v", err)
	}
	if len(result.Findings[fixtures.WarnLTDeprecatedAMIID]) != 0 {
		t.Errorf("Findings[%s]: expected 0 when the ami cache is not loaded, got %+v",
			fixtures.WarnLTDeprecatedAMIID, result.Findings[fixtures.WarnLTDeprecatedAMIID])
	}
}
