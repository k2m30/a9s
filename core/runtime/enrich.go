// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package runtime — see orchestrator.go for the package overview.
//
// enrich.go owns the KindEnrichDetail task family. Dispatch is decided by
// Core.BeginDetailOperation (detail_op.go) — a resource type either has a
// registered detail enricher or it doesn't.
package runtime

import (
	"context"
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
	Marks map[string][]string
}

func (EnrichRowPayload) isTaskPayload() {}

// ProbeEnrichPayload is the TaskPayload of every TaskKindProbeEnrich. Rows
// are the IDs the sweep is handed, nil for every row the store holds.
type ProbeEnrichPayload struct {
	Rows []string
}

func (ProbeEnrichPayload) isTaskPayload() {}

// sweepTask is the one constructor of a Wave 2 sweep's task: rt's rows named
// in rows, every retained row when rows is nil.
func (c *Core) sweepTask(rt string, rows []string) TaskRequest {
	return TaskRequest{Key: TaskKey{Kind: TaskKindProbeEnrich, Scope: rt}, Payload: ProbeEnrichPayload{Rows: rows}}
}

// sweepWork is what a Wave 2 sweep asks AWS: one type's rows, as their
// fields read when the sweep starts, in one pair and enrichment epoch,
// handed as every retained row (whole) or a page's. Rows whose fields a
// later load changed are other work, since a judge reads them.
type sweepWork struct {
	sweepGens
	profile, region, shortName string
	whole                      bool
	rows                       string
}

// sweepGens is the enrichment epoch of a sweep: every type's, then its own.
type sweepGens struct{ gen, typeGen domain.Gen }

func newSweepWork(snap DispatchSnapshot, shortName string, whole bool, rows []resource.Resource) sweepWork {
	rows = slices.SortedFunc(slices.Values(rows), func(a, b resource.Resource) int { return strings.Compare(a.ID, b.ID) })
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(r.ID + judgedAs(r) + "\x00")
	}
	return sweepWork{
		profile: snap.Profile, region: snap.Region, shortName: shortName,
		sweepGens: sweepGens{gen: snap.EnrichmentGen, typeGen: snap.EnrichmentTypeGen[shortName]},
		whole:     whole, rows: b.String(),
	}
}

// judgedAs is r as a judge reads it, its fields; a row the store holds with
// other fields is not the row an answer judged as this one was judged.
func judgedAs(r resource.Resource) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(r.Fields)) {
		b.WriteString("\x01" + k + "\x02" + r.Fields[k])
	}
	return b.String()
}

// sweepAdmission is the one admission of Wave 2 sweeps for every host: a
// sweep whose work is already running is not started again, since its
// answer is the running one's, and a sweep of a whole type cancels the ones
// it supersedes, whose answers are discarded as stale: their calls would take
// its places in the request quota. So would those of an older sweep that comes
// after a newer one of its type, which newest holds, and it is not started.
type sweepAdmission struct {
	mu      sync.Mutex
	running map[sweepWork]context.CancelFunc
	newest  map[sweepWork]sweepGens // by ofType
}

// admit returns the context w runs under and what ends it, or false when w is
// not to run. The slot w was dispatched under is its type's
// (Session.EnrichSweepMembers), and the answer of the sweep that made w
// needless frees it.
func (a *sweepAdmission) admit(ctx context.Context, w sweepWork) (context.Context, func(), bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running[w] != nil || w.olderThan(a.newest[w.ofType()]) {
		return nil, nil, false
	}
	if a.newest == nil {
		a.newest = make(map[sweepWork]sweepGens)
	}
	a.newest[w.ofType()] = w.sweepGens
	for old, cancel := range a.running {
		if w.supersedes(old) {
			cancel()
		}
	}
	if a.running == nil {
		a.running = make(map[sweepWork]context.CancelFunc)
	}
	ctx, cancel := context.WithCancel(ctx)
	a.running[w] = cancel
	return ctx, func() {
		cancel()
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.running, w)
	}, true
}

// supersedes reports whether w is a newer enrichment of the type old is
// sweeping, in the same pair. A sweep of a page's rows is work beside the
// type's, never a newer version of it.
func (w sweepWork) supersedes(old sweepWork) bool {
	return w.whole && w.ofType() == old.ofType() && old.olderThan(w.sweepGens)
}

// ofType is what every sweep of w's type in w's pair has in common.
func (w sweepWork) ofType() sweepWork {
	return sweepWork{profile: w.profile, region: w.region, shortName: w.shortName}
}

func (g sweepGens) olderThan(h sweepGens) bool {
	return g.gen < h.gen || g.gen == h.gen && g.typeGen < h.typeGen
}
