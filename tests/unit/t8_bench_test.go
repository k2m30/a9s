package unit_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

func t8DemoType(t *testing.T, short string) ([]resource.Resource, resource.ResourceCache, *awsclient.ServiceClients) {
	t.Helper()
	byType, cache := buildVisibilityTypeCache(t)
	clients := demo.NewServiceClients()
	td := resource.FindResourceType(short)
	if td == nil {
		t.Fatalf("%s not registered", short)
	}
	return mergeWave2Findings(t, *td, byType[short], cache, clients), cache, clients
}

func t8Resolved(r resource.RelatedCheckResult) int {
	if r.State() != domain.RelatedResolved {
		return 0
	}
	return r.Count()
}

// Every demo snapshot the AMI pivot shows as backing an image carries neither
// the orphan nor the aged-automated finding, and the demo holds one whose
// source volume is gone, so the screen shows the case the rule is about.
func TestT8_DemoSnapshotsBackingAnAMIAreNotFlagged(t *testing.T) {
	rows, cache, clients := t8DemoType(t, "ebs-snap")
	pivot := checkerByTarget(t, "ebs-snap", "ami")
	volumes := cache["ebs"].Resources
	witnesses := 0
	for _, r := range rows {
		if t8Resolved(pivot(context.Background(), clients, r, cache)) == 0 {
			continue
		}
		if spHas(r.Findings, "ebs-snap.orphan") || spHas(r.Findings, "ebs-snap.aged-automated") {
			t.Errorf("%s backs an AMI the pivot lists, yet the row tells the operator to delete it: %+v", r.ID, r.Findings)
		}
		if !slices.ContainsFunc(volumes, func(v resource.Resource) bool { return v.ID == r.Fields["volume_id"] }) {
			witnesses++
		}
	}
	if witnesses == 0 {
		t.Error("no demo snapshot backs an AMI while its source volume is gone; the demo cannot show the rule")
	}
}

// The witness of two independent snapshot predicates carries both findings,
// and the list shows the worse one in the row's colour.
func TestT8_DemoUnencryptedAgedAutomatedSnapshotShowsItsTopFinding(t *testing.T) {
	rows, _, _ := t8DemoType(t, "ebs-snap")
	td := resource.FindResourceType("ebs-snap")
	i := slices.IndexFunc(rows, func(r resource.Resource) bool {
		return spHas(r.Findings, "ebs-snap.encryption.disabled") && spHas(r.Findings, "ebs-snap.aged-automated")
	})
	if i < 0 {
		t.Fatal("no demo snapshot is both unencrypted and an aged automated snapshot")
	}
	r := rows[i]
	top, ok := domain.TopFinding(r.Findings)
	if !ok {
		t.Fatalf("%s carries no findings", r.ID)
	}
	cell, ok := listStatusCellFor(t, *td, rows, r.ID)
	if !ok {
		t.Fatalf("%s: no Status cell in the rendered list", r.ID)
	}
	if phrase, _, _ := strings.Cut(cell, " (+"); phrase != top.Phrase {
		t.Errorf("%s Status cell = %q; want the top finding's phrase %q", r.ID, cell, top.Phrase)
	}
	if got, want := td.ResolveColor(r), w5ColorOfSeverity(top.Severity); got != want {
		t.Errorf("%s colour %v; top finding %s wants %v", r.ID, got, top.Code, want)
	}
}

// A demo queue the sqs pivot shows as another queue's dead-letter target is
// not told it lacks a dead-letter queue.
func TestT8_DemoDeadLetterQueuesAreNotToldTheyLackOne(t *testing.T) {
	rows, cache, clients := t8DemoType(t, "sqs")
	pivot := checkerByTarget(t, "sqs", "sqs")
	witnesses := 0
	for _, r := range rows {
		raw, ok := r.RawStruct.(awsclient.SQSQueueAttributesRow)
		if !ok || raw.Attributes["RedrivePolicy"] != "" {
			continue
		}
		if t8Resolved(pivot(context.Background(), clients, r, cache)) == 0 {
			continue
		}
		witnesses++
		if spHas(r.Findings, "sqs.missing-dlq") {
			t.Errorf("%s is a dead-letter target the sqs pivot lists, yet the row says it has no dead-letter queue", r.ID)
		}
	}
	if witnesses == 0 {
		t.Error("no demo queue is another queue's dead-letter target")
	}
}

// The demo holds both sides of the unused-group rule: a group only a launch
// template names, which is not unused, and a group nothing names, which is.
func TestT8_DemoSecurityGroupsShowBothSidesOfUnused(t *testing.T) {
	rows, cache, _ := t8DemoType(t, "sg")
	named := map[string]bool{}
	for _, lt := range cache["lt"].Resources {
		raw, ok := lt.RawStruct.(*awsclient.LTRaw)
		if !ok || raw.DefaultVersion.LaunchTemplateData == nil {
			continue
		}
		data := raw.DefaultVersion.LaunchTemplateData
		for _, id := range data.SecurityGroupIds {
			named[id] = true
		}
		for _, ni := range data.NetworkInterfaces {
			for _, id := range ni.Groups {
				named[id] = true
			}
		}
	}
	attached := map[string]bool{}
	for _, eni := range cache["eni"].Resources {
		for id := range strings.SplitSeq(eni.Fields["security_groups"], ",") {
			attached[strings.TrimSpace(id)] = true
		}
	}
	templateOnly, unused := 0, 0
	for _, r := range rows {
		if spHas(r.Findings, "sg.unused") {
			unused++
		}
		if named[r.ID] && !attached[r.ID] {
			templateOnly++
			if spHas(r.Findings, "sg.unused") {
				t.Errorf("%s is named by a launch template, yet the row says it is not attached to anything", r.ID)
			}
		}
	}
	if templateOnly == 0 {
		t.Error("no demo group is named only by a launch template")
	}
	if unused == 0 {
		t.Error("no demo group carries sg.unused")
	}
}

func TestT8_DemoValkeyGroupIsInTheRedisList(t *testing.T) {
	rows, _, _ := t8DemoType(t, "redis")
	if !slices.ContainsFunc(rows, func(r resource.Resource) bool { return r.ID == fixtures.ValkeyEngineID }) {
		t.Errorf("redis list lacks the Valkey replication group %s", fixtures.ValkeyEngineID)
	}
}

// ── a policy that names another account's role ────────────────────────────

type t8SNSAttrs struct {
	awsclient.SNSAPI
	policy string
}

func (f *t8SNSAttrs) GetTopicAttributes(_ context.Context, in *sns.GetTopicAttributesInput, _ ...func(*sns.Options)) (*sns.GetTopicAttributesOutput, error) {
	return &sns.GetTopicAttributesOutput{Attributes: map[string]string{
		"TopicArn": aws.ToString(in.TopicArn),
		"Owner":    "123456789012",
		"Policy":   f.policy,
	}}, nil
}

func t8TwoAccountPolicy(resourceARN string, actions ...string) string {
	return `{"Version":"2012-10-17","Statement":[{"Sid":"AcmeAccess","Effect":"Allow","Principal":{"AWS":[` +
		`"arn:aws:iam::123456789012:role/acme-ci-push","arn:aws:iam::210987654321:role/acme-partner-pull"]},` +
		`"Action":["` + strings.Join(actions, `","`) + `"],"Resource":"` + resourceARN + `"}]}`
}

// A role of another account is a principal the local role list never holds,
// so a policy naming one has one more role than the pivot can list: the count
// is a lower bound, and the pivot's declaration says it can be one.
func TestT8_PolicyNamingAnotherAccountsRoleIsALowerBound(t *testing.T) {
	const (
		repoARN  = "arn:aws:ecr:us-east-1:123456789012:repository/acme-api"
		topicARN = "arn:aws:sns:us-east-1:123456789012:acme-alerts"
	)
	roles := resource.ResourceCache{"role": {Resources: []resource.Resource{{
		ID: "acme-ci-push", Name: "acme-ci-push",
		Fields: map[string]string{"role_name": "acme-ci-push", "arn": "arn:aws:iam::123456789012:role/acme-ci-push"},
	}}}}
	cases := []struct {
		src     string
		row     resource.Resource
		clients *awsclient.ServiceClients
	}{
		{"ecr", resource.Resource{
			ID: "acme-api", Name: "acme-api", Fields: map[string]string{"repository_name": "acme-api", "arn": repoARN},
			RawStruct: ecrtypes.Repository{RepositoryName: aws.String("acme-api"), RepositoryArn: aws.String(repoARN), RegistryId: aws.String("123456789012")},
		}, &awsclient.ServiceClients{Region: "us-east-1", ECR: newFakeECRWithRepositoryPolicy(t8TwoAccountPolicy(repoARN, "ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer"))}},
		{"sns", resource.Resource{
			ID: topicARN, Name: "acme-alerts", Fields: map[string]string{"topic_arn": topicARN},
		}, &awsclient.ServiceClients{Region: "us-east-1", SNS: &t8SNSAttrs{policy: t8TwoAccountPolicy(topicARN, "SNS:Publish")}}},
	}
	for _, tc := range cases {
		t.Run(tc.src, func(t *testing.T) {
			res := checkerByTarget(t, tc.src, "role")(context.Background(), tc.clients, tc.row, roles)
			assertSameIDs(t, tc.src+"→role", res.ResourceIDs(), []string{"acme-ci-push"})
			if cell := claimCell(res); cell != "(1+)" {
				t.Errorf("%s→role renders %q, want %q", tc.src, cell, "(1+)")
			}
			for _, def := range resource.GetRelated(tc.src) {
				if def.TargetType == "role" && !def.Truncated {
					t.Errorf("%s→role is declared Truncated=false; its count can be a lower bound", tc.src)
				}
			}
		})
	}
}
