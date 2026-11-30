// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/transfer"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo/fakes"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// t11bCountingTransfer refuses DescribeProfile for the partner profile and
// counts every DescribeProfile, so a second run of the detail enrichment is
// visible as a second pair of profile reads.
type t11bCountingTransfer struct {
	awsclient.TransferAPI
	profileReads atomic.Int64
}

func (f *t11bCountingTransfer) DescribeProfile(ctx context.Context, in *transfer.DescribeProfileInput, opts ...func(*transfer.Options)) (*transfer.DescribeProfileOutput, error) {
	f.profileReads.Add(1)
	if aws.ToString(in.ProfileId) == fixtures.PartnerProfileID {
		return nil, t577Denied("Transfer", "DescribeProfile", "transfer:DescribeProfile")
	}
	return f.TransferAPI.DescribeProfile(ctx, in, opts...)
}

type t11bDetailBench struct {
	ctrl      *app.Controller
	core      *runtime.Core
	fake      *t11bCountingTransfer
	child     string
	agreement resource.Resource
}

func t11bOpenAgreement(t *testing.T) t11bDetailBench {
	t.Helper()
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	child := transferAgreementsChildShortName(t)
	agreement := mustFindTransferResource(t, fetchTransferAgreementsForServer(t, fixtures.ProdAS2GatewayID), fixtures.AgreementProdPartnerID)
	fake := &t11bCountingTransfer{TransferAPI: fakes.NewTransfer()}
	s := session.New()
	s.Profile = "example-readonly"
	s.Region = "us-east-1"
	s.Clients = &awsclient.ServiceClients{Transfer: fake}
	core := runtime.New(s, nil)
	ctrl := newBlessedController(t, core)
	ctrl.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{
		ID:      runtime.ScreenDetail,
		Context: runtime.ScreenContext{ResourceType: child, ResourceID: agreement.ID},
	}})
	ctrl.EnsureDetailState(agreement, child)
	b := t11bDetailBench{ctrl: ctrl, core: core, fake: fake, child: child, agreement: agreement}
	_, tasks := ctrl.BeginDetailWorkload(child, agreement, false, false)
	if n := b.runEnrich(t, tasks); n != 1 {
		t.Fatalf("precondition: opening the detail dispatched %d detail enrichments, want 1", n)
	}
	if got := b.enrichLines(); len(got) != 1 {
		t.Fatalf("precondition: the refused profile read logged %d enrich lines, want 1: %q", len(got), got)
	}
	return b
}

func (b t11bDetailBench) runEnrich(t *testing.T, tasks []runtime.TaskRequest) int {
	t.Helper()
	n := 0
	for _, task := range tasks {
		if task.Key.Kind != runtime.KindEnrichDetail {
			continue
		}
		n++
		ev, err := b.core.ExecuteTask(context.Background(), task)
		if err != nil {
			t.Fatalf("ExecuteTask(%s): %v", task.Key.Kind, err)
		}
		b.ctrl.Handle(ev)
	}
	return n
}

func (b t11bDetailBench) enrichLines() []string {
	var out []string
	for _, line := range b.ctrl.ErrorHistoryLines() {
		if strings.Contains(line, "background check of "+b.child) {
			out = append(out, line)
		}
	}
	return out
}

// A screen opened above a detail and closed again returns to the detail the
// operator was reading: its enrichment already ran and already reported, so
// coming back re-checks the related panel and reads nothing else again. One
// refused read is one entry in the error log.
func TestT11b_ReturningToADetailDoesNotRerunItsEnrichment(t *testing.T) {
	b := t11bOpenAgreement(t)
	reads := b.fake.profileReads.Load()

	b.ctrl.Apply(app.Action{Kind: app.ActionOpenErrorLog})
	_, tasks := b.ctrl.Apply(app.Action{Kind: app.ActionBack})
	if top := b.ctrl.Snapshot().Body.Detail; top == nil {
		t.Fatal("Esc from the error log did not return to the agreement detail")
	}
	if n := b.runEnrich(t, tasks); n != 0 {
		t.Errorf("Esc back to the detail dispatched %d detail enrichments, want 0", n)
	}
	if got := b.fake.profileReads.Load(); got != reads {
		t.Errorf("DescribeProfile ran %d times after the open, %d after Esc, want no new read", reads, got)
	}
	if got := b.enrichLines(); len(got) != 1 {
		t.Errorf("error log holds %d enrich entries after Esc, want the one from the open: %q", len(got), got)
	}
}

// Toggling the related panel and resolving a blank related row in place, by
// key or by click, exist for the related panel: they re-dispatch the related
// checks and leave the detail's enrichment as it is.
func TestT11b_RelatedPanelPathsDoNotRerunTheDetailEnrichment(t *testing.T) {
	child := transferAgreementsChildShortName(t)
	resource.SetRelatedForTest(child, []resource.RelatedDef{{TargetType: "sg", DisplayName: "Security Groups", Checker: noopChecker}})
	t.Cleanup(func() { resource.CleanupRelatedForTest(child) })
	b := t11bOpenAgreement(t)

	blank := func() {
		b.ctrl.Handle(messages.RelatedCheckResult{
			ResourceType:     b.child,
			SourceResourceID: b.agreement.ID,
			DefDisplayName:   "Security Groups",
			Result:           resource.UnknownRelated("sg"),
			OperationID:      b.core.ActiveDetailOp(),
		})
	}
	steps := []struct {
		name   string
		action app.Action
	}{
		{"related click resolves in place", app.Action{Kind: app.ActionRelatedSelect, Arg: "0"}},
		{"related Enter resolves in place", app.Action{Kind: app.ActionSelect}},
		{"related panel toggled", app.Action{Kind: app.ActionToggleRelated}},
		{"related panel toggled back", app.Action{Kind: app.ActionToggleRelated}},
	}
	for _, step := range steps {
		blank()
		_, tasks := b.ctrl.Apply(step.action)
		if n := b.runEnrich(t, tasks); n != 0 {
			t.Errorf("%s: dispatched %d detail enrichments, want 0", step.name, n)
		}
	}
	if got := b.enrichLines(); len(got) != 1 {
		t.Errorf("error log holds %d enrich entries, want the one from the open: %q", len(got), got)
	}
}

// Ctrl+R is the retry: it runs the detail enrichment again, and its failure
// is a new entry.
func TestT11b_RefreshStillRerunsTheDetailEnrichment(t *testing.T) {
	b := t11bOpenAgreement(t)
	_, tasks := b.ctrl.Apply(app.Action{Kind: app.ActionRefresh})
	if n := b.runEnrich(t, tasks); n != 1 {
		t.Errorf("Ctrl+R dispatched %d detail enrichments, want 1", n)
	}
	if got := b.enrichLines(); len(got) != 2 {
		t.Errorf("error log holds %d enrich entries after Ctrl+R, want 2: %q", len(got), got)
	}
}

// A related-panel action taken while a Ctrl+R is still reading does not
// discard the refresh: the refresh's enrichment still lands on the detail and
// its failure is still reported.
func TestT11b_RelatedPanelActionDuringRefreshKeepsTheRefreshResult(t *testing.T) {
	b := t11bOpenAgreement(t)
	_, refresh := b.ctrl.Apply(app.Action{Kind: app.ActionRefresh})
	b.ctrl.Apply(app.Action{Kind: app.ActionToggleRelated})
	b.ctrl.Apply(app.Action{Kind: app.ActionToggleRelated})
	if n := b.runEnrich(t, refresh); n != 1 {
		t.Fatalf("Ctrl+R dispatched %d detail enrichments, want 1", n)
	}
	if got := b.enrichLines(); len(got) != 2 {
		t.Errorf("error log holds %d enrich entries, want the open's and the refresh's: %q", len(got), got)
	}
}

// The failure line of a detail enrichment names the resource the detail
// shows: the operator may have opened several of the type, and the type alone
// does not say which one failed. A line from a refused sub-read also names the
// sub-item, as a list failure line does.
func TestT11b_DetailEnrichFailureLineNamesTheResource(t *testing.T) {
	b := t11bOpenAgreement(t)
	line := b.enrichLines()[0]
	if !strings.Contains(line, fixtures.AgreementProdPartnerID) {
		t.Errorf("enrich failure line %q does not name the agreement %s", line, fixtures.AgreementProdPartnerID)
	}
	if !strings.Contains(line, "(e.g. "+fixtures.PartnerProfileID+")") {
		t.Errorf("enrich failure line %q does not name the profile whose read was refused (%s)", line, fixtures.PartnerProfileID)
	}
}

// Any detail enrichment's failure line names the resource, whatever error the
// enricher returned: a raw SDK error carries no id of the row it was about.
func TestT11b_EveryDetailEnrichFailureLineNamesAnID(t *testing.T) {
	const id = "i-0acme1234567890ab"
	ctrl := newTestController(t)
	res := resource.Resource{ID: id, Name: "acme-web-1", Type: "ec2", Fields: map[string]string{"instance_id": id, "name": "acme-web-1"}}
	ctrl.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{
		ID:      runtime.ScreenDetail,
		Context: runtime.ScreenContext{ResourceType: "ec2", ResourceID: id},
	}})
	ctrl.EnsureDetailState(res, "ec2")
	ctrl.Handle(messages.EnrichDetailResult{
		ResourceType: "ec2",
		ResourceID:   id,
		EnrichedRes:  res,
		Err:          errors.New("operation error EC2: DescribeInstanceAttribute, api error UnauthorizedOperation: You are not authorized to perform this operation."),
	})
	lines := ctrl.ErrorHistoryLines()
	if len(lines) == 0 {
		t.Fatal("the enrich failure left no error log entry")
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, id) {
		t.Errorf("enrich failure line %q names no id; want %s", last, id)
	}
}
