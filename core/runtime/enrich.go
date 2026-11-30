// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package runtime — see orchestrator.go for the package overview.
//
// enrich.go owns the KindEnrichDetail task family. Dispatch is decided by
// Core.BeginDetailOperation (detail_op.go) — a resource type either has a
// registered detail enricher or it doesn't.
package runtime

import (
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/session"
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

// ProbeEnrichPayload is the TaskPayload of a list load's TaskKindProbeEnrich.
// Rows are the IDs the sweep is handed, nil for every row the store holds.
// Seq is the sweep's identity (Core.sweepSeq): equal for two whole-type
// sweeps of a type, so a host's same-key dedup keeps one running, and new
// for each page's sweep, which is a different unit of work.
type ProbeEnrichPayload struct {
	Rows []string
	Seq  domain.Gen
}

func (ProbeEnrichPayload) isTaskPayload() {}

// sweepSeq is the op ID of a list load's sweep of rt (TaskOpID). A page's
// sweep takes the next sequence. A whole-type sweep repeats the last one's
// sequence while that was a whole-type sweep too, so a list reopened while
// its sweep runs does not sweep the same rows twice; after a page's sweep it
// takes the next one, so the page's running sweep does not absorb it.
func (c *Core) sweepSeq(rt string, whole bool) domain.Gen {
	if c.session.EnrichSweepSeq == nil {
		c.session.EnrichSweepSeq = make(map[string]session.SweepSeq)
	}
	last := c.session.EnrichSweepSeq[rt]
	if whole && last.Whole {
		return last.Seq
	}
	next := session.SweepSeq{Seq: last.Seq + 1, Whole: whole}
	c.session.EnrichSweepSeq[rt] = next
	return next.Seq
}
