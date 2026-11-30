// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"context"
	"slices"
	"sync"
	"testing"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// t12StateJudge raises one finding per row naming the state the row held
// when it was judged; a sweep handed a row in state "old" waits on hold.
type t12StateJudge struct {
	hold    chan struct{}
	holding chan struct{}
	once    sync.Once
}

func (j *t12StateJudge) enrich(_ context.Context, _ *awsclient.ServiceClients, rows []resource.Resource, _ resource.ResourceCache) (awsclient.IssueEnricherResult, error) {
	res := awsclient.IssueEnricherResult{
		Findings:         map[string][]domain.Finding{},
		AttentionDetails: map[string]map[domain.FindingCode]domain.AttentionDetail{},
		TruncatedIDs:     map[string]string{},
		FieldUpdates:     map[string]map[string]string{},
	}
	for _, r := range rows {
		res.Findings[r.ID] = []domain.Finding{{Code: awsclient.CodeLambdaNoDLQ, Phrase: "judged " + r.Fields["state"], Severity: domain.SevWarn, Source: "wave2"}}
		if r.Fields["state"] == "old" {
			j.once.Do(func() { close(j.holding) })
			<-j.hold
		}
	}
	return res, nil
}

// An answer judged on rows a later load replaced does not land on the rows
// the store holds now, whichever sweep finishes last.
func TestT12Backlog_AnswerJudgedOnReplacedRowsDoesNotLand(t *testing.T) {
	judge := &t12StateJudge{hold: make(chan struct{}), holding: make(chan struct{})}
	awsclient.SetWave2EnricherForTest(t, "lambda", awsclient.IssueEnricher{Signals: awsclient.CannedSignalsForTest(judge.enrich, awsclient.CodeLambdaNoDLQ)})
	s := session.New()
	s.Profile, s.Region = "example-readonly", "us-east-1"
	s.Clients = &awsclient.ServiceClients{}
	core := runtime.New(s, nil)
	rows := func(state string) []resource.Resource {
		return []resource.Resource{{ID: "acme-worker-01", Name: "acme-worker-01", Type: "lambda", Fields: map[string]string{"function_name": "acme-worker-01", "state": state}}}
	}
	sweep := runtime.TaskRequest{Key: runtime.TaskKey{Kind: runtime.TaskKindProbeEnrich, Scope: "lambda"}, Payload: runtime.ProbeEnrichPayload{}}

	core.ObserveRows("lambda", rows("old"), &resource.PaginationMeta{}, session.OriginFetch, false)
	older := make(chan messages.Event, 1)
	go func() {
		ev, _ := core.ExecuteTask(context.Background(), sweep) //nolint:errcheck // asserted through the fold
		older <- ev
	}()
	<-judge.holding
	core.ObserveRows("lambda", rows("new"), &resource.PaginationMeta{}, session.OriginFetch, false)
	newer, _ := core.ExecuteTask(context.Background(), sweep) //nolint:errcheck // asserted through the fold
	core.HandleEvent(newer)
	close(judge.hold)
	core.HandleEvent(<-older)

	held, _ := core.ProbeResources("lambda")
	if len(held) != 1 {
		t.Fatalf("store holds %d rows, want 1", len(held))
	}
	var phrases []string
	for _, f := range held[0].Findings {
		phrases = append(phrases, f.Phrase)
	}
	if len(phrases) != 1 || phrases[0] != "judged new" {
		t.Errorf("the row holds %v, want only the answer judged on the row the store holds now", phrases)
	}
}

// t12FoldCore is a core holding rows in state "old" and an older sweep of
// them that holds until released; replace swaps in the rows the load gives.
func t12FoldCore(t *testing.T, ids ...string) (core *runtime.Core, finish func() []runtime.TaskRequest, replace func(newIDs ...string)) {
	t.Helper()
	judge := &t12StateJudge{hold: make(chan struct{}), holding: make(chan struct{})}
	awsclient.SetWave2EnricherForTest(t, "lambda", awsclient.IssueEnricher{Signals: awsclient.CannedSignalsForTest(judge.enrich, awsclient.CodeLambdaNoDLQ)})
	s := session.New()
	s.Profile, s.Region = "example-readonly", "us-east-1"
	s.Clients = &awsclient.ServiceClients{}
	core = runtime.New(s, nil)
	rows := func(state string, ids []string, newIDs []string) []resource.Resource {
		var out []resource.Resource
		for _, id := range ids {
			st := state
			if !slices.Contains(newIDs, id) {
				st = "old"
			}
			out = append(out, resource.Resource{ID: id, Name: id, Type: "lambda", Fields: map[string]string{"function_name": id, "state": st}})
		}
		return out
	}
	core.ObserveRows("lambda", rows("old", ids, nil), &resource.PaginationMeta{}, session.OriginFetch, false)
	older := make(chan messages.Event, 1)
	go func() {
		ev, _ := core.ExecuteTask(context.Background(), runtime.TaskRequest{Key: runtime.TaskKey{Kind: runtime.TaskKindProbeEnrich, Scope: "lambda"}, Payload: runtime.ProbeEnrichPayload{}}) //nolint:errcheck // asserted through the fold
		older <- ev
	}()
	<-judge.holding
	replace = func(newIDs ...string) {
		core.ObserveRows("lambda", rows("new", ids, newIDs), &resource.PaginationMeta{}, session.OriginFetch, false)
	}
	finish = func() []runtime.TaskRequest {
		close(judge.hold)
		_, tasks := core.HandleEvent(<-older)
		return tasks
	}
	return core, finish, replace
}

// A sweep every handed row of which a later load replaced answers nothing:
// the type is not answered by it, so it stays out of the authoritative save.
func TestT12Backlog_AnswerWhoseRowsWereAllReplacedAnswersNothing(t *testing.T) {
	core, finish, replace := t12FoldCore(t, "acme-worker-01", "acme-worker-02")
	replace("acme-worker-01", "acme-worker-02")
	finish()
	if core.Session().EnrichmentRanGet("lambda") {
		t.Error("a result whose rows were all replaced marked lambda answered")
	}
	held, _ := core.ProbeResources("lambda")
	for _, r := range held {
		if len(r.Findings) != 0 {
			t.Errorf("%s holds %v from a result judged on the row it replaced", r.ID, r.Findings)
		}
	}
}

// A sweep only some of whose rows were replaced still answers the rows it
// kept.
func TestT12Backlog_AnswerKeepsTheRowsNotReplaced(t *testing.T) {
	core, finish, replace := t12FoldCore(t, "acme-worker-01", "acme-worker-02")
	replace("acme-worker-02")
	finish()
	if !core.Session().EnrichmentRanGet("lambda") {
		t.Error("a result that kept a row did not mark lambda answered")
	}
	held, _ := core.ProbeResources("lambda")
	for _, r := range held {
		got := len(r.Findings)
		if want := map[string]int{"acme-worker-01": 1, "acme-worker-02": 0}[r.ID]; got != want {
			t.Errorf("%s holds %d findings, want %d", r.ID, got, want)
		}
	}
}
