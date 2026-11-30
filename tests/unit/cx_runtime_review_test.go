package unit_test

import (
	"context"
	"slices"
	"testing"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// A row the last sweep could not inspect and that is gone from AWS since is
// a row of nobody's list: the next sweep forgets its mark, so the badge is
// exact and the scan is not partial.
func TestCxr_GoneRowLosesItsMarkAtTheNextSweep(t *testing.T) {
	_, core := newTestControllerAndCore(t)
	rows := rvRows("lambda", "acme-ingest", "acme-gone")
	core.ObserveRows("lambda", rows, &resource.PaginationMeta{}, session.OriginFetch, false)
	gen, typeGen := core.Session().EnrichmentGen, core.EnrichmentTypeGen("lambda")
	core.HandleEvent(messages.EnrichmentChecked{
		ResourceType: "lambda",
		TruncatedIDs: map[string]string{"acme-gone": "GetFunctionConfiguration"},
		Handed:       []string{"acme-ingest", "acme-gone"},
		Gen:          gen, TypeGen: typeGen,
	})
	if _, marked := core.EnrichmentTruncatedIDs("lambda")["acme-gone"]; !marked {
		t.Fatal("precondition: the first sweep left no mark on acme-gone")
	}

	core.ObserveRows("lambda", rows[:1], &resource.PaginationMeta{}, session.OriginFetch, false)
	intents, _ := core.HandleEvent(messages.EnrichmentChecked{
		ResourceType: "lambda",
		Handed:       []string{"acme-ingest"},
		Gen:          gen, TypeGen: typeGen,
	})

	if set := core.EnrichmentTruncatedIDs("lambda"); len(set) != 0 {
		t.Errorf("the session still marks %v after a sweep of the rows the type now has", set)
	}
	for _, in := range intents {
		if pm, ok := in.(runtime.PatchMenu); ok && pm.Truncated {
			t.Errorf("menu badge = %+v, want an exact count", pm)
		}
	}
	if st, _ := core.Session().GetProbeStatus("lambda"); runtime.ProbeOutcome(st.Outcome) == runtime.ProbePartial {
		t.Errorf("scan status %q is partial with no row left unread", st.Outcome)
	}
}

// Load-more of page two hands the enricher page two's rows: page one was
// handed to the sweep its own load dispatched.
func TestCxr_AppendedPageSweepIsHandedThatPageOnly(t *testing.T) {
	core, _ := cxrDemoCore(t, nil)
	pageOne := cxrBenchRow(t, "s3", fixtures.HealthyBucketName)
	pageTwo := cxrBenchRow(t, "s3", fixtures.S3BucketPublic)
	core.ObserveRows("s3", []resource.Resource{pageOne}, &resource.PaginationMeta{IsTruncated: true, NextToken: "page-2"}, session.OriginFetch, false)
	core.ObserveRows("s3", []resource.Resource{pageTwo}, &resource.PaginationMeta{}, session.OriginFetch, true)
	_, tasks := core.HandleEvent(messages.ResourcesLoaded{
		ResourceType: "s3",
		Resources:    []resource.Resource{pageTwo},
		Pagination:   &resource.PaginationMeta{},
		Append:       true,
		Provenance:   messages.FetchProvenanceCanonicalList,
	})
	ran := false
	for _, task := range tasks {
		if task.Key.Kind != runtime.TaskKindProbeEnrich {
			continue
		}
		ev, err := core.ExecuteTask(context.Background(), task)
		if err != nil {
			t.Fatalf("sweep: %v", err)
		}
		got, ok := ev.(messages.EnrichmentChecked)
		if !ok {
			t.Fatalf("sweep returned %T", ev)
		}
		ran = true
		if !slices.Equal(got.Handed, []string{pageTwo.ID}) {
			t.Errorf("the load-more sweep was handed %v, want page two's [%s]", got.Handed, pageTwo.ID)
		}
	}
	if !ran {
		t.Fatal("the append dispatched no sweep")
	}
}

// The web host runs one task per key and admits a second one under the same
// key only when its op ID is newer than the running one's
// (core/web/server.go drainBackgroundTasks). A list reopened while its sweep
// runs asks for the same rows again and is absorbed; a load-more page's
// sweep, and a reopen after it, are work of their own and run.
func TestCxr_SweepIdentitySaysWhatItSweeps(t *testing.T) {
	for _, tc := range []struct {
		name  string
		loads []bool
		runs  bool
	}{
		{"reopen while the list's sweep runs", []bool{false, false}, false},
		{"load-more while the list's sweep runs", []bool{false, true}, true},
		{"a second load-more while the first page's sweep runs", []bool{false, true, true}, true},
		{"reopen while a page's sweep runs", []bool{false, true, false}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			core, _ := cxrDemoCore(t, nil)
			var running domain.Gen
			var last runtime.TaskRequest
			for n, appendPage := range tc.loads {
				_, tasks := core.HandleEvent(messages.ResourcesLoaded{
					ResourceType: "s3",
					Resources:    rvRows("s3", "acme-logs"),
					Pagination:   &resource.PaginationMeta{},
					Append:       appendPage,
					Provenance:   messages.FetchProvenanceCanonicalList,
				})
				i := slices.IndexFunc(tasks, func(r runtime.TaskRequest) bool { return r.Key.Kind == runtime.TaskKindProbeEnrich })
				if i < 0 {
					t.Fatalf("load %d (append=%v) dispatched no sweep", n, appendPage)
				}
				if n < len(tc.loads)-1 {
					running = max(running, runtime.TaskOpID(tasks[i].Payload))
				}
				last = tasks[i]
			}
			if got := runtime.TaskOpID(last.Payload) > running; got != tc.runs {
				t.Errorf("the last sweep (op %d, running %d) is admitted: %v, want %v", runtime.TaskOpID(last.Payload), running, got, tc.runs)
			}
		})
	}
}

// A list read in another Region takes nothing from the session Region's
// rows, the first page it receives included: the type cache holds the
// session Region's rows only.
func TestCxr_RemoteListCarriesNoSessionFinding(t *testing.T) {
	ctrl, core := newTestControllerAndCore(t)
	def, _ := rvBrokenWave2(t, "lambda")
	local := rvRows("lambda", "process")
	runtime.ApplyWave2ToRow(&local[0], *resource.FindResourceType("lambda"), map[string][]domain.Finding{"process": {rvFinding(def)}}, nil)
	core.ObserveRows("lambda", local, &resource.PaginationMeta{}, session.OriginFetch, false)

	ctrl.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{
		ID:      runtime.ScreenChildList,
		Context: runtime.ScreenContext{ResourceType: "lambda", Region: "us-west-2"},
	}})
	ctrl.EnsureListState()
	ctrl.ApplyResourcesLoaded("lambda", rvRows("lambda", "process"), nil, false)

	body := ctrl.Snapshot().Body.List
	if body == nil || body.StatusCol < 0 {
		t.Fatal("no list body with a Status column")
	}
	for _, r := range body.Rows {
		if r.ResourceID == "process" && r.Cells[body.StatusCol] == def.Phrase {
			t.Errorf("the us-west-2 row shows the session Region's %q", def.Phrase)
		}
	}
}

// A row check that answers the signal the cap stopped leaves the row marked
// only for a refused read that owns a warning: the badge is exact, the same
// answer the sweep gives a row marked only for that read.
func TestCxr_RowCheckWarnOnlyFollowsTheRowsMarks(t *testing.T) {
	const id, capped, refused = "acme-process", "GetPolicy and ListFunctionUrlConfigs", "ListFunctionEventInvokeConfigs"
	cappedCodes := []domain.FindingCode{"lambda.public-policy", "lambda.cross-account-policy", "lambda.function-url-public"}
	var otherCodes []domain.FindingCode
	for _, f := range resource.FindResourceType("lambda").Findings {
		if f.Source == "wave2" && f.Code != awsclient.CodeLambdaNoDLQ && !slices.Contains(cappedCodes, f.Code) {
			otherCodes = append(otherCodes, f.Code)
		}
	}
	_, core := newTestControllerAndCore(t)
	core.ObserveRows("lambda", rvRows("lambda", id), &resource.PaginationMeta{}, session.OriginFetch, false)
	gen, typeGen := core.Session().EnrichmentGen, core.EnrichmentTypeGen("lambda")
	core.HandleEvent(messages.EnrichmentChecked{
		ResourceType: "lambda",
		TruncatedIDs: map[string]string{id: refused},
		Marks:        map[string]map[string]string{id: {capped: awsclient.CheckCap, refused: refused}},
		Answered:     map[string][]domain.FindingCode{id: otherCodes},
		Handed:       []string{id},
		Gen:          gen, TypeGen: typeGen,
	})

	intents, _ := core.HandleEvent(messages.RowEnriched{
		ResourceType: "lambda", ResourceID: id,
		Uninspected: true, Check: refused,
		Marks:    map[string]string{refused: refused},
		Answered: cappedCodes,
		Gen:      gen, TypeGen: typeGen,
	})
	for _, in := range intents {
		if pm, ok := in.(runtime.PatchMenu); ok && pm.Truncated {
			t.Errorf("menu badge = %+v; the row is marked only for %s, which owns a warning", pm, refused)
		}
	}
}
