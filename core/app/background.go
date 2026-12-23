// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package app

import "github.com/k2m30/a9s/v3/core/runtime"

// IsBackgroundTaskKind classifies a runtime.TaskKind as "background" (its
// result feeds core/session state that a later render consumes, rather
// than being the screen content itself) versus "blocking" (its result IS the
// screen content, or it is a renderer-only adapter task that must complete
// before the screen is usable).
//
// The background kinds:
//
//	runtime.KindRelatedCheck    — related-panel fan-out; result feeds RelatedCache/RelatedRows async.
//	runtime.KindEnrichDetail    — Wave-2 detail enrichment; result patches DetailState async.
//	runtime.KindEnrichRow       — one capped row's Wave-2 checks; result patches the row async.
//	runtime.TaskKindLoadAvailCache, runtime.TaskKindProbeAvailability,
//	runtime.TaskKindDemoPrefetchCounts — the availability sweep: one read per
//	                              resource type; the menu fills in as they answer.
//	runtime.TaskKindProbeEnrich — Wave-2 menu enrichment probe; result patches menu badges async.
//	runtime.TaskKindSaveCache   — disk cache persistence; no screen content at all.
//
// Every other kind, including unrecognised/empty kinds, is blocking: an
// unknown kind must not silently be deferred and dropped from a sync render.
func IsBackgroundTaskKind(kind runtime.TaskKind) bool {
	switch kind {
	case runtime.KindRelatedCheck, runtime.KindEnrichDetail, runtime.KindEnrichRow,
		runtime.TaskKindLoadAvailCache, runtime.TaskKindProbeAvailability, runtime.TaskKindDemoPrefetchCounts,
		runtime.TaskKindProbeEnrich, runtime.TaskKindSaveCache:
		return true
	default:
		return false
	}
}

// IsBackgroundFetchTask is a context-aware sibling of IsBackgroundTaskKind for
// classifying a single TaskRequest, adding one additional case on top of the
// existing table: a runtime.KindFetchResources or runtime.KindFetchCosts task
// is background exactly when screenAlreadyRenderable is true (the target
// screen already has cached rows seeded, or a Loading shell is already on
// screen) — the transport must never block the response on a fetch whose
// result the response doesn't need to already show SOMETHING. A genuinely
// cold fetch (nothing renderable yet, screenAlreadyRenderable=false) stays
// blocking, since the synchronous half of the partition is what produces the
// `Loading…` shell in the same response.
//
// Every other TaskKind's classification is delegated unchanged to
// IsBackgroundTaskKind — this function only changes behavior for
// KindFetchResources/KindFetchCosts; it never diverges from the existing
// table for any other kind, regardless of screenAlreadyRenderable.
func IsBackgroundFetchTask(req runtime.TaskRequest, screenAlreadyRenderable bool) bool {
	switch req.Key.Kind {
	case runtime.KindFetchResources, runtime.KindFetchCosts:
		return screenAlreadyRenderable
	default:
		return IsBackgroundTaskKind(req.Key.Kind)
	}
}
