// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package runtime — see orchestrator.go for the package overview.
//
// enrich.go owns the KindEnrichDetail task family. Dispatch is decided by
// Core.BeginDetailOperation (detail_op.go) — a resource type either has a
// registered detail enricher or it doesn't.
package runtime

import (
	"maps"
	"slices"
	"strings"
	"sync"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// KindEnrichDetail is the TaskKind the runtime emits to ask the adapter
// to run the on-demand detail enricher for a single resource. Adapters
// look up the enricher via resource.GetDetailEnricher and post the
// result back through the normal event channel.
const KindEnrichDetail TaskKind = "enrich-detail"

// EnrichDetailPayload is the typed TaskPayload variant for KindEnrichDetail.
// Op carries the resource type/resource/AWS clients/refresh flag every
// enrich dispatch needs (see DetailOperation's doc comment); DetailCtx is
// the DetailEnrichmentCtx Core.BeginDetailOperation built from op.Clients +
// session.PolicyDocCache + session.DetailDocCache, with SkipCache/OpID
// already stamped from op. The DetailCtx pointer is nil only when both
// op.Clients and the session's document caches are unset (test harnesses
// constructing a Core without a transport) — the adapter is responsible for
// tolerating that branch.
type EnrichDetailPayload struct {
	Op        DetailOperation
	DetailCtx *awsclient.DetailEnrichmentCtx
}

// isTaskPayload satisfies the TaskPayload marker interface.
func (EnrichDetailPayload) isTaskPayload() {}

// KindEnrichRow runs a resource type's Wave-2 issue enricher for ONE row: the
// row the sweep left "not inspected" at its own cap (awsclient.CheckCap) and
// the operator has now opened. The list cap is unchanged; the row the
// operator is looking at gets its answer.
const KindEnrichRow TaskKind = "enrich-row"

// EnrichRowPayload is the typed TaskPayload variant for KindEnrichRow.
type EnrichRowPayload struct {
	Op DetailOperation
	// Gen and TypeGen are the enrichment epoch the check was dispatched in
	// (Session.EnrichmentGen, EnrichmentTypeGen[type]); a refresh in the
	// meantime makes the answer stale.
	Gen     domain.Gen
	TypeGen domain.Gen
	// Marks is the row's per-signal marks at dispatch: the check runs the
	// signals among them that the cap stopped.
	Marks map[string]string
}

func (EnrichRowPayload) isTaskPayload() {}

// ProbeEnrichPayload is the TaskPayload of every TaskKindProbeEnrich. Rows
// are the IDs the sweep is handed, nil for every row the store holds.
// Dispatch numbers the dispatch (Core.sweepTask), so a host's dedup by task
// key never stands in for the executor's admission by work (sweepAdmission).
type ProbeEnrichPayload struct {
	Rows     []string
	Dispatch domain.Gen
}

func (ProbeEnrichPayload) isTaskPayload() {}

// sweepTask is the one constructor of a Wave 2 sweep's task: rt's rows named
// in rows, every retained row when rows is nil.
func (c *Core) sweepTask(rt string, rows []string) TaskRequest {
	c.session.EnrichSweepDispatch++
	return TaskRequest{
		Key:     TaskKey{Kind: TaskKindProbeEnrich, Scope: rt},
		Payload: ProbeEnrichPayload{Rows: rows, Dispatch: c.session.EnrichSweepDispatch},
	}
}

// sweepWork is what a Wave 2 sweep asks AWS: one type's rows, as their
// fields read when the sweep starts, in one pair and enrichment epoch,
// handed as every retained row (whole) or a page's. Rows whose fields a
// later load changed are other work, since a judge reads them.
type sweepWork struct {
	profile, region, shortName string
	gen, typeGen               domain.Gen
	whole                      bool
	rows                       string
}

func newSweepWork(snap DispatchSnapshot, shortName string, whole bool, rows []resource.Resource) sweepWork {
	rows = slices.SortedFunc(slices.Values(rows), func(a, b resource.Resource) int { return strings.Compare(a.ID, b.ID) })
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(r.ID)
		for _, k := range slices.Sorted(maps.Keys(r.Fields)) {
			b.WriteString("\x01" + k + "\x02" + r.Fields[k])
		}
		b.WriteString("\x00")
	}
	return sweepWork{
		profile: snap.Profile, region: snap.Region, shortName: shortName,
		gen: snap.EnrichmentGen, typeGen: snap.EnrichmentTypeGen[shortName],
		whole: whole, rows: b.String(),
	}
}

// sweepAdmission is the one admission of Wave 2 sweeps for every host: a
// sweep whose work is already running is not started again, since its
// answer is the running one's.
type sweepAdmission struct {
	mu      sync.Mutex
	running map[sweepWork]bool
}

func (a *sweepAdmission) admit(w sweepWork) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running[w] {
		return false
	}
	if a.running == nil {
		a.running = make(map[sweepWork]bool)
	}
	a.running[w] = true
	return true
}

func (a *sweepAdmission) done(w sweepWork) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.running, w)
}
