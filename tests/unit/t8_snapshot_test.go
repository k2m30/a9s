package unit

import (
	"context"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
)

// t8EC2 answers the EC2 list calls the ebs-snap, ami, sg, eni and lt fetchers
// make. The embedded snapshot fake answers the account-wide public-share walk
// with nothing, so no snapshot in these cases is public.
type t8EC2 struct {
	*pw1EBSSnapFake
	images    []ec2types.Image
	groups    []ec2types.SecurityGroup
	enis      []ec2types.NetworkInterface
	templates []ec2types.LaunchTemplate
	versions  map[string]ec2types.LaunchTemplateVersion
}

func newT8EC2(snaps ...ec2types.Snapshot) *t8EC2 {
	return &t8EC2{pw1EBSSnapFake: &pw1EBSSnapFake{all: snaps}, versions: map[string]ec2types.LaunchTemplateVersion{}}
}

func (f *t8EC2) DescribeImages(context.Context, *ec2.DescribeImagesInput, ...func(*ec2.Options)) (*ec2.DescribeImagesOutput, error) {
	return &ec2.DescribeImagesOutput{Images: f.images}, nil
}

func (f *t8EC2) DescribeSecurityGroups(context.Context, *ec2.DescribeSecurityGroupsInput, ...func(*ec2.Options)) (*ec2.DescribeSecurityGroupsOutput, error) {
	return &ec2.DescribeSecurityGroupsOutput{SecurityGroups: f.groups}, nil
}

func (f *t8EC2) DescribeNetworkInterfaces(context.Context, *ec2.DescribeNetworkInterfacesInput, ...func(*ec2.Options)) (*ec2.DescribeNetworkInterfacesOutput, error) {
	return &ec2.DescribeNetworkInterfacesOutput{NetworkInterfaces: f.enis}, nil
}

func (f *t8EC2) DescribeLaunchTemplates(context.Context, *ec2.DescribeLaunchTemplatesInput, ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplatesOutput, error) {
	return &ec2.DescribeLaunchTemplatesOutput{LaunchTemplates: f.templates}, nil
}

func (f *t8EC2) DescribeLaunchTemplateVersions(_ context.Context, in *ec2.DescribeLaunchTemplateVersionsInput, _ ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplateVersionsOutput, error) {
	v, ok := f.versions[aws.ToString(in.LaunchTemplateId)]
	if !ok {
		return &ec2.DescribeLaunchTemplateVersionsOutput{}, nil
	}
	return &ec2.DescribeLaunchTemplateVersionsOutput{LaunchTemplateVersions: []ec2types.LaunchTemplateVersion{v}}, nil
}

func t8Enrich(t *testing.T, short string, clients *awsclient.ServiceClients, rows []resource.Resource, cache resource.ResourceCache) awsclient.IssueEnricherResult {
	t.Helper()
	e, ok := awsclient.Wave2EnricherFor(short)
	if !ok || len(e.Signals) == 0 {
		t.Fatalf("no Wave 2 enricher registered for %s", short)
	}
	res, err := e.Run(context.Background(), clients, rows, cache, false, nil)
	if err != nil {
		t.Fatalf("%s Wave 2: %v", short, err)
	}
	return res
}

// t8Fold is the row as the list shows it: the fetcher's findings with the
// type's Wave 2 result folded on by the call the enrichment handler makes.
func t8Fold(t *testing.T, short string, rows []resource.Resource, res awsclient.IssueEnricherResult) map[string]resource.Resource {
	t.Helper()
	td := resource.FindResourceType(short)
	if td == nil {
		t.Fatalf("%s not registered", short)
	}
	out := make(map[string]resource.Resource, len(rows))
	for _, r := range rows {
		r.Fields = maps.Clone(r.Fields)
		maps.Copy(r.Fields, res.FieldUpdates[r.ID])
		runtime.ApplyWave2ToRow(&r, *td, res.Findings, res.AttentionDetails)
		out[r.ID] = r
	}
	return out
}

func t8Checker(t *testing.T, src, target string) resource.RelatedChecker {
	t.Helper()
	for _, def := range resource.GetRelated(src) {
		if def.TargetType == target {
			return def.Checker
		}
	}
	t.Fatalf("no %s→%s pivot registered", src, target)
	return nil
}

func t8Complete(rows []resource.Resource) resource.ResourceCacheEntry {
	return resource.ResourceCacheEntry{Resources: rows}
}

// t8SQSJudged is a cache in which "no dead-letter queue" can be decided: the
// queue list and every list that can name a queue as a dead-letter target
// (lambda, sns-sub, eb-rule) are complete, the latter three empty.
func t8SQSJudged(queues []resource.Resource) resource.ResourceCache {
	return resource.ResourceCache{
		"sqs":     t8Complete(queues),
		"lambda":  t8Complete(nil),
		"sns-sub": t8Complete(nil),
		"eb-rule": t8Complete(nil),
	}
}

const (
	t8DLMPolicy   = "policy-0a1b2c3d4e5f60801"
	t8BackingSnap = "snap-0a1b2c3d4e5f60801"
	t8LooseSnap   = "snap-0a1b2c3d4e5f60802"
	t8ImageID     = "ami-0a1b2c3d4e5f60801"
	t8LiveVolume  = "vol-0a1b2c3d4e5f60800"
)

// t8Snapshot is a completed snapshot of volumeID started age ago. A non-empty
// dlmPolicy gives it the tags Amazon Data Lifecycle Manager puts on every
// snapshot a lifecycle policy creates.
func t8Snapshot(id, volumeID string, age time.Duration, encrypted bool, description, dlmPolicy string) ec2types.Snapshot {
	s := ec2types.Snapshot{
		SnapshotId:  aws.String(id),
		VolumeId:    aws.String(volumeID),
		OwnerId:     aws.String("123456789012"),
		State:       ec2types.SnapshotStateCompleted,
		Progress:    aws.String("100%"),
		VolumeSize:  aws.Int32(8),
		Encrypted:   aws.Bool(encrypted),
		StartTime:   aws.Time(time.Now().Add(-age)),
		Description: aws.String(description),
		StorageTier: ec2types.StorageTierStandard,
	}
	if dlmPolicy != "" {
		s.Tags = []ec2types.Tag{
			{Key: aws.String("aws:dlm:lifecycle-policy-id"), Value: aws.String(dlmPolicy)},
			{Key: aws.String("aws:dlm:lifecycle-schedule-name"), Value: aws.String("Default Schedule")},
		}
	}
	return s
}

func t8DLMDescription() string {
	return "Created for policy: " + t8DLMPolicy + " schedule: Default Schedule"
}

func t8Image(id string, snapshotIDs ...string) ec2types.Image {
	img := ec2types.Image{
		ImageId:        aws.String(id),
		Name:           aws.String("acme-web-2025-10-01"),
		OwnerId:        aws.String("123456789012"),
		State:          ec2types.ImageStateAvailable,
		CreationDate:   aws.String("2025-10-01T03:00:00.000Z"),
		Architecture:   ec2types.ArchitectureValuesX8664,
		ImageType:      ec2types.ImageTypeValuesMachine,
		RootDeviceName: aws.String("/dev/xvda"),
		RootDeviceType: ec2types.DeviceTypeEbs,
	}
	for i, snap := range snapshotIDs {
		img.BlockDeviceMappings = append(img.BlockDeviceMappings, ec2types.BlockDeviceMapping{
			DeviceName: aws.String([]string{"/dev/xvda", "/dev/xvdb"}[i%2]),
			Ebs: &ec2types.EbsBlockDevice{
				SnapshotId:          aws.String(snap),
				VolumeSize:          aws.Int32(8),
				VolumeType:          ec2types.VolumeTypeGp3,
				DeleteOnTermination: aws.Bool(true),
				Encrypted:           aws.Bool(true),
			},
		})
	}
	return img
}

func t8SnapRows(t *testing.T, f *t8EC2) []resource.Resource {
	t.Helper()
	out, err := BindPage("ebs-snap")(awsclient.FetchEBSSnapshotsPage(context.Background(), f, ""))
	if err != nil {
		t.Fatalf("FetchEBSSnapshotsPage: %v", err)
	}
	return out.Resources
}

func t8AMIRows(t *testing.T, f *t8EC2) []resource.Resource {
	t.Helper()
	out, err := BindPage("ami")(awsclient.FetchAMIsPage(context.Background(), f, ""))
	if err != nil {
		t.Fatalf("FetchAMIsPage: %v", err)
	}
	return out.Resources
}

func t8RequireCodes(t *testing.T, r resource.Resource, want []domain.FindingCode, absent []domain.FindingCode) {
	t.Helper()
	for _, c := range want {
		if !hasCode(r.Findings, c) {
			t.Errorf("%s: no %s finding; findings %+v", r.ID, c, r.Findings)
		}
	}
	for _, c := range absent {
		if hasCode(r.Findings, c) {
			t.Errorf("%s: carries %s; findings %+v", r.ID, c, r.Findings)
		}
	}
}

// AWS refuses to delete a snapshot that backs a registered AMI ("You must
// first deregister the AMI before you can delete the snapshot"), and an AMI
// built from an instance keeps the ID of a build volume that is gone with the
// instance. Such a snapshot is neither an orphan nor an aged leftover; the
// related panel already lists the AMI that holds it.
func TestT8_SnapshotBackingARegisteredAMIIsNotToldToBeDeleted(t *testing.T) {
	backing := t8Snapshot(t8BackingSnap, "vol-0a1b2c3d4e5f60801", 400*24*time.Hour, true,
		"Created by CreateImage(i-0a1b2c3d4e5f60801) for "+t8ImageID, t8DLMPolicy)
	loose := t8Snapshot(t8LooseSnap, "vol-0a1b2c3d4e5f60802", 30*24*time.Hour, true, "acme nightly", "")
	f := newT8EC2(backing, loose)
	f.images = []ec2types.Image{t8Image(t8ImageID, t8BackingSnap)}

	snaps := t8SnapRows(t, f)
	cache := pw1EBSCache(t8LiveVolume)
	cache["ami"] = t8Complete(t8AMIRows(t, f))
	clients := &awsclient.ServiceClients{EC2: f}
	rows := t8Fold(t, "ebs-snap", snaps, t8Enrich(t, "ebs-snap", clients, snaps, cache))

	t8RequireCodes(t, rows[t8BackingSnap], nil, []domain.FindingCode{awsclient.CodeEBSSnapOrphan, awsclient.CodeEBSSnapAgedAutomated})
	t8RequireCodes(t, rows[t8LooseSnap], []domain.FindingCode{awsclient.CodeEBSSnapOrphan}, nil)

	pivot := t8Checker(t, "ebs-snap", "ami")
	for _, id := range []string{t8BackingSnap, t8LooseSnap} {
		got := pivot(context.Background(), clients, rows[id], cache)
		backsAnImage := got.State() == domain.RelatedResolved && got.Count() > 0
		flagged := hasCode(rows[id].Findings, awsclient.CodeEBSSnapOrphan) || hasCode(rows[id].Findings, awsclient.CodeEBSSnapAgedAutomated)
		if backsAnImage && flagged {
			t.Errorf("%s: the AMI pivot lists %v while the row tells the operator to delete it: %+v", id, got.ResourceIDs(), rows[id].Findings)
		}
		if id == t8BackingSnap && !slices.Equal(got.ResourceIDs(), []string{t8ImageID}) {
			t.Errorf("%s: AMI pivot = %v (state %v), want [%s]", id, got.ResourceIDs(), got.State(), t8ImageID)
		}
	}
}

// Whether a snapshot backs an AMI can only be told from the whole AMI list:
// one on a page nobody read, or a list never read, may hold it.
func TestT8_SnapshotJudgedOnlyAgainstACompleteAMIList(t *testing.T) {
	snap := t8Snapshot("snap-0a1b2c3d4e5f60821", "vol-0a1b2c3d4e5f60821", 400*24*time.Hour, true, t8DLMDescription(), t8DLMPolicy)
	f := newT8EC2(snap)
	f.images = []ec2types.Image{t8Image("ami-0a1b2c3d4e5f60821", "snap-0a1b2c3d4e5f60899")}
	snaps := t8SnapRows(t, f)
	clients := &awsclient.ServiceClients{EC2: f}

	partial := t8Complete(t8AMIRows(t, f))
	partial.IsTruncated = true
	for name, ami := range map[string]*resource.ResourceCacheEntry{"unread": nil, "partial": &partial} {
		t.Run(name, func(t *testing.T) {
			cache := pw1EBSCache(t8LiveVolume)
			delete(cache, "ami")
			if ami != nil {
				cache["ami"] = *ami
			}
			res := t8Enrich(t, "ebs-snap", clients, snaps, cache)
			row := t8Fold(t, "ebs-snap", snaps, res)["snap-0a1b2c3d4e5f60821"]
			t8RequireCodes(t, row, nil, []domain.FindingCode{awsclient.CodeEBSSnapOrphan, awsclient.CodeEBSSnapAgedAutomated})
			if got := res.TruncatedIDs["snap-0a1b2c3d4e5f60821"]; got != "ami list incomplete" {
				t.Errorf("TruncatedIDs = %q, want %q", got, "ami list incomplete")
			}
		})
	}
}

// Encryption and age are two facts about one snapshot: an unencrypted
// snapshot a lifecycle policy took over a year ago carries both findings.
func TestT8_UnencryptedAgedAutomatedSnapshotCarriesBothFindings(t *testing.T) {
	const (
		both     = "snap-0a1b2c3d4e5f60831"
		young    = "snap-0a1b2c3d4e5f60832"
		manual   = "snap-0a1b2c3d4e5f60833"
		agedOnly = "snap-0a1b2c3d4e5f60834"
	)
	f := newT8EC2(
		t8Snapshot(both, t8LiveVolume, 400*24*time.Hour, false, t8DLMDescription(), t8DLMPolicy),
		t8Snapshot(young, t8LiveVolume, 30*24*time.Hour, false, t8DLMDescription(), t8DLMPolicy),
		t8Snapshot(manual, t8LiveVolume, 400*24*time.Hour, true, "acme pre-migration copy", ""),
		t8Snapshot(agedOnly, t8LiveVolume, 400*24*time.Hour, true, t8DLMDescription(), t8DLMPolicy),
	)
	snaps := t8SnapRows(t, f)
	cache := pw1EBSCache(t8LiveVolume)
	cache["ami"] = t8Complete(nil)
	rows := t8Fold(t, "ebs-snap", snaps, t8Enrich(t, "ebs-snap", &awsclient.ServiceClients{EC2: f}, snaps, cache))

	t8RequireCodes(t, rows[both], []domain.FindingCode{awsclient.CodeEBSSnapUnencrypted, awsclient.CodeEBSSnapAgedAutomated}, nil)
	t8RequireCodes(t, rows[young], []domain.FindingCode{awsclient.CodeEBSSnapUnencrypted}, []domain.FindingCode{awsclient.CodeEBSSnapAgedAutomated})
	t8RequireCodes(t, rows[manual], nil, []domain.FindingCode{awsclient.CodeEBSSnapUnencrypted, awsclient.CodeEBSSnapAgedAutomated})
	t8RequireCodes(t, rows[agedOnly], []domain.FindingCode{awsclient.CodeEBSSnapAgedAutomated}, []domain.FindingCode{awsclient.CodeEBSSnapUnencrypted})
}
