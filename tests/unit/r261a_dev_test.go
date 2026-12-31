package unit_test

// Edges of r261a the acceptance tests leave open.

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	secretstypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// A detail read's additions sit on the row as it is now: they stand when the
// row under them changes, and the next read's take their place.
func TestR261aDev_WithDetailOwnsOnlyWhatTheReadAdded(t *testing.T) {
	old := domain.Finding{Code: "x.listed", Phrase: "listed"}
	added := domain.Finding{Code: "x.added", Phrase: "added"}
	row := resource.Resource{ID: "a", Fields: map[string]string{"k": "listed", "check": "?"}, Findings: []domain.Finding{old}}
	read := row
	read.Listed = &row
	read.Fields = map[string]string{"k": "resolved", "check": "?"}
	read.Findings = []domain.Finding{old, added}
	read.RawStruct = "read"

	now := row
	now.Fields = map[string]string{"k": "listed", "check": "open"}
	now.Findings = nil
	got := now.WithDetail(read)
	if got.Fields["k"] != "resolved" || got.Fields["check"] != "open" {
		t.Errorf("fields = %v, want the read's k and the row's own check", got.Fields)
	}
	if !slices.Equal(got.Findings, []domain.Finding{added}) {
		t.Errorf("findings = %v, want the added one alone: the row no longer has the listed one", got.Findings)
	}
	if again := got.AsListed().WithDetail(resource.Resource{RawStruct: "second", Listed: &now, Fields: now.Fields}); len(again.Findings) != 0 || again.Fields["k"] != "listed" || again.RawStruct != "second" {
		t.Errorf("after a second read that added nothing: %+v", again)
	}
	// Two findings may share a code; the facts under it stay while one is left.
	twin := old
	twin.Phrase = "listed twice"
	both := row
	both.Findings = []domain.Finding{old, twin}
	both.AttentionDetails = map[domain.FindingCode]domain.AttentionDetail{old.Code: {}}
	fewer := both
	fewer.Findings, fewer.Listed = []domain.Finding{twin}, &both
	if got := both.WithDetail(fewer); len(got.Findings) != 1 || len(got.AttentionDetails) != 1 {
		t.Errorf("one of two findings of a code taken off: %d finding(s), %d fact(s), want 1 and 1", len(got.Findings), len(got.AttentionDetails))
	}
	if now.Fields["k"] != "listed" || row.Fields["check"] != "?" {
		t.Error("WithDetail wrote into the rows it was given")
	}
}

func TestR261aDev_Beanstalk_NoDeployedSetSaysWhy(t *testing.T) {
	const reason = "no deployed configuration"
	got := r261aAsk(t, r261aDraft(ebtypes.ConfigurationDeploymentStatusPending, "false"))
	if got.detail != "not read: "+reason {
		t.Errorf("OptionSettings = %q, want %q", got.detail, "not read: "+reason)
	}
	if got.reads.uncheck != reason {
		t.Errorf("posture mark = %q, want %q", got.reads.uncheck, reason)
	}
	if s := awsclient.NotInspectedSentence(reason); !strings.Contains(s, "being applied") {
		t.Errorf("the mark's sentence = %q", s)
	}
	for _, pivot := range []string{"sg", "role", "secret"} {
		r := got.pivots[pivot]
		if r.State() != domain.RelatedUnknown || r.Failure() == nil || !strings.Contains(r.Failure().Error(), reason) {
			t.Errorf("%s pivot = %s, failure %v; want an unknown that says %q", pivot, r.State(), r.Failure(), reason)
		}
	}
}

// Beanstalk names the resource of an ordinary option too; only a scheduled
// action's name tells options apart.
func TestR261aDev_Beanstalk_ResourceNameShowsWhereItTellsOptionsApart(t *testing.T) {
	set := r261aRunning("true")
	set.OptionSettings[0].ResourceName = aws.String("AWSEBAutoScalingLaunchConfiguration")
	one := r261aOption("aws:autoscaling:scheduledaction", "MinSize", "11")
	one.ResourceName = aws.String("acme-morning")
	set.OptionSettings = append(set.OptionSettings, one)
	got := r261aAsk(t, set).detail
	if strings.Contains(got, "AWSEB") || !strings.Contains(got, "acme-morning/MinSize") {
		t.Errorf("OptionSettings = %q", got)
	}
}

type r261aRotation struct {
	awsclient.LambdaAPI
	out *lambda.GetFunctionOutput
	err error
}

func (f r261aRotation) GetFunction(context.Context, *lambda.GetFunctionInput, ...func(*lambda.Options)) (*lambda.GetFunctionOutput, error) {
	return f.out, f.err
}

// The default log group of the rotation function counts when it exists, and a
// refused GetFunction is reported beside it.
func TestR261aDev_SecretsLogs(t *testing.T) {
	const group = "/aws/lambda/acme-rotate"
	secret := resource.Resource{ID: "acme/orders", Type: "secrets", RawStruct: secretstypes.SecretListEntry{
		Name: aws.String("acme/orders"), RotationLambdaARN: aws.String("arn:aws:lambda:us-east-1:123456789012:function:acme-rotate"),
	}}
	logs := func(names ...string) resource.ResourceCache {
		e := resource.ResourceCacheEntry{Resources: []resource.Resource{}}
		for _, n := range names {
			e.Resources = append(e.Resources, resource.Resource{ID: n, Name: n, Type: "logs"})
		}
		return resource.ResourceCache{"logs": e}
	}
	denied := t576Denied("lambda", "GetFunction")
	for _, tc := range []struct {
		name  string
		fn    r261aRotation
		cache resource.ResourceCache
		ids   []string
		told  bool
	}{
		{"refused, the group exists", r261aRotation{err: denied}, logs(group), []string{group}, true},
		{"refused, no such group", r261aRotation{err: denied}, logs("/aws/lambda/acme-other"), nil, true},
		{"answered", r261aRotation{out: &lambda.GetFunctionOutput{Configuration: &lambdatypes.FunctionConfiguration{}}}, logs(group), []string{group}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clients := demo.NewServiceClients()
			tc.fn.LambdaAPI = clients.Lambda
			clients.Lambda = tc.fn
			r := r261aPivot(t, clients, "secrets", "logs", secret, tc.cache)
			if !slices.Equal(r.ResourceIDs(), tc.ids) || (r.Failure() != nil || r.Err() != nil) != tc.told {
				t.Errorf("logs = %v %s, failure %v %v", r.ResourceIDs(), r.State(), r.Failure(), r.Err())
			}
			if tc.told && r.State() == domain.RelatedResolved && !r.Truncated() {
				t.Errorf("an unread function gives an exact count of %d", r.Count())
			}
		})
	}
}

// The profile that did not resolve keeps its ID on its row, and Attention
// names the call and the cause.
func TestR261aDev_Transfer_AttentionNamesWhatWasNotRead(t *testing.T) {
	const typ = "transfer_agreements"
	rows := r261aRows(t)[typ]
	row := rows[slices.IndexFunc(rows, func(r resource.Resource) bool { return r.ID == fixtures.AgreementProdPartnerID })]
	for _, op := range []string{"DescribeProfile", "DescribeCertificate"} {
		clients, inj := demo.NewServiceClients(), &t576Injector{fail: t576DenyOp(op)}
		t576WrapClients(clients, inj)
		d := r261aPage(t, typ, row, clients)
		if n := r261aCount(d.attention(), "Not inspected: "+op); n != 1 {
			t.Errorf("%s refused: Attention = %q, want one entry that names it", op, d.attention())
		}
		if op == "DescribeProfile" {
			d.wantShown(t, "local_profile", row.Fields["local_profile"])
		}
		inj.fail = nil
		d.answer(t, d.refresh())
		if n := r261aCount(d.attention(), "not inspected"); n != 0 {
			t.Errorf("%s answered on Ctrl+R: Attention = %q", op, d.attention())
		}

	}
}
