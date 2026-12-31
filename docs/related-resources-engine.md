# Related Resources — Engine Architecture

> How the detail-view RELATED panel counts related resources and decides what
> each row **shows** and **does on Enter**. Companion to
> [`related-resources.md`](related-resources.md) (the *Golden Contract*): which
> pivots each type has and why. This describes the actual committed engine.

---

## 1. The row states

Every row is exactly one of these. `(?)` is never shown.

| Row shows | Meaning | Enter |
|-----------|---------|-------|
| `Name (N)` | Found N (complete scan). | opens the N targets (N=1 → straight to its detail) |
| `Name (N+)` / `Name (0+)` | Found N so far, and a row of this relationship may be missing — the target list is **truncated**, or a target the source names could not be read. | opens the found targets / population; the list shows "m for more" |
| `Name (0)` dimmed | Complete search, found nothing — a proven zero. A target the source still names but AWS no longer has is not counted, so a source whose only target was deleted reads `(0)`. | — (dead end, cursor skips) |
| `Name` (no count) | Couldn't count (Unknown), nothing was searched (no discovery path, or nothing to search with), heuristic candidates, or navigates via a server-side filter (Deferred). | drills in |
| `Name —` dimmed | The check errored. | — (dead end); the error shows in the error window + `!` log, **Ctrl+R** retries |
| `Name` dimmed, no count | Still checking (transient). | — (resolves into one of the above) |

The **"+"** means "a row may be missing": the target list is truncated, so
after Enter there is *m for more*, or a named target could not be read. **`0+` and `10+` are the same case** (N found so far, list
truncated), not two — the number is how many were found, the `+` is the
truncation marker. There is no separate "zero" result and no "approximate": a
truncated scan sets `Truncated` for any N via one helper (`relatedResultTrunc`).

The most common Unknown is a source row restored from the on-disk type cache:
it carries Fields but no SDK struct, so a checker whose filter lives only in the
struct cannot count until enrichment refills the row. A checker whose filter
comes from the row's own ID or Fields answers the real count either way.

---

## 2. What a checker returns

A checker returns one value, `domain.RelatedCheckResult`
(`core/domain/contracts.go`). Its fields are unexported. A checker builds it
only through the constructors in `core/domain/related_result.go`
(`KnownRelated`, `ProvenZero`, `NoDiscoveryPath`, `HeuristicRelated`,
`UnknownRelated`, `ErrorRelated`, `DeferredRelated`), and every reader uses
the accessors:

```go
// core/domain/contracts.go — fields are unexported; read through accessors
type RelatedCheckResult struct {
    targetType  string            // TargetType()
    state       RelatedRowState   // State(): Resolved | Loading | Error | Unknown | Deferred
    count       int               // Count(): authoritative when Resolved (== len(resourceIDs))
    resourceIDs []string          // ResourceIDs(): the found targets — drives the drill-in
    err         error             // Err(): non-nil → the error row (via EffectiveState)
    fetchFilter map[string]string // FetchFilter(): server-side filter for a Deferred drill-in
    truncated   bool              // Truncated(): the target scan hit a truncated page → "(N+)"
    coverage    RelatedCoverage   // Coverage(): how far the lookup searched (see below)
    region      string            // Region(): the Region the answer was read in, when not the session's
    failure     error             // Failure(): a read that failed beside the answer; never decides the state
    rows        []Resource        // Rows(): the counted rows a by-ID read returned; the runtime adds them to the session
    unsettled   []string          // Unsettled(): named targets no page read so far shows; DrillIDs() is resourceIDs plus these
    scans       bool              // Scans(): found by scanning rows, so the checker matches each further page
}
```

Every result carries a coverage, read through `Coverage()`:

| Coverage | Meaning | Built by |
|----------|---------|----------|
| `CoverageComplete` | Every place the relation is recorded was read. | `ProvenZero(target, evidence)` — the only complete zero — or `KnownRelated(target, ids, false)` with ids |
| `CoveragePartial` | The search stopped short: a page walk hit its cap, a target list is truncated or holds a row the lookup could not read (no details, or another type), an intermediate list of a two-hop lookup was read in part, or one of several calls failed. | any constructor with `truncated` set |
| `CoverageNoPath` | Nothing was searched: AWS records no link the lookup can read, or it had nothing to search with. | `NoDiscoveryPath(target)`, `KnownRelated(target, nil, false)`, every non-Resolved state |
| `CoverageHeuristic` | The matches share a property with the source rather than a link AWS records. Candidates stay candidates however much of the list was read, so this outranks `CoveragePartial`. | `HeuristicRelated(target, ids)`, `PartialScan()` over it when the scan stopped short |

`relatedAnswer` answers a complete search that found nothing with
`ProvenZero`. `EffectiveState` folds a resolved `CoverageNoPath`
into `RelatedUnknown` and `CoverageHeuristic` into `RelatedDeferred` (blank,
navigating to the candidates), so the three deciders below keep taking
`(state, count, truncated)`. A paginated AWS read inside a checker goes
through `aws.PageAll`, which walks the pages up to `PerParentPageCap` and
reports whether the cap stopped it.

Two pure functions in
[`core/resource/related.go`](../core/resource/related.go) are the **only**
deciders of how a row looks — called by the TUI right column, the
controller/web `RelatedBlock`, and the cursor-skip alike, so the renderers can
never drift:

- `FormatRelatedCount(state, count, truncated)` → the badge: `(N)`, `(N+)`, or
  blank. Only a `Resolved` result gets a number; `Truncated` adds the `+`.
- `IsRelatedActionable(state, count, truncated)` → clickable or dead end:
  `Loading` and `Error` are not clickable; a `Resolved` `(0)` (count 0, **not**
  truncated) is not clickable; everything else — including any `(N+)`/`(0+)` and
  blank Unknown/Deferred rows — is.

Reverse-scan checkers set the truncation flag through
`relatedResultTrunc(target, ids, truncated)`, which carries it uniformly for any
count (so a truncated scan that found 10 shows `(10+)`, and one that found 0
shows `(0+)` — same path).

A checker that holds references to its targets hands them to `namedTargets`
(`core/aws/related_shared.go`), and there the count is the rows Enter opens. It
makes no difference where the references come from: the source's own
configuration (a task definition naming its log groups), an AWS answer (the
targets of a target group, the resources of a stack, an event source mapping) or
the rows of another list (the security groups of a mount target's interface).
`TestR261bGuard_NoRawIDIsCounted` follows every counted ID back to a row and
fails on one that did not come from a row or from `namedTargets`; its
`attestedIDs` lists the AWS answers that prove the row themselves, each with the
AWS sentence:

| A named target | Counted | Row |
|----------------|---------|-----|
| has a row in the list, or a by-ID read returned it | yes | — |
| has no row, and the read that would show it was whole | no | exact; `(0)` dimmed when none is left |
| has no row on a truncated list, and its type has no by-ID read | no | `+` |
| could not be read | no | `+` and the failure in the error log; the error row when nothing else was found |
| was read, and a call that lists no row failed beside it (`DescribeInstanceStatus`, `ListAliases`) | yes | exact, and the failure in the error log |
| has no row, and AWS answered with the other account that owns it (`VpcOwnerId`, `HostedZoneOwner.OwningAccount`) | no | `+` |
| belongs to an account the reference names and the session is not in, or cannot be read as a reference | no | `+` |

A reference without an account (a bucket name, the VPC of a hosted zone) reads
as this account's, so one that belongs to another account reads `(0)`. The
references are a closed set: once every one has a row the count is exact,
however far the target list was read. A named target that is on no page read so
far travels with the answer (`Unsettled()`), and the list Enter opens is scoped
to `DrillIDs()`, so the page that holds the target shows it. No reference is resolved again. Only for a relation found by scanning rows
(`Scans()`) does the checker match each further page, with a client set that
knows the session's account and Region and holds no service client
(`IdentityIn`), so no call is made. A scan whose match needs a call per row or a
list of another type finds nothing on a further page;
`trefScansWithMore` in `tests/unit/tref_probes_test.go` lists those pivots.

---

## 3. Navigation — one rule

Enter's action is decided ONLY by the row's state, via the single arbiter
`resource.RelatedEnter(state, count, truncated)`. Every Enter path (live TUI
`app_stack.go`, headless keyboard/mouse `actions_nav.go`) and the Tab
drillable-cursor predicate call it, so a row's behaviour can never diverge
between renderers — and, critically, **`(0+)` is byte-for-byte identical to
`(N+)`**: both are `RelatedResolved`+`Truncated`, so the count never routes the
decision.

1. **Navigate** — a `RelatedResolved` row (exact `(N)`, or a truncated
   `(N+)`/`(0+)`) or a `RelatedDeferred` row → open the SCOPED destination:
   a list filtered to the found IDs (`N == 1` → straight to the detail), a
   server-side `FetchFilter` fetch, or — for a truncated scan with none found
   yet — a **scoped list with zero rows** carrying the reapply-checker so `m`
   (more) keeps scanning the target population. Never the plain unfiltered
   "goes to all" list. `(0+)` opens the same scoped list as `(N+)`; only the
   number of rows differs.
2. **Resolve in place** — a blank `RelatedUnknown` row (no count, no IDs, no
   filter, NOT truncated) → re-dispatch the source's related checks so the row
   firms up on the detail. This is the ONLY re-dispatch case.
3. **Dead end** — a proven `(0)` (exact, not truncated), an error, or a
   still-checking row → not clickable; the cursor skips them.

---

## 4. The pipeline

On detail open, the panel behaves like Wave-2 issue enrichment:

```
open detail
  ├─ SEED     one dimmed, count-less row per registered def → panel is never empty
  ├─ CACHE?   RelatedCache hit (key "type:id") → replay instantly, done
  ├─ DISPATCH one check per def
  ├─ CHECK    each checker returns a RelatedCheckResult (Err → Error via EffectiveState)
  ├─ MERGE    update the matching row in place (by the def's display key)
  ├─ STORE    write results to the session cache for next time
  └─ RENDER   §2 — every seeded row now shows (N)/(N+)/(0)/blank/error
```

Two runners share the same checker contract, merge, and display. Both run the
checkers concurrently through `runtime.RunRelatedDef`, capped at
`MaxConcurrentProbes` (4), with a 10s timeout (`RelatedCheckerTimeout`) and
panic recovery per checker. The headless/web runner (`Core.runRelatedCheckers`)
writes each result by index, so the result order does not depend on which
checker finishes first. The TUI runner is in
`internal/tui/runtime_adapter_related.go`. The panel is never empty when a type
has pivots, and every seeded row always resolves.

---

## 5. Cache

Session-scoped LRU (`core/session/related_cache.go`, cap 500), keyed
`type:id`, holding the per-row results and replayed on re-entry so reopening a
detail is instant. Dropped on profile/region switch; no disk persistence.

---

## 6. Navigation reads one row — the controller's

Enter/click navigation resolves the focused row from **`DetailState.RelatedRows`**
(via `SelectedRelatedRow` / `focusedRelatedRow`), and that row carries the
`ResourceIDs`/`FetchFilter` the drill needs. The live detail render is
controller-sourced too (`RenderDetail(body)` renders `body.Related`), so what the badge shows
and what Enter navigates read the **same** row — they cannot disagree on whether
a row is navigable.

This was verified by instrumentation after a "renders `(N)` but Enter dead-ends"
report: the controller row already held the IDs. The dead-end was **not** a
store divergence — its two real causes were a checker emitting the wrong id
(an assumed-role *session* name instead of the role) and `NavigationKindDetail`
silently no-op'ing on a cache miss instead of falling back to a by-ID fetch.
Both are fixed (see §7); the ct-event role pivot drills into the role detail.

A third cause surfaced on the live ec2 detail (again via instrumentation): Tab
focus-entry landed on the first **actionable** row, which includes blank
count-less pivots (`RelatedUnknown`/`RelatedDeferred`, no IDs) whose Enter only
re-dispatches their own check in place — a silent no-op sitting before the
first resolved-with-IDs pivot. Focus-entry now lands on the first **drillable**
row (`detailSkipToDrillable`: a row Enter would navigate from, i.e. carrying
`ResourceIDs` or a `FetchFilter`), falling back to the first actionable row so
blank Unknown/Deferred rows stay reachable via Up/Down and the all-dimmed cursor-0
fallback is unchanged.

`RightColumnModel` remains as the related-panel **widget**, but its private
row store is gone entirely: the struct now holds only interaction state —
focus, cursor, scroll offset, and filter query
(`internal/tui/views/rightcolumn.go`; `newRightColumn` accepts defs/resource
args purely for call-site compatibility and discards them, "the widget itself
holds no row facts"). The render path consumes the controller's
`app.DetailBody.Related` verbatim (`RenderDetail(body)`) — which was
already the render truth above; the duplicate store that could have diverged
from it has been deleted. The folding cleanup this paragraph used to propose
is done: no widget-owned copy of row facts remains.

---

## 7. Notes

- **`(?)` and the `Count: -1` sentinel are retired.** Unknown/Deferred rows are
  blank (clickable), a proven zero is `(0)` (dimmed), an error is the dimmed `—`
  row. There is no `ApproximateZero` constructor.
- **IAM policy lazy-add** (drilling into an attached-policy pivot) resolves names
  via `ListPolicies(Scope=Local)` for customer-managed plus one `GetPolicy` per
  requested name for AWS-managed — never `ListPolicies(Scope=All)`, whose ~1000+
  catalog timed out even on empty accounts.
- **CloudTrail → IAM Role pivot** resolves the *target* role of an AssumeRole\*
  event from `requestParameters.roleArn`; `roleNameFromARN` extracts the role
  from an STS assumed-role ARN (`assumed-role/<role>/<session>` → `<role>`),
  never the trailing session name. `NavigationKindDetail` falls back to a by-ID
  fetch when the target isn't in the adapter cache (e.g. a lazily-added role),
  so the drill lands on the role detail instead of no-op'ing.
- **Golden Contract rule 7** points here for how a checker result renders.
