package unit_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

const (
	t7aDevUserData = "DescribeInstanceAttribute(userData)"
	t7aDevStatus   = "DescribeInstanceStatus"
)

func t7aDevFinding(code domain.FindingCode) domain.Finding {
	return domain.Finding{Code: code, Phrase: catalog.Phrase(code), Detail: catalog.Detail(code), Severity: catalog.Severity(code), Source: "wave2"}
}

// ec2's codes that the status and exposure signals own.
var t7aDevSweepAnswered = []domain.FindingCode{
	"ec2.instance-status-impaired", "ec2.instance-status.initializing", "ec2.instance-status.insufficient-data",
	"ec2.scheduled-event", "ec2.internet-exposed", "ec2.internet-exposed-all",
}

func t7aDevStored(t *testing.T, core *runtime.Core, id string) resource.Resource {
	t.Helper()
	rows, _ := core.ProbeResources("ec2")
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("%s not in the row store", id)
	return resource.Resource{}
}

func t7aDevCodes(fs []domain.Finding) []domain.FindingCode {
	var out []domain.FindingCode
	for _, f := range fs {
		out = append(out, f.Code)
	}
	return out
}

// A sweep in flight when a row check answered the user-data signal reports
// that signal at its cap again: the row keeps the check's user-data answer,
// and takes the sweep's fresh status answer.
func TestT7aDev_SweepKeepsTheSignalARowCheckAnswered(t *testing.T) {
	for _, tc := range []struct {
		name      string
		otherMark map[string][]string
	}{
		{"row check answered every mark", nil},
		{"row check left a refused status read", map[string][]string{t7aDevStatus: {t7aDevStatus}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, core := newTestControllerAndCore(t)
			rows := uninspectedEC2Rows()
			id := rows[0].ID
			core.ObserveRows("ec2", rows, nil, session.OriginFetch, false)
			sweepMarks := map[string][]string{t7aDevUserData: {awsclient.CheckCap}}
			for k, v := range tc.otherMark {
				sweepMarks[k] = v
			}
			answered, projection := t7aDevSweepAnswered, awsclient.CheckCap
			if tc.otherMark != nil {
				answered = []domain.FindingCode{"ec2.internet-exposed", "ec2.internet-exposed-all"}
				projection = t7aDevStatus + ", " + awsclient.CheckCap
			}
			sweep := func(findings []domain.Finding) {
				core.HandleEvent(messages.EnrichmentChecked{
					ResourceType: "ec2",
					Findings:     map[string][]domain.Finding{id: findings},
					TruncatedIDs: map[string]string{id: projection},
					Marks:        map[string]map[string][]string{id: sweepMarks},
					Answered:     map[string][]domain.FindingCode{id: answered},
				})
			}
			sweep(nil)

			var left map[string][]string
			if tc.otherMark != nil {
				left = tc.otherMark
			}
			core.HandleEvent(messages.RowEnriched{
				ResourceType: "ec2", ResourceID: id,
				Findings:    map[string][]domain.Finding{id: {t7aDevFinding("ec2.user-data-secret")}},
				Marks:       left,
				Answered:    []domain.FindingCode{"ec2.user-data-secret"},
				Uninspected: left != nil, Check: t7aDevStatus,
				Gen: core.Session().EnrichmentGen, TypeGen: core.EnrichmentTypeGen("ec2"),
			})

			var fresh []domain.Finding
			if tc.otherMark == nil {
				fresh = []domain.Finding{t7aDevFinding("ec2.instance-status-impaired")}
			}
			sweep(fresh)

			got := t7aDevCodes(t7aDevStored(t, core, id).Findings)
			if !slices.Contains(got, "ec2.user-data-secret") {
				t.Errorf("%s carries %v after the sweep, want the row check's user-data answer kept", id, got)
			}
			if tc.otherMark == nil && !slices.Contains(got, "ec2.instance-status-impaired") {
				t.Errorf("%s carries %v, want the sweep's status answer", id, got)
			}
			mark, marked := core.EnrichmentTruncatedIDs("ec2")[id]
			switch {
			case tc.otherMark == nil && marked:
				t.Errorf("%s still marked %q", id, mark)
			case tc.otherMark != nil && mark != t7aDevStatus:
				t.Errorf("%s mark = %q (marked %t), want %q", id, mark, marked, t7aDevStatus)
			}
		})
	}
}

// An open detail of a row the sweep answered in part keeps the codes the
// fold kept on the row.
func TestT7aDev_OpenDetailKeepsTheFoldedRow(t *testing.T) {
	_, core := newTestControllerAndCore(t)
	rows := uninspectedEC2Rows()
	id := rows[0].ID
	rows[0].Findings = []domain.Finding{func() domain.Finding {
		f := t7aDevFinding("ec2.user-data-secret")
		f.Source = "wave2:ec2"
		return f
	}()}
	core.ObserveRows("ec2", rows, nil, session.OriginFetch, false)
	intents, _ := core.HandleEvent(messages.EnrichmentChecked{
		ResourceType: "ec2",
		Findings:     map[string][]domain.Finding{},
		TruncatedIDs: map[string]string{id: awsclient.CheckCap},
		Marks:        map[string]map[string][]string{id: {t7aDevUserData: {awsclient.CheckCap}}},
		Answered:     map[string][]domain.FindingCode{id: t7aDevSweepAnswered},
	})
	for _, in := range intents {
		if d, ok := in.(runtime.PatchDetail); ok && d.ResourceID == "" {
			if got := t7aDevCodes(d.EnrichmentFindings[id]); !slices.Contains(got, "ec2.user-data-secret") {
				t.Errorf("PatchDetail carries %v for %s, want the kept user-data finding", got, id)
			}
			return
		}
	}
	t.Fatal("the sweep emitted no type-wide PatchDetail")
}

type t7aDevStateRefused struct{ awsclient.LambdaAPI }

func (t7aDevStateRefused) GetFunction(context.Context, *lambda.GetFunctionInput, ...func(*lambda.Options)) (*lambda.GetFunctionOutput, error) {
	return nil, t576APIError("Lambda", "GetFunction", "AccessDeniedException", "User: arn:aws:sts::123456789012:assumed-role/example-readonly/a9s is not authorized to perform: lambda:GetFunction on resource: arn:aws:lambda:us-east-1:123456789012:function:acme-orders-handler")
}

func (t7aDevStateRefused) ListFunctionEventInvokeConfigs(context.Context, *lambda.ListFunctionEventInvokeConfigsInput, ...func(*lambda.Options)) (*lambda.ListFunctionEventInvokeConfigsOutput, error) {
	return &lambda.ListFunctionEventInvokeConfigsOutput{FunctionEventInvokeConfigs: []lambdatypes.FunctionEventInvokeConfig{}}, nil
}

// The dead-letter verdict holds only in some lifecycle states. With the
// GetFunction read refused the row's earlier state is not the function's
// state now, so the verdict is not given: it is not inspected for the cause
// GetFunction left, the refused call, which is the operator's next step.
func TestT7aDev_DeadLetterVerdictNeedsThisPassState(t *testing.T) {
	const id = "acme-orders-handler"
	rows := []resource.Resource{{ID: id, Name: id, Type: "lambda", Fields: map[string]string{"function_name": id, "state": "Active"}}}
	res, _ := awsclient.EnrichLambdaPosture(context.Background(), &awsclient.ServiceClients{Lambda: t7aDevStateRefused{}}, rows, nil)
	if slices.Contains(t7aDevCodes(res.Findings[id]), awsclient.CodeLambdaNoDLQ) {
		t.Errorf("%s carries %v, judged on a state this pass did not read", id, res.Findings[id])
	}
	if got := res.Marks[id]["ListFunctionEventInvokeConfigs"]; !slices.Equal(got, []string{"lambda:GetFunction denied"}) {
		t.Errorf("%s dead-letter verdict marked %q, want GetFunction's cause %q", id, got, "GetFunction")
	}
	if mark := res.TruncatedIDs[id]; !strings.Contains(mark, "GetFunction") || strings.Contains(mark, "function state unknown") {
		t.Errorf("%s mark = %q, want the refused GetFunction and no cause of the verdict's own", id, mark)
	}
}

// A walk that stopped at the page limit for one resource is not the row cap:
// opening the row's detail runs no check, since it would walk the same pages.
func TestT7aDev_PageLimitIsNotTheRowCap(t *testing.T) {
	if awsclient.CheckPageCap == awsclient.CheckCap {
		t.Fatal("the page limit and the row cap read the same")
	}
	c, core := newTestControllerAndCore(t)
	rows := uninspectedEC2Rows()
	core.ObserveRows("ec2", rows, nil, session.OriginFetch, false)
	core.HandleEvent(messages.EnrichmentChecked{
		ResourceType: "ec2",
		Findings:     map[string][]domain.Finding{},
		TruncatedIDs: map[string]string{rows[0].ID: awsclient.CheckPageCap},
		Marks:        map[string]map[string][]string{rows[0].ID: {t7aDevUserData: {awsclient.CheckPageCap}}},
		Answered:     map[string][]domain.FindingCode{rows[0].ID: t7aDevSweepAnswered},
	})
	if ran := openDetailWithWorkload(t, c, core, t7aDevStored(t, core, rows[0].ID)); ran != 0 {
		t.Errorf("opening the detail ran %d on-demand checks, want none", ran)
	}
}
