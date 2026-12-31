# a9s Architecture Guide

> **CURRENT-STATE ARCHITECTURE.** This document describes how `main` is
> built today. It is normative for code that still lives in the current
> architecture, but it is not the target-state design document for the
> refactor program under `docs/historical/refactor/`.

This document is the first thing you should read when joining the project. It explains the runtime architecture that exists on `main` today, the constraints that current code must still honor, and the major implementation seams that the refactor plan is intentionally replacing.

For the target "no legacy / no lazy compromise" architecture and the migration plan, read:

- [`docs/historical/refactor/00-overview.md`](historical/refactor/00-overview.md) — program-level goals and invariants
- [`docs/historical/refactor/03-finding-model.md`](historical/refactor/03-finding-model.md), [`docs/historical/refactor/04-catalog.md`](historical/refactor/04-catalog.md), [`docs/historical/refactor/05-boundary.md`](historical/refactor/05-boundary.md) — active phase specs
- [`docs/historical/refactor/landed/`](historical/refactor/landed/) — archived per-PR specs for Phase 01 / 02 / 05a (preserved verbatim as landed)

Latest target-architecture additions in the refactor docs:

- cross-cutting capabilities (logs, investigation, cost, future actions) stay separate from the resource catalog
- shared query-contract types live in `core/domain`
- shared selector/matcher logic lives in `core/semantics/selector`
- runtime owns screen descriptors and background-task contracts
- new capabilities must be test-bounded, not validated by unbounded full-account crawls

## High School Student Version

If you want the simplest possible mental model, think about a9s like this:

- AWS has many "things" such as EC2 instances, S3 buckets, and RDS databases. In a9s, each one shown on screen is a `Resource`.
- A `ResourceTypeDef` is the recipe for one kind of thing: how to fetch it, which columns to show, how detail view works, and what other resources it can jump to.
- The app has one big state object, the Bubble Tea `Model`. It remembers the current screen, the current AWS profile/region, cached data, and what background work is running.
- A `View` is just a screen.
- A `Msg` is a note that says "something happened."
- A `Cmd` is background work. It talks to AWS and later sends a `Msg` back.
- A `Fetcher` loads the first version of the data.
- An `Enricher` does slower extra checks after the fast first load.
- A related checker answers "what else is connected to this thing?"

The app loop is:

1. User presses a key.
2. The active view emits a message.
3. The root model decides what to do.
4. If AWS work is needed, it runs in a background command.
5. The result comes back as another message.
6. The screen redraws.

Important interaction rules:

- Views do not call AWS directly.
- `Update()` must not block; AWS/network work goes in `tea.Cmd`.
- Old async results are dropped if the user refreshed or switched profile/region.
- Cache lifetime follows the session; switching account or region must rotate session state.
- On `main` today, behavior is driven by the declarative catalog (`core/catalog` + `core/aws/catalog_*.go`), not by `init()`/`Register*` wiring. `runtime.Core` owns the active session (`session.Session`) and the app-core dispatch; the Phase-05 extraction has **landed**. The renderer-agnostic boundary holds: all of `core/` compiles with zero Bubble Tea / Lipgloss / `internal/` dependencies, gated by `make verify-renderer-free` (a transitive `go list -deps ./core/...` check, part of `make ready-to-push`). Theme YAML is validated in the TUI adapter and handed to the runtime as a domain-safe `ParseErr`.
- The target patterns are in place: an explicit catalog, shared selectors (`core/semantics/selector`), the canonical `Finding` model, and runtime-owned screen/task contracts. Of the cross-cutting capability modules, **cost is implemented**: the Cost Explorer lives as a pure domain state machine (`core/costs` for records/store/grid/windows, `core/costs/screen` for fetch planning, drill transitions, and the computed view) consumed by a thin `core/app` adapter — typed outcomes, fetch results that carry their own authority, and one computed view shared by cursor movement, rendering, and Enter. Its invariants are enforced by a delivery-matrix table test (`tests/unit/costs_delivery_matrix_test.go`), a TUI/web lane-parity harness (`tests/unit/costs_lane_parity_test.go`), and two AST discipline gates. Logs and CloudTrail scan have no declarative capability contract yet; that is a follow-on workstream.

## What is a9s?

a9s is a read-only terminal UI for AWS. Think k9s for Kubernetes, but for AWS services. It uses [Bubble Tea v2](https://github.com/charmbracelet/bubbletea) (the Elm Architecture for Go) and renders with [Lipgloss v2](https://github.com/charmbracelet/lipgloss).

**Read-only by design** — a9s never makes write calls to AWS. Every AWS API call is a List, Describe, or Get operation.

---

## Architectural Direction

The codebase has a clean separation of concerns. The 020-architecture-refactor has landed: a declarative catalog, the canonical `Finding` model, a renderer-agnostic `runtime.Core`, and session-owned state. This section documents the boundaries that exist on `main` so contributors can reason about the implementation and avoid accidental cross-layer coupling.

### Current Layer Boundaries On `main`

- **`cmd/a9s`** — bootstrap only: parse flags, validate startup inputs, load config/theme, wire clients and options, start Bubble Tea.
- **`internal/tui`** — UI shell and adapter: view stack, global key handling, message routing, sizing, and transient UI state. Holds a `*runtime.Core` and reaches session-scoped state through typed `m.core.*` accessors. As the renderer adapter it legitimately imports `core/session` and `core/aws` (to supply clients and translate runtime `TaskRequest`s into `tea.Cmd`s); the shared core never imports back into `internal/tui`.
- **`core/runtime`** — platform-agnostic app core: `runtime.Core` owns the active `*session.Session` and the catalog snapshot, dispatches inbound `messages.Event`s to handlers, and returns `UIIntent` / `TaskRequest` lists for adapters to apply. It compiles with zero Bubble Tea / Lipgloss dependencies (gated by `make verify-renderer-free`, a transitive `go list -deps` check). Interactive fetch lanes are deadline-bounded: every Core fetch (`FetchResources`, load-more, filtered, child, by-IDs) runs under the 30s `fetchTimeout` in `core/runtime/fetchers.go`. The cmd/event message taxonomy and screen-builder registry have landed; `HandleEvent` takes the typed `messages.Event` interface.
- **`core/session`** — session-scoped state container (Phase 02 deliverable, **done**): `session.Session` owns per-profile/region orchestration state — the `RowStore` (the single session-scoped per-type row store; see Caching Layers), `RelatedCache`, the enrichment queues and per-type maps, every generation counter (all typed `domain.Gen` after Phase 05a-gens), and the capability stores (`PolicyStore`, `IdentityStore`, `RuleSetStore`, `RegionListStore` for another Region's lists, and `ExposureSettingsStore` for the account and Region exposure settings, all listed in `core/session/stores.go`) — the first three replaced the deleted `core/aws/` package globals (`allPoliciesMu`, `identityCacheMu`, `sesRuleSetCacheMu`). `Session.Rotate()` is the single point that invalidates all of it on profile/region switch.
- **`core/resource`** — the stable façade API over `core/domain` + `core/catalog`, and the package most of the codebase imports (~1000 files, vs ~48 importing `core/catalog` directly). It carries type aliases (`resource.Resource = domain.Resource`, `resource.ResourceTypeDef = catalog.ResourceTypeDef`) plus substantial original logic of its own: navigation ID normalization (`NavIDFromValue`), related-panel entry and validation (`RelatedEnter`, `ValidateRelatedResult`, `FormatRelatedCount`), child-context resolution (`ResolveChildContext`), and the test-only related override registry (`relatedTestOverrides` — `SetRelatedForTest`/`AppendRelated` panic outside a test binary via a `testing.Testing()` guard; production `RelatedDef`s live on catalog literals). Canonical TYPES live in `core/domain`; the canonical declarative registry is `core/catalog`, populated by the per-category `core/aws/catalog_*.go` literals: resource types, child-view metadata, related defs, navigable fields, and fetcher/enricher declarations.
- **`core/aws`** — primarily the adapter layer: call AWS SDK APIs, transform responses into `resource.Resource`, and host a few non-UI helper subsystems that have not yet been split out. This layer should not know about Bubble Tea views.
- **`core/cache`** — persistence only: the on-disk availability/row cache — one directory per profile+region pair, one YAML file per resource type, no TTL by contract ([`design/cache-requirements.md`](design/cache-requirements.md) C1).
- **`core/demo`** — injected fake transport for development and tests, not a parallel feature architecture.

### Architectural Invariants

The invariants below are normative. Code that violates them is wrong even
if it "works" — the gen guards, registry completeness checks, and related
validators in `tests/unit/architecture_conformance_test.go` fail loudly when
any of these drift.

These are **current-state invariants**. The 020-architecture-refactor that produced them has landed: the embedded-`sessionRuntime` model is gone (session state lives in `core/session`), package-`init()` + `Register*` feature wiring is replaced by the declarative catalog (`core/catalog` + `core/aws/catalog_*.go`; zero feature-wiring `init()`, enforced by `make verify-zero-init`), the `Status`/`Issues` resource model is replaced by the canonical `Finding` model, markdown is generated (not input), shared selectors live in `core/semantics/selector/`, and screen/task boundaries are runtime-owned. Of the cross-cutting capability modules, cost is implemented (the Cost Explorer domain state machine in `core/costs` + `core/costs/screen`); logs and CloudTrail scan have no declarative capability contract yet (a follow-on workstream).

1. **One root application model owns session state and orchestration.**
   `tui.Model` owns the UI shell; the session state container
   (`session.Session`) lives in `runtime.Core` and is reached through
   typed `m.core.*` accessors. The renderer-agnostic boundary holds: all of
   `core/` compiles with zero Bubble Tea / Lipgloss / `internal/`
   dependencies, gated by `make verify-renderer-free` (a transitive
   `go list -deps ./core/...` check enforced by `make ready-to-push`).
   As the renderer adapter, `internal/tui` legitimately
   imports `core/session` and `core/aws`; nothing imports back into
   `internal/tui` from the core.
2. **Views render state and emit typed messages.** Views never call AWS
   directly. The clients live on `session.Session`; the adapter passes them
   to the tea.Cmds it builds from runtime `TaskRequest`s, and `View()` never
   uses them.
3. **The catalog is the declarative source of truth.** Supported resource
   types, related defs, navigable fields, fetchers, detail enrichers, and
   Wave 2 issue enrichers are declared as `catalog.ResourceTypeDef` struct
   literals in `core/aws/catalog_*.go`, installed once at startup via
   `aws.Install()` + `catalog.SetTypes(...)` — no package `init()` or
   `Register*` wiring (enforced by `make verify-zero-init`). There is no
   hand-maintained allowlist in dispatch code — background systems iterate
   catalog state and sort by declarative priority metadata.
4. **`core/aws` stays non-UI.** It primarily translates SDK types into
   `resource.Resource` and hosts a few helper subsystems, but it does not
   own navigation or Bubble Tea policy. It does not import `internal/tui`.
5. **Every async result carries enough identity to reject stale updates.**
   Every Msg with a `Gen` or `TypeGen` field must be stamped at dispatch
   time. Handlers MUST drop messages whose generation does not match the
   current session-wide / per-type counter.
6. **Cache invalidation is explicit.** Profile switch and region switch
   call `Session.Rotate()` (`Core.HandleProfileSelected`,
   `Core.HandleRegionSelected`): every gen counter is bumped and every
   map/queue is rebuilt in one place. Refresh does not rotate the session.
7. **Feature-specific caches do not hang off transport objects.**
   `*awsclient.ServiceClients` carries AWS clients only. Session-scoped
   caches live on `session.Session` (owned by `runtime.Core`) and reach
   detail enrichers via `*awsclient.DetailEnrichmentCtx`. Phase 02
   (`docs/historical/refactor/landed/02-session-owner.md`) deleted the legacy package-global
   caches in `core/aws/` — `allPoliciesMu` (IAM policies),
   `identityCacheMu` (caller identity), and `sesRuleSetCacheMu` (SES rule
   sets) — and replaced them with `PolicyStore` / `IdentityStore` /
   `RuleSetStore` capabilities owned by `session.Session`. `core/aws/`
   is now globals-free. What *does* belong on `ServiceClients` is the state
   that picks a client: `InRegion(region)` builds and caches one client set
   per region from the session's own config, and the bucket→region map
   feeding `s3For` is the routing table behind it. Both die with the client
   set, which a reconnect replaces wholesale. Which Region a read goes to is
   decided in two places only. A detail operation is begun with the Region
   its row was listed in (`Core.BeginDetailOperation`, from the Region the
   screen was pushed with), and its clients, enricher and related checks read
   there; the session's cached lists are not its lists and nothing it reads
   enters them. A related read of a value that names a Region (an ARN, a
   pipeline action's `Region`, a private zone's `VPCRegion`) goes through
   `core/aws/related_shared.go` (`clientsIn`, `namedReads`,
   `regionalAnswer`); no checker calls `InRegion`. A list read in another
   Region is read once per session through `RegionListStore`
   (`core/aws/region_list_store.go`), a session store every rotate and
   refresh replaces. The session stores the AWS transport reads through are
   listed once, in `core/session/stores.go`: `New`, `Rotate`, `WireStores`
   and `RefreshStores` walk that list, so a new store is reset, wired and
   refreshed by adding one entry. A resource's identity is its
   type, its Region and its ID: every navigate, fetch, reveal, child view,
   refresh, console link, related-cache key and result fold carries the
   Region its resource was read in (`""` for the session's), and a screen
   reads its own through the controller (`topRegionLocked`, `TopRegion`),
   never the session's. A CloudTrail lookup runs where the event was
   recorded: `resource.CloudTrailFilterIn` writes that Region into the
   filter, the type's `CloudTrailRegion` when it declares one and the Region
   the resource was read in otherwise. `NeedsTargetCache` prefetches the
   session's list, so a pivot that counts in a Region it computes does not
   declare it.
8. **Global keys are order-sensitive.** `Esc` is the back/dismiss key. `q`
   is the quit key in normal mode; it is not a navigation primitive.
   Input-mode and search-mode semantics take precedence over view-local
   bindings.
9. **AWS-supplied text is made inert where it enters, never where it is
   painted.** A tag value, a description, a name, a CloudTrail user agent
   and an AWS error message are all written by whoever can tag the resource,
   and AWS hands them back verbatim. `domain.Sanitize`
   (`core/domain/sanitize.go`) replaces every C0, DEL and C1 control with a
   single space, and every sequence an ESC or a C1 introducer opens — CSI,
   OSC, DCS, SOS, PM, APC, in both the two-character ESC spelling and the
   raw 8-bit one — with a single space for the whole sequence, payload
   included. `Resource.Sanitized`, `SanitizedFindings` and
   `SanitizedAttentionDetails` apply it to a resource's name, field keys and
   values, finding wording, attention rows and every string leaf of
   `RawStruct` — the SDK struct is not a presentation copy of `Fields`: a
   configured Path column and the generic detail projection read it directly,
   so a description that never reaches `Fields` still reaches a painter. All
   of them are copy-on-write, returning their input untouched when nothing
   changes, because a page of rows is shared with the cache writer's
   goroutine. `Resource.ID` is the one string left raw, because the next AWS
   call and the clipboard need the bytes AWS knows; every place that PAINTS an
   identifier asks `resource.DisplayID` for its displayed form, enforced by
   `tests/unit/tui6_display_id_gate_test.go` over the frame, title and label
   builders. The writers that call
   them are the boundary, and they are doors rather than one constructor
   because the row lane must sanitise BEFORE the controller lock (a page is
   twelve thousand rows on a large account, and per-row work under the lock
   is what the absorb-latency pin forbids), while the writer it protects runs
   under it. Every door into controller state that accepts a
   `resource.Resource`, a `[]resource.Resource`, findings or AWS error text
   calls one of them: `Controller.Handle` and
   `Controller.HandleResourcesLoadedEvent` — the TUI's own door — for a
   loaded page (`SanitizedRows`), the `ApplyResourcesLoaded` test seam, the
   cache-replay seed in `applyNavResult`, `ensureDetailState` for a resource
   opened straight into a detail screen,
   `applyDetailEnrichmentLocked` for one the detail enricher
   re-read, `SetTextResource` for the one a text screen titles itself with,
   `applyFindingToState` and `applyEnrichmentState` for enricher wording, the
   `FlashIntent` case for an error banner, `ListState.setFetchError` for the
   marker a failed refresh leaves over a list, and `ApplyCostsLoaded` for a
   Cost Explorer refusal, which quotes the dimension or tag key it refused
   both in the screen's error state and in the footer note a refused
   resource drill leaves.
   Behind those doors sits `core/session.RowStore`, which the availability
   probe and the prefetch write into without passing any of them: its ingress
   (`cloneIncomingRows`) crosses the boundary itself, so a row cached by a
   probe and seeded straight back out by an exact related navigation is as
   clean as a page.
   `ReplayRelatedCache`, `PatchListReapplyChecker`,
   `ApplyReapplyCheckerAgainst` and `BeginDetailWorkload` take a carrier and
   write no painted text of their own; each is exempt by name, with its
   reason, in the gate.
   That list is enforced by test, not by prose:
   `tests/unit/tui6_boundary_doors_gate_test.go` reads the doors out of
   `core/app` and follows each carrying argument into the calls it is passed
   to, so a door added without the call fails rather than going unreported —
   which is how the TUI's own door went uncovered while the demo still
   rendered a raw escape sequence.
   The gate's ceiling is `Controller.Handle`: its parameter is the
   `runtime.Event` interface, so no enumeration can say which payloads reach
   it, and the boundary call for the one payload that carries a page
   (`messages.ResourcesLoaded`) sits in the method by inspection rather than
   by proof. A second event type that carries AWS text into controller state
   through `Handle` would satisfy the gate while bypassing the boundary; the
   behavioural pins per lane are what cover that gap today.
   Nothing downstream re-checks, and nothing in a renderer strips — with one
   exception, and it is one because the screen and the clipboard want
   different things. A revealed secret (`views.RevealModel`) is the one value
   an operator takes away to use verbatim, so the clipboard hands back the
   bytes AWS stored while the screen paints the inert form, with a note
   whenever the two differ. That fact cannot live at a controller door: the
   reveal screen is renderer-local and no door carries the value.
   Everywhere else the
   painter's own C0-to-space mapping in `text.PadOrTrunc` stays, because a
   control character occupying no column is a fact about painting, and a9s's
   own SGR sequences must survive the painter or colour never reaches the
   screen. That is also why the boundary cannot live there — by the time a
   cell is styled, the value's escape and a9s's own are the same bytes.
   a9s paints colour in truecolor form (`38;2;R;G;B`), so a literal
   `ESC[31m` on a rendered surface can only have come from a value.

---

## Core Concepts

### The Elm Architecture (Bubble Tea)

Every interaction follows this loop:

```text
User Input → Update(msg) → (Model, Cmd) → View() → Terminal
                                ↑                      |
                                └──────────────────────┘
```

- **Model**: The entire app state is a single `tui.Model` struct (`internal/tui/app.go`)
- **Update**: Pure function — receives a message, returns new model + optional async command
- **View**: Pure function — renders model to string, no side effects
- **Cmd**: `func() tea.Msg` — runs async work (AWS calls, timers), returns a message

**Critical rule**: No blocking I/O in `Update()`. All AWS calls, timers, and network operations go in `tea.Cmd` closures.

### Messages

Views communicate exclusively via typed messages (`core/runtime/messages/`, with `cmd.go` for UI→core commands, `event.go` for core→UI events, and `messages.go` carrying the `Cmd` / `Event` / `GenStamped` marker interfaces). Views never import each other. The root `Model.Update()` routes messages to the appropriate handler.

Key messages (all are suffixless `Cmd` / `Event` types in `core/runtime/messages/{cmd,event}.go`):

| Message | Purpose |
|---------|---------|
| **Navigation** | |
| `Navigate` | Push (or replace) a view — detail, YAML, JSON, etc. `ReplaceCurrent` swaps instead of stacking |
| `PopView` | Request current view dismissal (emitted by `HelpModel` and `IdentityModel` on keypress) |
| `EnterChildView` | Open a child resource list (e.g., S3 objects) |
| `RelatedNavigate` | Navigate to a related resource type (from navigable field or CloudTrail pivot) |
| **Resource loading** | |
| `ResourcesLoaded` | Deliver fetched resources to a list view |
| `LoadResources` | Trigger async resource fetch |
| `LoadMore` | Trigger next-page fetch (pagination) |
| `ByIDFetchFailed` | A by-ID fetch found nothing or failed; names the `TargetType` and `ID` |
| **Session & identity** | |
| `InitConnect` | Trigger AWS session setup |
| `ClientsReady` | AWS clients connected and ready |
| `IdentityLoaded` | Caller identity result for status bar |
| `IdentityError` | Caller identity fetch failure |
| `ProfileSelected` | User confirmed profile selection |
| `RegionSelected` | User confirmed region selection |
| `ThemeSelected` | User confirmed theme selection |
| `ThemeFileRead` | The selected theme file was read (bytes or error) |
| **Enrichment & related** | |
| `EnrichDetailResult` | Deliver enriched resource back to detail/YAML/JSON view |
| `RowEnriched` | One row's on-demand Wave 2 answer (a row the sweep left at its inspection cap) |
| `RelatedCheckResult` | Deliver one related-check result to detail view — carries `Result.Err` (checker failure), `Pass` (the pass of the check), `LazyAddError` (a read of target rows that failed beside the answer: FetchByIDs, or part of the target's prefetched list; a panicking checker is recovered by `RunRelatedDef` in `core/runtime/executor.go` and surfaced as that row's error), `LazyAddedResources` (out-of-scope targets resolved via `FetchByIDs`), `CachedPages` (cold-miss prefetch); app handler routes errors to `Flash{IsError: true}` so the `!` error log captures them |
| `RelatedCheckBatch` | All related-check results of one detail operation in one event |
| **Availability & Issue Counts** | |
| `AvailabilityCacheLoaded` | Deliver disk-cached availability + issue count data (includes `IssueCounts`, `IssueKnown` maps) |
| `AvailabilityPrefetched` | No-cache-mode availability + issue counts + retained resources for Wave 2; `PrefetchErr` carries per-type fetch failures aggregated across all registered paginated fetchers, surfaced via `Flash` |
| `AvailabilityChecked` | One resource type's background probe result (count, page truncation and retained `Resources`). It carries no issue count: the handler stores the rows, carries their Wave-2 findings over, and emits the badge from `Core.issueBadge` over what the store then holds |
| `EnrichmentChecked` | One resource type's Wave 2 enrichment result (per-resource `Findings` / `AttentionDetails` / `FieldUpdates` / `TruncatedIDs` maps; dual-generation guard via `Gen` + `TypeGen`). It carries no issue count and no cut flag — the menu badge is recomputed by `runtime.IssueCount` over the freshly folded rows, and whether it is a lower bound is read from the marked rows |
| **UI feedback** | |
| `Flash` | Show a temporary status/error message |
| `ClearFlash` | Auto-clear flash after timer |
| `APIError` | AWS API call failure |
| `ValueRevealed` | Deliver revealed secret/parameter value |
| `CostsLoaded` | Deliver one Cost Explorer fetch result |

Some actions have no message type. Refresh (`ctrl+r`) and copy (`c`) are key handlers in the TUI adapter (`handleRefresh`, `handleCopy` in `internal/tui/runtime_adapter_navigate.go`). Detail enrichment and related checks start as runtime `TaskRequest`s, not as messages.

### View Stack

Screen state has two stacks that move together:

- `app.Controller` (`core/app/controller.go`) holds `stack []Screen`. It owns all logical screen state: menu cursor, list rows, detail fields. Both the TUI and the web renderer read it through `Controller.Snapshot()`.
- `tui.Model` (`internal/tui/app.go`) holds `stack []*rendererState`. One entry carries only renderer state: viewport, search widget, right column, scroll offset, reveal payload, help context and terminal size. It stores no view model.

```text
[MainMenu] → [ResourceList] → [Detail] → [YAML/JSON]
   ↑ bottom                         top ↑ (activeRS)
```

The TUI stack helpers are in `internal/tui/app_stack.go`:

- `pushRS(rs)` — append to the stack
- `popRS()` — remove the top entry and pop the controller screen through `ActionBack` (Esc pops; `q` quits the app). It returns `false` when one entry remains.
- `activeRS()` — `stack[len(stack)-1]`; `updateActiveRS(msg)` sends a message to it

A screen can absorb Esc in place (the costs screen pops one drill level). `popRS` pops the TUI entry only when the controller stack got shorter.

**View replacement** (`ReplaceCurrent`): `messages.Navigate` has a `ReplaceCurrent bool` field. When it is true, the navigate handler calls `popRS()` before it pushes the new screen, so the new view replaces the current one. Detail, YAML and JSON use this: switching from YAML to JSON replaces in place (`list → detail → JSON`) and does not stack (`list → detail → YAML → JSON`). Esc always returns to the view underneath (detail), not to the previous sibling view.

The navigate handler (`handleNavigate` in `internal/tui/runtime_adapter_navigate.go`) pushes the screen at once. Async data arrives later via messages.

---

## Project Structure

```text
cmd/
  a9s/              # main binary — CLI flags, tea.NewProgram (--demo, --web)
  readmegen/        # generates README.md from docs/README.tmpl.md + docs/shared/
  viewsgen/         # generates .a9s/views/*.yaml from built-in defaults
  refgen/           # generates views_reference.yaml from AWS SDK struct reflection
  preview/          # renders static TUI design mockups (no AWS)
  catalogen/        # catalog codegen
  snapshot/         # web-e2e snapshot collector
  checklist/        # web-e2e checklist oracle
  democount/        # prints the demo list-title counts the smoke scripts expect
  readonlycheck/    # AST scan for write-verb calls in core/aws and core/runtime (`make verify-readonly`)

core/            # platform-agnostic core — renderer-free, gated by `make verify-renderer-free`
  app/           # headless controller (Controller) — shared list/detail/menu/cost state+render, consumed by both tui/ and web/
  aws/           # AWS service clients, resource fetchers, related checkers, enrichers, catalog_<category>.go type defs
  buildinfo/     # version resolution (ldflags at build time)
  cache/         # on-disk availability/row cache — one dir per profile+region pair, one YAML file per type, no TTL (see Caching Layers)
  catalog/       # canonical resource catalog: ResourceTypeDef + FindingDef, aggregated from `core/aws/catalog_*.go` literals, installed via `aws.Install()` + `catalog.SetTypes(...)`. The sole source of truth; the legacy `Register*` registry is gone.
  config/        # YAML config loading, built-in DETAIL fields per service category (defaults_<category>.go); the list columns are read off the catalog
  consolelink/   # AWS console deep-link URL builders (partition-aware Regional/Global/GoView, https+console-domain Valid guard, Resolve with the generic /go/view ARN fallback) — backs the o/O keys
  costs/         # Cost Explorer domain state machine (records/store/grid/windows); costs/screen for fetch planning + drill
  demo/          # synthetic fixture data for --demo mode
    fixtures/    #   per-service Go structs (ec2.go, iam.go, etc.)
    fakes/       #   per-service fake API implementations
  domain/        # leaf type-declaration package: Resource, Type, Severity, FindingCode, Finding, AttentionDetail, Color, Gen, plus query-contract types. Introduced in Phase 01 (`docs/historical/refactor/landed/01-projection-hook.md`); `Gen` added in Phase 05a-gens.
  fieldpath/     # struct field extraction via reflection (frozen — don't modify)
  iampolicy/     # shared policy-exposure engine: statement parsing, public/cross-account evaluation, privilege-escalation action sets
  jsonyaml/      # renderer-free JSON→YAML helpers (used by projection without pulling in lipgloss)
  logging/       # process-wide structured logger behind --log-file (off by default)
  resource/      # stable façade over domain/ + catalog/ — type aliases plus original helpers (NavIDFromValue, RelatedEnter, ResolveChildContext) and the test-only related override registry
  runtime/       # platform-agnostic app core: Core (orchestrator.go), handlers, screens, tasks, state, intents; 30s fetchTimeout on interactive fetch lanes (fetchers.go)
    messages/    #   typed Cmd/Event message taxonomy (cmd.go, event.go, messages.go marker interfaces)
  secretscan/    # plaintext-credential scanner shared by every enricher that reads user data, variables, outputs and definitions
  semantics/     # shared semantic helpers: projection (DetailProjector), ctevent (CloudTrail event summarization), selector (shared ARN/tag matching)
  session/       # session.Session — all session-scoped mutable state + capability stores; Rotate() invalidates in-flight gens
  trace/         # --trace JSON-lines diagnostic stream of the detail-operation lifecycle
  web/           # web mode: HTTP server rendering the same controller state (server.go, templates/, static/)

internal/
  tui/           # Bubble Tea adapter shell — GPL-3.0-or-later only; as the renderer adapter it imports core/session and core/aws to supply clients and translate runtime TaskRequests into tea.Cmds
    keys/        #   key bindings (single Map struct, one file)
    layout/      #   frame rendering (borders, title, status line)
    styles/      #   Tokyo Night Dark palette, theming system
    text/        #   text utilities (PadOrTrunc for column rendering)
    views/       #   all view models (see View Types below)

tests/
  unit/          # black-box behavior tests, package `unit` (run via `make test`; `make test-race` adds -race). White-box tests live in-package next to the code — see Test Architecture.
  integration/   # gated by //go:build integration
  testdata/      # Go fixture helpers, golden render files, view-config YAML and AWS-profile test inputs (no live AWS)
```

---

## Resource Model

This section describes the current resource model on `main`. It is intentionally conservative: it explains the struct the codebase uses today, not the canonical finding model planned in [`docs/historical/refactor/03-finding-model.md`](historical/refactor/03-finding-model.md).

```go
// core/domain/resource.go   (Phase 01 moved the struct out of core/resource;
//                                core/resource/resource.go is a thin alias file:
//                                `type Resource = domain.Resource` plus the DedupByID helper.)
type Resource struct {
    ID               string                          // primary identifier (instance ID, ARN, name)
    Name             string                          // display name (from Name tag or identifier)
    Type             string                          // resource short name ("ec2", "rds", ...); empty = unknown
    Fields           map[string]string               // pre-extracted column values, snake_case keys ("instance_id", "vpc_id")
    RawStruct        any                             // original AWS SDK typed struct (e.g., ec2types.Instance) for reflection-based detail rendering
    Findings         []Finding                       // canonical finding list; populated by fetchers/catalog finding tables (Wave 1) and by Wave 2 (`applyEnrichment`)
    AttentionDetails map[FindingCode]AttentionDetail // structured detail rows keyed by stable `FindingCode`; consumed only by detail view's Attention section
    Parent           ParentContext                   // parent context a child row's drill resolved (ChildViewDef.ContextKeys); nil on a top-level row
}
```

- **Type** — short-name field added in Phase 01 (`docs/historical/refactor/landed/01-projection-hook.md`) so that downstream packages (semantics, projection) can route by type without re-deriving it.
- **Findings** — the canonical resource-health surface (`domain.Finding{Code, Phrase, Detail, Severity, Source}`; Phrase = short S4 cause, Detail = optional richer S5 sentence). Drives row coloring, list-view status display, menu issue badges, and the ctrl+z attention filter. Wave 1 entries carry `Source = "wave1"`; Wave 2 entries carry `Source = "wave2:<short>"` and are written by `Core.applyEnrichment` in `core/runtime/helpers.go`. The legacy `Status string` / `Issues []string` fields and the per-enricher `Bump/StripFindingSuffix` algebra are gone; the `(+N)` multi-finding suffix is derived centrally from `Findings` by `domain.StatusPhrase` (`core/domain/finding.go`).
- **AttentionDetails** — supporting facts (rows shown in the detail-view Attention section) keyed by stable `FindingCode`. `FindingCode` is never displayed.
- **Fields** — flat key-value pairs populated by each fetcher. Used for list table columns and simple detail rendering. Keys are snake_case (e.g., `"instance_id"`, `"vpc_id"`).
- **RawStruct** — the actual AWS SDK struct (e.g., `ec2types.Instance`, `s3types.Bucket`). Used by detail/YAML/JSON views via reflection for deep field path traversal (e.g., `"State.Name"`, `"Placement.AvailabilityZone"`).

**A detail path reads the struct.** In a view's `detail:` list, a path-form field (`{Path: X}`) reads `RawStruct` through `fieldpath.ExtractFieldList`; `Fields` is not consulted for it. A key-form field (`{Key: k}`) reads `Fields[k]`. A row with no struct (a cache-replayed or degraded row) reads `Fields` for a path too, by case-folded name, then snake_case, then, the key the path is stored under (the type's `ReplayKeys`, so `State.Name` reads `Fields[state]`, and every list column that reads its path from the struct, under `projection.StorageKey`: the one rule the list cell, the save and the replay share, so a user column `{Key: billing_tenancy, Path: Placement.Tenancy}` replays its value), then dotted sub-keys. A value only a fetcher computes (a humanized word, a formatted size or time, a fact derived from an absent field) is declared key-form in the type's default detail. The rule removes the case where one path showed the struct on one row and a `Fields` value (a finding phrase, a single sub-field) on another. One screen, one form: a top-level row's value goes through `detailValue` (`core/app/detail_body.go`), which formats a key a column declares a kind for the way its list cell is formatted and a replayed path value by its SDK leaf (a struct scalar is read with its kind by `projection.PathValue` and formatted by `domain.FormatValue`, and `fieldpath.FormatValue` gives the projector's own time and bool scalars to the same formatter; see "A column declares the kind of its value"), and a nested row is one line built once from `ToSafeValue` by `detailValue`, which gives a nested bool or time the same `FormatValue` form (`Yes`/`No`, the minute) before the line is written; no step rewrites a written line except the type's declared wording (`humanizeDetailItem`), which replaces the whole row. A detail row leaves out what the SDK fills in for "not set": a zero time, and a zero `Quantity` beside its empty `Items` list (with the map that leaves empty); every other `0` and `false` is shown. That rule is for SDK values: a JSON document (one held in a string, or one a detail enricher stored in a field typed `any`) is shown as written, empty `{}` and `[]` included. The YAML view keeps that `Quantity: 0`, as JSON shows it. A key-form field whose value is a JSON object expands into a header and nested rows exactly as a path-form one does (`expandFieldItems`). A type that declares no detail field shows its `Fields` in name order; a type that declares any, path-form or key-form, shows exactly the declared rows in the declared order. `tests/unit/t9b_dev_detail_guard_test.go` walks every demo row at every drill level and fails when a path-form row differs from its struct value, hides a readable value the fetcher stored under the matching `Fields` key, renders one field twice in one row, or shows rows other than the declared ones in the declared order.

### Resource Type Registration

Resource types are registered declaratively through the catalog: each type is one `catalog.ResourceTypeDef` struct literal in a per-category `core/aws/catalog_*.go` file, aggregated by `core/catalog` and installed once at startup via `aws.Install()` + `catalog.SetTypes(...)`. There is no `init()`/`Register*` feature wiring — fetchers, enrichers, related defs, navigable fields, field keys, and aliases are all direct fields on the struct literal (see the `ResourceTypeDef` shape below). Adding a resource type is the mechanical four-file change described in [`docs/historical/refactor/00-overview.md`](historical/refactor/00-overview.md) (catalog literal + transport + demo fixture + tests); `make verify-zero-init` enforces zero feature-wiring `init()`.

### Resource Type Definitions

```go
// core/catalog/types.go    (canonical home; `core/resource/types.go`
//                               re-exports as `type ResourceTypeDef = catalog.ResourceTypeDef`
//                               for zero-churn backward compat.)
type ResourceTypeDef struct {
    // Identity & display
    Name        string           // "EC2 Instances" — display name
    ShortName   string           // "ec2" — colon-command alias and registry key
    Aliases     []string         // alternative command names
    Category    string           // main-menu group (e.g., "COMPUTE")
    ListTitle   string           // overrides ShortName in list frame titles; empty = use ShortName
    TitleOmitsID bool            // detail title renders "detail -- <Name>" for opaque synthetic IDs
    CostExplorerServiceName string // Cost Explorer SERVICE dimension for the cost drill-down; empty = unsupported
    Columns     []domain.Column  // table columns for list view — Key/Path (what the cell reads), Title, Width, Kind
    LifecycleKey string          // Fields key holding lifecycle state, and the type's declaration of WHICH column is its status column: the one naming this key. Defaults to "state"
    IdentityKey string           // column key for enrichment row-marker placement; empty = use the IdentityColumnIndex cascade
    CellDecorators map[string]func(domain.Resource, string) string // transforms cell values per column before render
    CopyField   string           // overrides which Fields key `c` copies; empty = copy ID
    ConsoleURL  func(domain.Resource, string, string) string // AWS console deep link for a row (region, accountID); "" = no page / missing input, Resolve falls back to Fields["arn"] via /go/view

    // Behavior — fetchers and enrichers are struct fields, not registrations
    Fetcher             domain.PaginatedFetcher  // Wave 1 paginated fetcher
    AvailabilityFetcher domain.PaginatedFetcher  // optional cheaper probe-only fetcher; nil = use Fetcher
    Wave2               any                      // aws.IssueEnricher{Signals, Priority}; nil = no Wave 2 signal
    Project             domain.DetailProjector   // custom projector; nil = projection.GenericWithConfig fallback
    Related             []domain.RelatedDef      // right-column related-panel defs (contract: docs/related-resources.md)
    Navigable           []domain.NavigableField  // detail-view field → target-type navigation
    Children            []domain.ChildViewDef    // child views triggerable from the list (key bindings)
    Reveal              domain.RevealFetcher     // secret reveal (`x` key); nil = no reveal
    DetailEnrich        domain.DetailEnricher    // on-demand detail enricher; nil = none
    FieldKeys           []string                 // valid Resource.Fields keys the Wave 1 fetcher produces
    FieldAliases        map[string]string        // source field key → alias key copied by ApplyFieldAliases
    FetchByIDs          domain.FetchByIDsFunc    // by-ID fetch, bypassing pagination (lazy related adds)
    FilteredFetcher     domain.FilteredPaginatedFetcher // server-side filtered page fetch
    IssueEnricherFieldKeys []string              // Fields keys the Wave 2 enricher writes via FieldUpdates
    ChildFetcher        domain.PaginatedChildFetcher    // set on child-type entries via catalog.SetChildTypes

    // Cross-cutting
    CloudTrailKey string         // "LookupAttr:ValueSource" for CloudTrail pivot; empty = no `t` key
    CloudTrailQualifier catalog.CloudTrailQualifier // parent field + event JSON paths that hold it; an event naming another parent is dropped
    ExcludeFromIssueBadge bool   // no issue number on the menu badge or list title; rows colored, counted and kept by ctrl+z like any type's (used by ct-events)
    StubCreator func(string) domain.Resource // builds a minimal stub for auto-navigate when cache is empty
    RelatedContextFromIDs func([]string) map[string]string // extracts parent context for related-panel navigation

    // Color, augmentation, findings
    Color    func(domain.Resource) domain.Color // REQUIRED: classifies row health from its findings
    Augment  domain.Augmenter                   // optional post-projector section hook (e.g. EC2 status checks)
    Findings []FindingDef                       // declarative finding-code table: {Code, Phrase, Severity, Source, States, Class, ...}

    // Lifecycle state table (see "Lifecycle state model" below)
    StateEnum    []string           // every value AWS can report under StatusKey(): the SDK enum's Values() or the documented list
    NormalStates []string           // the values that raise no finding
    UnknownState domain.FindingCode // the code a value outside StateEnum raises
    StateRequired bool              // AWS always sets the field (required in the SDK): an empty value raises UnknownState
}
```

`Columns []domain.Column` is the ONE declaration of a type's list columns: which there are, in what order, each with its title, its width, where its cell reads its value (`Key`, `Path`) and, for a key the type computes, what kind of value it is (`Kind`). Every column says where its value comes from: a column that declared neither had its cell looked up by turning the title into a field key, which held only while the title and the fetcher's key agreed letter for letter. The fifteen status columns that were resolved that way name `state`, the lifecycle key their cell reads — their value is the type's finding phrase and no fetcher writes it, which the producers gate answers with one rule about the shape rather than an entry per type.

`config.DefaultConfig()` derives the built-in view's `list:` block from the catalog — `config.ListColumnsFromCatalog` — so there is no per-type column list in `core/config` to drift from it, and `go run ./cmd/viewsgen/` writes what the catalog says into `.a9s/views/*.yaml`.

It was two declarations, and they disagreed. The defaults declared columns the catalog did not (a Status column on twenty-nine types), at different widths, in a different order, and the catalog declared columns no view ever rendered (six on `ct-events`); which of the two a change reached depended on which file its author happened to open, which is how lambda's Handler column existed on the demo bench and on nobody's account. A `Sortable` flag rode along on every column until nothing was found to read it: `handleActionSort` sorts on whatever key the action carries, so a column declaring itself unsortable sorted like any other, and the tests asserting the flag were asserting the literal back to itself. It is gone; a column that must refuse a sort needs the refusal first.

**The status column is declared, not inferred.** A type's `LifecycleKey` names the Fields key its state lives under — read everywhere through `ResourceTypeDef.StatusKey()`, which supplies the `state` default the four callers used to each write out — and the column naming that key IS its status column — `config.IsStatusColumn` is the one answer, asked by the render cascade, the decorator lookup and the status-column resolver, all in `core/app/list_columns.go`; the cache save lane needs no predicate, since with one key the status column is the keyed column it is. A type whose state is a computed verdict rather than an API field names that verdict's key: tg's `health_summary`, sg's `risk_summary`, cb's `last_build`.

A resolved list is the merge of the view file with the build (see "A generated view file records what was generated, item by item"), and each column in it, merged or not, is the status column only when its key is the type's lifecycle key.

`catalog.FindAny` is the only exported resolver for a type name. `find` and `findChild` are unexported, because a lookup that answers for half the catalog reads like a general one at the call site and every caller that picked a half was wrong for the other: a child view file was "no such type", and a child type's `Related` and `Navigable` were declarations nothing read. `TopLevelOnly` and `ChildOnly` exist for the three callers whose answer IS one half — `resource.FindResourceType` is the parents accessor, `GetChildType` the children one, `GetPaginatedChildFetcher` reads a field only a child has — and their names say so where `Find` never did. Inside `core/resource` the getters ask `typeDef`, which is `GetChildType` (so a type a test registered is a type) then `FindAny`.

What a load can say about a file it read is one report. A file whose name resolves to no type this build has is a file the operator wrote that reaches no screen, so the loader keys every view by the RESOLVED short name — `EC2.yaml` and an alias both land on `ec2` — and reports a name that resolves to nothing. A column nothing can fill is the same mistake one line lower: `config.ColumnFilled` is the one rule for it, asked by the report and by the producers gate, and it counts a RawStruct path as a producer only when the path resolves to a value on one of the type's `RowTypes` (see "The row's struct types are declared").

Two files in ONE directory naming one type is the third: the later one replaces the earlier WHOLE — merging them per field would put one file's columns beside the other's detail rows, a screen neither file describes — and the report names both and says which is in use. Across directories it is not a collision but the documented lookup chain. `config.LoadFromDirs` reports all three, once each, and hands back the config anyway. Both lanes keep the file and show the report in the same words: `config.ReportText` composes the one sentence — which says whether the operator's file or the built-in defaults are in use, because a parse error means nothing loaded while an unfillable key costs them one column — and the TUI flashes it, the web page carries it in the flash its own header renders, and the web server logs a copy to stderr. The web used to write it to stderr alone, after replacing the whole config with the defaults.

The cell reads a finding phrase first — the phrase is what the operator is being told about the row — and then that one key, and then the column's `Path`. It used to read the lifecycle key, then the literal `"status"`, then the column's own key, while the predicate answered on the TITLE as well, so a column titled Status was the status column whatever it declared and the declaration was consulted third: tg showed `available` where its own column said `unhealthy targets: 2/5`, and cb showed `succeeded` for `last build failed`. The save lane carried its own copy of that three-spelling order so the key it persisted under matched the key the replay read first; with one key there is nothing to copy, and `saveFieldKey` treats the status column as the keyed column it is — which is what makes the cell survive a restart unchanged.

`resource.ResolveListColumnCascade` is still the one resolver, because an operator's own file is a third thing: it owns which columns there are, their order and their widths, and the catalog's `Key` is merged onto every title both declare, inside `ResolveListColumnCascade`. A type no view declares at all — a type a test registers is the only one left — resolves through `config.ListColumnsFromCatalog`, the same translation the built-in views come from. It used to build those columns by hand instead, and dropped the path and the sort key while doing it, so a type registered by a test resolved its columns by different rules from one the catalog registers, and a test could pass on a shape production never renders.

It was two paths, and that was a defect rather than a subtlety. A loaded view file came back verbatim, so the catalog's `Key` was dropped for anyone who had ever started a9s, while a nil config got the merged set. The demo bench and the account an operator looks at therefore resolved cells by different rules: a cell could be right on the bench that acceptance reviews and wrong on every real screen, which is what CodeBuild's Source Type was, and lambda's Handler column existed on the bench and on nobody's account. `tests/unit/misc4_r8_columns_agree_test.go` holds the overlap honest: for every title both declare, the two arms must render the same cell over every demo row, and hold one order.

Whether a field's value is an AWS constant an operator should not have to read is declared on neither of those two. A path whose SDK leaf is an enum reads in words by its kind, in the list and in the detail alike. Any other field whose value is a constant (a key a fetcher computes, a plain-string SDK field) is named in `ResourceTypeDef.HumanizeFields`, a list of field identifiers on the type itself. The list column, the detail projector and any later reader resolve it through `catalog.HumanizeFieldKey`, which drops case and the separators between words — underscores, spaces and dots — so one entry answers every spelling the same fact is reached by — a RawStruct path on a column, a dotted path on a nested one, a snake_case key from a fetcher, a label on a detail row. The dot is load-bearing rather than tidy: one fact reaches its surfaces under different spellings — a column names it by the RawStruct `Path` the view declares, a fetcher by a snake_case key, and the detail projector by the composed path a nested row renders under — and an entry that did not fold the dot would answer for one surface while the other went on printing the constant. A path whose leaf is the fact but whose ancestors are not does not fold to its leaf — dropping a word is not normalizing a spelling — and is declared alongside the leaf's own. The declaration belongs to the FACT and not to a surface: while it lived on the column, a field no column happened to show had nothing to carry it, and the detail rendered the SDK constant verbatim (mwaa's `EndpointManagement`), while a field with a column could read as words in the list and as a constant in the detail. Only enum-shaped values belong there — a name AWS assigned and a person types back stops being searchable once it is reworded. `tests/unit/aws6_humanize_owner_test.go` sweeps every demo detail row for a value shaped like an SDK constant. Its survivors are two lists that are not the same thing. `catalog.VerbatimPaths`, the production exception list that the list cell and the detail both consult through `ResourceTypeDef.Verbatim` (folded by `HumanizeFieldKey` like `HumanizeFields`), carries the reason each value is an identifier a person types back, and every reason has to name the AWS field whose value that is — in the field's own words or by spelling its name — because a reason that says only what the value is used for does not say which field must not be reworded; the list also carries a recorded size, so an entry is added by a line a reviewer reads rather than by one more key in a long map. `rawEnumDetailDebt` was w198's worklist and is empty, under a ceiling of zero: an entry above the ceiling fails, an entry that stops rendering raw fails until the ceiling comes down with it, and a constant on neither list fails the sweep, so the list can only shrink.

A9s's own verdicts are not declared at all: a classification a9s computes rather than reads from AWS — a log line's class, a role's trust summary — is written in the words it renders in, at the one place that computes it.

`Color func(domain.Resource) domain.Color` is part of the type definition and drives row classification. Classifiers resolve color from the findings via `colorFromAnyFinding` (worst finding severity wins, wave1 or wave2); a top-level type has no classifier that runs its findings again over `Fields`, because the disk cache keeps `Findings` with the row. Color, the Status cell text and the detail Attention block therefore share one source — the row's findings — which is enforced by the color-vs-findings conformance gate (`tests/unit/qa_color_findings_conformance_test.go`, empty allowlist). The function returns the renderer-free `domain.Color` health enum; the TUI maps it to a concrete style via `styles.ColorStyle` at render time.

### Lifecycle state model

The catalog declares what each lifecycle value means. One table per type, and nothing else maps a status:

- **Class.** `catalog.LifecycleClass` is one of Normal, Transitional, FailedLive, Paused, TearingDown, Ended, PendingDeletion. Each class has a default severity (`DefaultSeverity`): Transitional, TearingDown and PendingDeletion are Warning, FailedLive is Broken, Paused and Ended are Dim. A `FindingDef` that uses another severity sets `SeverityDeviates`, and a guard lists every deviation.
- **Table.** A state `FindingDef` names the AWS values that raise it (`States`) and its `Class`. The type names its `NormalStates`, its `StateEnum` and its `UnknownState` code. A guard checks that each `StateEnum` value is in exactly one of `NormalStates` or one `FindingDef.States`, and that every declared value is in `StateEnum`.
- **Mapper.** `catalog.Lifecycle(td, raw)` returns the class and the state code. A value outside the table returns Transitional and `UnknownState`, so the row shows "`<value> (unrecognised)`" and keeps its other signals. Every UnknownState FindingDef is made by `unrecognisedStateDef` (`core/aws/catalog_degraded.go`), so the phrase reads the same on every type. `aws.LifecycleClassOf(shortName, raw)` is the by-name accessor.
- **Emitter and composer.** `aws.StateFinding` is the one Wave 1 emitter of a state finding. A fetcher returns its posture findings separately and `aws.withState` joins them; the emit door (below) keeps posture for Normal, Transitional, FailedLive and Paused, and only the state finding for TearingDown, Ended and PendingDeletion. A check that needs another rule declares it on its own `FindingDef` (`AppliesIn` for classes, `AppliesInStates` for values), and `catalog.Applies` reads that declaration; an enricher asks `catalog.Applies` before it reads. A second axis AWS reports beside the lifecycle value (Redshift availability, Beanstalk health, OpenSearch processing) declares the classes where it says something the state does not, and a finding AWS reports about a stopped resource (an ECS task's stop code) is the one kind that names a class that is not live. No fetcher tests a status string to decide what to report.
- **Wave 2.** The runner (`enrichableRows`, `core/runtime/probes.go`) drops rows whose class is TearingDown, Ended or PendingDeletion before the enricher and before the cap. A pass whose answer exists only once a resource stops (the ecs-task exit codes of a stopped task) or while it is stuck leaving (the failed scaling activity of an Auto Scaling group in `Delete in progress`) declares `ReadsNonLive` on its `IssueEnricher` and keeps those rows; its findings then declare the classes they stand in. No enricher has its own lifecycle filter.
- **Degraded rows and the filter.** A degraded row (`DegradedDetails`) leaves the lifecycle field empty and records its finding code in `degraded_finding`; the Status cell is the finding's phrase. The list text filter also matches the status value a row stores under its type's status key, on every type (`listRowMatches`), so `/running` finds running instances and `/attached` associated Elastic IPs whose healthy Status cell is blank.
- **Child kinds.** A child view whose item carries an AWS lifecycle value declares the same table as a top-level type: Glue runs, Step Functions executions and their history events, CodeBuild builds, pipeline actions, CloudFormation events and resources, Auto Scaling activities, target health, ECS service tasks (the `ecs-task` table, shared as one declaration) and Transfer agreements; `dbi-snap` and `dbc-snap` do too. A child value that a top-level enum also holds is in the class the top-level table gives it (a stack resource in `ROLLBACK_COMPLETE` is FailedLive like the stack). An in-flight item is Transitional and a cancelled one is Paused on every kind. An empty value is Normal unless the kind declares `StateRequired` (sfn executions and history events, CloudFormation resources, Auto Scaling activities, whose SDK members are required). A state FindingDef whose slot the emitter may leave empty declares the wording in `SlotDefault` (a target health state AWS gives no reason for); a value the table does not know is always worded as AWS reported it. A pipeline stage's own `LatestExecution.Status` is a second axis beside its action rows: AWS fails a stage through a stage condition with every action succeeded, so the pipeline's failed-stage finding reads the stage status and names the failed action when there is one. A parent's "latest item" enricher (glue, sfn, cb, asg, tg) asks the child's table through `latestItemState` (`core/aws/lifecycle.go`). The three parents that show their newest item (glue, sfn, cb) go through `setLatestItem`: it writes the item's own Status phrase into the parent's cell, blank for a normal item, and raises the parent's latest-failed finding exactly when the item is FailedLive; an item in flight, stopped or unknown raises nothing and leaves the parent's colour to its other findings. A list fetch carries the type's `IssueEnricherFieldKeys` cells from the rows it replaces (`applyResourcesLoaded`, `core/app/list_body.go`), because a fetch never writes them and a partial fetch dispatches no new Wave 2 answer.
- **Fields.** `Fields[StatusKey()]` holds the value AWS reported or the value a background check wrote. The Status cell of every type shows the finding phrase, or nothing on a row with no finding; it never shows the stored value. A cache file of an older schema version is skipped at load, so the phrase that version 1 and 2 files stored under that key never reaches a row.

Second axes stay ordinary code beside the table: Beanstalk `Health`, Redshift `ClusterAvailabilityStatus`, CloudFront `Enabled`, EKS and node-group `Health.Issues`, the ECS task stop code, OpenSearch `Processing`.

### Finding applicability: kind and lifecycle through one function

Whether a finding can stand on a row depends on two facts AWS reports: the lifecycle value (above) and the kind of resource. A Ray job has no security configuration to miss, a DB instance in a cluster takes its deletion protection, backups and Availability Zones from the cluster, and a log group outside the Standard class has no metric filters and does not answer `GetLogEvents`. Both facts are declared, and one function reads them.

- **Classifier.** A type whose findings depend on its kind declares `Kind func(domain.Resource) string` and `Kinds []string` on its catalog literal. The classifier is the one reader of the AWS field that says what the resource is (glue `Command.Name`, ssm `Type`, logs `LogGroupClass`, elb `Type`, ses `IdentityType`, the dbi cluster membership and replica source, the snapshot `SnapshotType`, the kms key manager, spec and origin, the role path, the apigw protocol). `Kinds` is the AWS enum where there is one. A row rebuilt from `Fields` alone is classified from the value the fetcher stored.
- **Declaration.** A `FindingDef` that exists on some kinds only says which in `OnlyKinds` or `NotKinds`. A kind neither list names is excluded by `OnlyKinds` and included by `NotKinds`, so a value AWS adds later reads the way the declaration's form says: the log metric-filter check is `OnlyKinds: STANDARD`, so a class AWS adds is not checked. Install panics on a kind declaration on a type with no classifier. A `PolicyDecl` carries `NotKinds` for both policy findings it builds.
- **One function.** `catalog.Applies(type, code, class, raw, kind)` reads the lifecycle and the kind declarations together; `catalog.AppliesToRow(type, code, row)` is the same rule for a row of that type, reading the lifecycle from `Fields[StatusKey()]` and the kind from the type's classifier. A code is judged by the declaration of the type whose row carries it: one code can be declared by two types with different rules (`ecs-task` and its child view `ecs_tasks`), and each row follows its own type's. The state finding a row's value raises always stands. Nothing else allows or withholds a finding.
- **A row knows its type.** `aws.Install` binds every function of a catalog type that returns rows (`Fetcher`, `AvailabilityFetcher`, `FilteredFetcher`, `FetchByIDs`, `ChildFetcher`, `DetailEnrich`, `StubCreator`) to the type it is registered under (`bindTypes`, `core/aws/install.go`): each row it returns carries `Resource.Type`, and no fetcher writes the type itself. A fetcher whose per-item describe failed records the cause only (`degradedRow`, `markDegraded`, `core/aws/degraded_resource.go`); binding turns it into the type's own "details denied" or "details unavailable" finding. Both doors read the type from the row and apply one rule, `catalog.Judge`: a code an installed type does not declare panics in every binary. `tests/unit/t12_dev_guards_test.go` proves statically that every code a type's row functions and Wave 2 enricher reach is declared on it. A detail enricher's result is judged for the findings it added only; a finding a cache file holds that its type no longer declares is dropped when the file loads (`dropUndeclaredFindings`, `core/cache/cache.go`).
- **Wave 1 door.** `aws.emitWave1` (`core/aws/wave1_rows.go`) judges every row a bound function returns, once, after the type is stamped. A fetcher only collects its findings (`addWave1Finding`, `withWave1`, `rebuiltWave1`); the door keeps each finding `catalog.Judge` allows and drops the supporting rows of one it withholds. A fetcher evaluates its predicates as independent checks and never decides applicability, so a resource with two defects shows two findings. `tests/unit/t2_kind_guards_test.go` fails on any other assignment.
- **Wave 2 door.** The runner (`keepApplicable`, `core/runtime/probes.go`) drops a finding an enricher raised on a handed row that `catalog.Judge` does not allow for the row's own type. A supporting row that exists on some kinds only is declared on its finding (`FindingDef.Rows`, by label); the door drops it on another kind, and drops a finding whose every row it dropped. An enricher asks `AppliesToRow` (through `rowAppliesAny`) before a per-row read, so no call is made and no "not inspected" mark is written for a kind that cannot have the defect.
- **Docs.** `cmd/catalogen` prints an "Applies to" column in a typed resource's findings table, computed from the declaration and `Kinds`.

A guard scans `core/aws` for a comparison, switch or `strings`/`slices` test of a classifier's AWS field, of a `Fields` key holding a kind, or of a distinctive kind value outside a classifier body. A second guard walks every type with a classifier over the demo bench: every declared kind has a demo row, and every kind-gated finding is absent on a row of an excluded kind and present on one of an included kind.

Age cut-offs (a secret or parameter value unchanged for a year, a role or credential unused for 90 days, an empty log group 90 days old, the 24-hour backup-job window) are a9s policy, not AWS facts: they live in one const block (`core/aws/thresholds.go`), and a phrase that states one takes the number through its `<N>` slot.

Resource types are installed once at startup via `aws.Install()` + `catalog.SetTypes(...)`, aggregating the per-category `core/aws/catalog_*.go` literals. Categories map to type definition files:

| File | Category |
|------|----------|
| `catalog_compute.go` | Compute (EC2, Lambda, EKS Clusters, ASG, Elastic Beanstalk, EBS) |
| `catalog_containers.go` | Containers (EKS Node Groups, ECS Clusters, ECS Services) |
| `catalog_networking.go` | Networking (VPC, Subnet, SG, ELB, TG, IGW, NAT, Route Tables, ACM, API Gateway, WAF) |
| `catalog_databases.go` | Databases & Storage (RDS, S3, Redis, OpenSearch, DynamoDB, Redshift, MSK, EFS, Kinesis) |
| `catalog_security.go` | Security & IAM (IAM Roles, Users, Policies, Groups, KMS) |
| `catalog_secrets.go` | Secrets & Config (Secrets Manager, SSM Parameter Store) |
| `catalog_monitoring.go` | Monitoring (CloudWatch Alarms, Log Groups, CloudTrail) |
| `catalog_messaging.go` | Messaging (SNS, SQS, EventBridge Rules, Step Functions) |
| `catalog_cicd.go` | CI/CD (CloudFormation, CodePipeline, CodeBuild, ECR) |
| `catalog_dns_cdn.go` | DNS & CDN (Route 53, CloudFront) |
| `catalog_data.go` | Data & Analytics (Athena, Glue) |
| `catalog_backup.go` | Backup (AWS Backup, SES) |

---

## Fetcher Patterns

All registered via `catalog.ResourceTypeDef` literals in `core/aws/catalog_*.go`, implemented in `core/aws/*.go`:

| Pattern | Signature | Use Case |
|---------|-----------|----------|
| **PaginatedFetcher** | `func(ctx, clients, token) (FetchResult, error)` | Top-level resource lists (EC2, S3, RDS, etc.) |
| **PaginatedChildFetcher** | `func(ctx, clients, parentCtx, token) (FetchResult, error)` | Child resource lists (S3 objects, role policies, ECS tasks) |
| **FilteredPaginatedFetcher** | `func(ctx, clients, filter, token) (FetchResult, error)` | Server-side filtered queries (CloudTrail events) |
| **RevealFetcher** | `func(ctx, clients, resourceID) (string, error)` | On-demand secret reveal (`x` key — Secrets Manager, SSM) |
| **DetailEnricher** | `func(ctx, clients, Resource) (Resource, error)` | On-demand detail enrichment (policy documents) |
| **IssueEnricherFunc** | `func(ctx, *ServiceClients, []Resource) (IssueEnricherResult, error)` | Wave 2 issue enrichment; `IssueEnricherResult` carries `TruncatedIDs` and per-resource `Findings` / `AttentionDetails` / `FieldUpdates` maps — no issue count and no cut flag; the badge count is derived by `runtime.IssueCount` |

Each fetcher takes `clients any` and type-asserts to `*aws.ServiceClients` internally. This allows tests to inject mocks.

**Throttling protection** (`core/aws/quota.go`, `core/aws/retry.go`): pacing keeps a9s's own calls inside the request quotas AWS documents, and retry answers the throttles that are left, because other programs use the same account's quotas.

Pacing has one owner, `quotaLimiter`. `RequestQuotas()` is the one table of quotas: a bucket is a rate per second, a burst, the operations that share it and the AWS page it comes from. The value is AWS's default, and `undocumentedBurst` (10) where the page gives no burst. A quota that differs by Region holds the documented values in `Regions`; `RequestQuota.In(region)` is the one reading of them, and a limiter is built for its set's Region. An operation can take from two buckets (API Gateway `GetResources`: its own and the account total). `OperationsWithoutQuota()` lists the called operations AWS publishes no account rate for; a guard test fails when an operation the code calls is in neither, or an entry names one it does not call. `CreateServiceClients` installs one limiter as SDK middleware on every client of the set, right after the Retry middleware, so every attempt, retries included, takes a place and is signed after its wait. A client set is one account and one Region, so a set `InRegion` builds has a limiter of its own. The limiter knows its own set's calls only: another browser session, another a9s process or any other tool on the account takes from the same AWS quota, and the retryer answers the throttles that causes. No call site names a quota. Calls marked `WithBackgroundCheck` wait behind all others; `probeEnrichmentRows` marks the background Wave 2 pass and nothing else is marked. A call whose place is not before its context's deadline is refused at once and not sent (`quotaRefusal`): the retryer does not retry it, `ErrClass` classes it `throttled`, and a Wave 2 row it leaves is marked `stopped at the time limit`, or stays at the inspection cap when the row's own on-demand check was refused, so the next open asks again. A paged log read (`newestLogEvents`, `fetchInvocationStreamLog`, `readInvocationLog`) that is refused or cut by its deadline after it read a page ends with the rows it has and a Load More position; `outOfTime` is the one test of that. A cancelled call gives its place back.

`ForEachParallel` (`core/aws/parallel.go`) is the one owner of the parallel limit. An item holds a place under it while it has a call out or computes, and every wait gives the place to the next item. There are two waits. `await` is the wait for work another item or caller does: a proof or an answer the read needs, a read made once for many (`passOnce`), an exposure setting. It ends when the work ends or when the waiter's own context does, with that error and no answer, and takes a place again before the item goes on, so a service with no published quota never has more calls out than the limit. The other is `quotaLimiter.admit`, the wait for a turn in the request quota: the item takes no place again, because the quota bounds its rate. A loop inside an item takes its places from the loop the item is in. Calls waiting for one quota go by the item they belong to (`callTurn`), so a pass finishes its first rows instead of reading a little of each.

`readEach` (`core/aws/parallel.go`) is the one owner of "one AWS call per item". A list fetcher, a related checker or a Wave 2 helper gives it the items and the read; it returns one answer per item, each with its own error, in the order of the items, so a parallel list shows the same rows in the same order on every load. An item the context stopped before its read has the context's error, so it is reported and never judged healthy. The caller decides what an answer means and gives the failures to `AggregateFailures`. When some items answered and others failed, the answers stand beside the error. The thin forms are `describeEach` (one describe per listed row, with the degraded row for a failure), `readPlaces` (one `relatedRead` per place) and `readRegions` (one read per Region). A panic in an item is raised again on the caller's goroutine after every item ended. Work that starts apart and shares one limit enters one `CallPlaces`: the enrichment, the row check and the related checkers of one open detail are items of `DetailOperation.Places`, its re-check passes included. A guard test (`TestTlist_`) fails on a loop that makes one call per item outside the owner; an exception is named there with its reason.

A background pass has `runtime.EnrichmentPassTimeout`: `EnrichmentCap` rows at 1 request a second, the slowest quota a pass spends once per row, plus 10 s. The web lane's per-task backstop is derived from it. An on-demand row check has 10 s.

Retry has one owner, the SDK retryer `newRetryer`. `NewAWSSessionContext` puts it on the session config (`config.WithRetryer`), so the credential clients the SDK builds while it loads (STS AssumeRole, SSO, web identity) use it, and `CreateServiceClients` sets it on every service client, including a client set `InRegion` builds for another Region. A throttle has one definition, `isThrottle`: an error code in the SDK's `retry.DefaultThrottleErrorCodes`, an HTTP 429, or a `quotaRefusal`. The retryer retries the ones AWS sent, together with what the SDK's standard retryer retries (5xx answers, transport failures), and `ErrClass` classes it `throttled`; the class table `awsCodeClass` holds no throttle codes. The attempt budget is `retryMaxAttempts` (5) and the wait between attempts is capped at `retryMaxBackoff` (1 s), so every attempt fits the shortest deadline a9s puts on a read (5 s). The client-side retry quota is off (`ratelimit.None`), so a burst of parallel throttles during a fan-out does not end retries early. When the caller's deadline is closer than the longest next wait, the retryer declines the retry (`deadlineRetryer`), and the read ends as the throttle it got, not as a timeout. A refusal (`AccessDenied`, `ValidationException`, and so on) is returned on the first attempt. Call sites call the SDK directly and never wrap a call in a retry of their own; a guard test fails on a per-call retry wrapper or on a timer wait inside a loop in production code. Tests shorten the backoff with `SetRetryMaxBackoffForTest`.

**Paging** (`core/aws/pager.go`): every paged read outside a list fetcher goes through `PageAll(ctx, maxPages, next)`, which returns `(items, complete, err)`: the items of every page read, `complete` false when it stopped at its cap with a token pending or failed, and on error the pages read before the failure. A read of one page on purpose goes through `firstPage`, and only for a request that names its one item, asks whether a page exists, or an API whose reference documents an order that puts the answer on the first page. A list fetcher hands its cursor back to the list view instead. EC2 describes by ID go through `fetchEC2ByIDs` (`core/aws/ec2_by_ids.go`): at most 1,000 IDs per call, and the IDs a NotFound error names are dropped and the batch asked again. Guard tests fail on a paged read outside these, a `firstPage` read of an API with no documented order, and an EC2 by-ID fetch outside the owner. `walkErr(complete, err)` is what a walk leaves open: the failed call, or the page cap. A verdict the pages already read decide is given; one they leave open carries that cause (`walkOf` gives both to a signal's judge). A guard fails on a caller that drops `complete` without a reason it names, and one on a related checker that leaves on a walk's error before it used the items read.

**Service clients** (`core/aws/client.go`): a session may hold a client set without a given service's client, so a `ServiceClients` field is nil until checked. `serviceClient(clients, pick)` is the one read of a client off a client set: it reports no client when the set or the field is nil. A guard fails on a call through a `ServiceClients` field that no function on the way to it checked, and another runs every related checker, Wave 2 enricher and detail enricher (child views' included, each given the detail-enrichment context the runtime builds) on every demo row with an empty client set and fails on a panic.

### Wave 2 Issue Enrichment Pipeline

Some resource types hide problems behind extra API calls (e.g., EC2 with impaired status checks, RDS with pending maintenance). Wave 2 enrichment discovers these hidden issues after Wave 1 probes complete.

This section documents the current Wave 2 implementation on `main`. The refactor plan in [`docs/historical/refactor/03-finding-model.md`](historical/refactor/03-finding-model.md) and [`docs/historical/refactor/04-catalog.md`](historical/refactor/04-catalog.md) replaces this registry-and-markdown-driven model with canonical findings and catalog-owned metadata.

**Architecture:**
- `core/aws/issue_enrichment.go` — Wave 2 shared types and helpers: the `IssueEnricher` struct, `IssueEnricherFunc` / `IssueEnricherResult` types, shared helpers, `EnrichmentCap` / `PerParentPageCap`. As of AS-795n, the package-init `IssueEnricherRegistry` map and `registerIssueEnricher` helper are gone — registrations now live on each `catalog.ResourceTypeDef` literal's `Wave2` field.
- `core/aws/wave2.go` — read API over the catalog: `Wave2EnricherFor(shortName) (IssueEnricher, bool)` and `AllWave2() []Wave2Entry`. Also exposes `SetWave2EnricherForTest` / `DeleteWave2EnricherForTest` for the test-override map used by `tests/unit/`.
- `core/aws/catalog_*.go` — per-category catalog literals. Each entry's `Wave2` field carries an `IssueEnricher{Signals:..., Priority:...}`, and `IssueEnricherFieldKeys` lists every `Fields` key the enricher writes via `IssueEnricherResult.FieldUpdates`. A key has one writer, so it is in `FieldKeys` (the fetcher's) or in `IssueEnricherFieldKeys`, never both (`TestT6Dev_FetcherAndEnricherFieldKeysAreDisjoint`).
- `core/runtime/probes.go` — `(*Core).BuildEnrichQueue()` (queue construction lives on `runtime.Core`) and `probeEnrichmentRows`, the one runner for the sweep and the on-demand row check. After the enricher answers, `writeDeclaredFields` gives every row it answered every `IssueEnricherFieldKeys` key, empty where the enricher set no value, so an answer without a value clears the one an earlier answer wrote. A row it answered is a row it was handed that is not in `IssueEnricherResult.Unreached`; `markUnreached` is the one writer of that set, through every mark (`markUninspected`) and through a signal that declares no codes past its cap or deadline, which marks nothing because none of the row's checks went unrun, so a row nobody reached keeps its column. `answeredNobody` is the one rule for an answer that errored and carries nothing; the runner writes no field for it and the sweep and the on-demand row check leave the rows and the badge as they stand. `IssueEnricherFieldKeys` is also what `carryWave2` keeps across a Wave-1 refresh. `tests/unit/t6_enrichment_guards_test.go` runs every enricher on its demo rows and fails on an undeclared write or a declared key missing from a judged row.
- `core/aws/issue_signals.go` — the signal framework (`runSignals`, `runSignalsOnDemand`) and `IssueEnricher.Run`, the one entry the runtime calls; see **Signals** below.
- `internal/tui/probe_adapter.go` — `(*Model).probeEnrichment()` — the TUI-side `tea.Cmd` wrapper that dispatches enrichers and emits `EnrichmentChecked` messages.

**Signals.** Every catalog enricher declares its Wave 2 reads as `IssueEnricher.Signals`, a list of `Signal[T]` (`core/aws/issue_enrichment.go`); the signals register the type and `IssueEnricher.Run` runs them; they are the registration's one executable representation, and a test override supplies signals too (`CannedSignalsForTest` wraps a canned result as one signal). An enricher with no signals runs nothing. A signal is one independent read and its verdict: `Name`, the `Codes` it can raise, the `Fields` keys it can write, `Applies` (the row filter, run before the cap, handed the pass's clients and sibling lists), `Free` (a kept row the read answers without a call, which the cap does not count), `Key` (one read per key, for a read many rows answer from), `Account` (one read for every row of the pass), `Batch` with `Account` (one call per `Batch` rows of a `Key`, for an API that names its items in the request: ECS clusters, services and tasks, CodeBuild builds, SQS dead-letter sources) or `Read` (one read per row), and `Judge`, which states the verdict for one row. The framework owns everything else:

- It filters, then caps each per-row, keyed or batched signal at `EnrichmentCap`, counting only the reads that cost a call: a `Free` row (logs groups no read trail names under an incomplete trail list, ddb tables without an ARN, backup coverage that needs no tag read) and, for a keyed signal without `Batch`, a row whose key a kept row already reads are not counted, so the cap counts distinct keys and every row on an answered key gets the answer (dbi engine versions, glue security configurations, transfer security policies, redshift parameter groups); a row past the cap is marked for that signal only. A row `Applies` drops is answered with nothing; a field two signals declare is left to the one that applies, and blanked only when every signal declaring it dropped the row.
- A keyed read runs once per key; its error is kept for the pass, so a refused shared read is one call and one failure, and every row with that key is marked.
- A read more than one signal, or more than one row, needs is `passOnce` under a key: it is made once in the pass, and a failing read's error reaches every caller after the first as already recorded, so each row it marks names the cause and the failure is counted once. Its answer must not depend on which caller comes first: a read for one row names the row in its key, and a read for the whole pass ranges over the pass's rows, never the caller's. A key read with two answer types panics. elb's attributes and listeners each feed two signals and the security policies one; cf's config feeds four; asg's launch configurations feed the public-address and user-data verdicts and the IMDSv1 verdict; msk's describe feeds the version verdict; redshift reads each parameter group once however many clusters use it; an s3 bucket's Region client is resolved once. A fact computed from the lists the pass already holds is `passFact`, which makes no call.
- A per-row read that finds the row's resource cannot be read at all returns `unreachable(err)` (`goneIfNotFound` for a not-found answer that can only mean the resource itself): the row's later reads in the pass are not made, each is marked with that one cause, and nothing more is recorded. A signal whose read can report that declares `Proves`; one that reports it undeclared is a fault (`TestTquotaDev_OnlyDeclaredReadsReportAResourceGone` runs every enricher on not-found answers). A row's proving reads go first, in declaration order, and its other per-row and keyed reads wait for them, so a proven-gone row has none of them made. A keyed read answers for many rows and never proves one. s3 declares a bucket gone or in another Region (`s3Unreachable`); kms (`GetKeyPolicy`), sns (`ListSubscriptionsByTopic`), ecr (`DescribeImages`), ddb (`DescribeContinuousBackups`, and the backup-coverage tag read of the table's own ARN), elb (`DescribeLoadBalancerAttributes`) and lambda (`GetFunction`) declare their resource gone. Declaration order is the finding order; it orders reads only among the proving ones. lambda's `GetFunction` proves the function, because the not-found of its policy read would read as "no policy".
- A signal whose read takes another signal's answer declares it in `Needs` and reads it through `needed`: cb's `BatchGetBuilds` takes the newest build id of each project, sqs's dead-letter verdict every queue's attributes, ecs-task's definition verdict the task as its describe reports it. The read starts when the reads it needs, of its own rows, have ended; a row they could not answer is marked with their cause, and the failure is recorded by the signal whose call failed. An answer taken without the declaration is a fault, a needed signal is declared before the one that needs it, and the on-demand row check runs a capped signal with those it needs. No read waits for another except by `Proves`, `Needs` or a shared read. A failing batch call marks and records every row it named.
- A signal that declares no codes fills a column and decides no finding, so it never marks a row: a row past the cap or the deadline, or whose call did not answer for any reason but a refusal, keeps its value; a refusal is recorded as a failure and blanks the column (logs `last_event_at`, role `last_used`, iam-user Risk, codeartifact Packages). The detail check of a row left at the cap reruns these signals beside the ones it marked, and their marks are none, so they never open the badge. A signal that is marked keeps its declared fields as they were, for every type: eb-rule's `target_count` and sns's `subs_count` keep the last value beside the mark. `TestT7bDev_EveryCatalogEnricherDeclaresItsSignals` fails on a catalog enricher with no signals and on a declaration that contradicts itself (`Batch` without `Account`, `Proves` with `Needs`).
- A row's findings are shown in the order the signals are declared, whatever order they were judged or folded in, since the list's Status cell names the first of the most severe and the detail lists them in order. `IssueEnricher.OrderFindings` is the one order: the runner applies it to a result and `foldWave2` to a row whose kept and new findings meet.
- The unit of work is one read: of a row, a key, a batch or the account. All of a pass's reads run in one loop, `EnrichmentParallelism` of them out at a time, so a slow read holds up only the reads that declare they need it. They start by their first row, its proving reads first, so the calls of one row's checks reach their different quotas together. The verdicts are judged once every read is in, the signals that write fields first. `judgedRow` is the one place that decides what a judge or an `Applies` sees: the row's fields, with the fields this pass wrote (an account signal's value, the blank of a signal that did not apply) and without the fields of a signal this pass could not answer. So lambda's dead-letter verdict, which holds only in some lifecycle states, is not given when `GetFunction` did not answer. A judge whose verdict needs a field `judgedRow` left out returns `fieldUnknown`, and the verdict carries the cause the signal that writes the field left the row at: its mark (the refused call, or the cap), or the bound a codeless writer stopped at. A field no signal left unanswered is the judge's slip, recorded as a fault, never a mark with no cause. The on-demand row check reruns every signal at the cap, so it reruns such a verdict with its writer and judges it on the field the writer read.
- An account read is not made when no row is eligible for it.
- It records each failure once, marks a row the deadline stopped, writes every declared field of a judged row (empty when the judge gave no value), and panics when a judge raises a code or writes a field its signal does not declare. In a test binary a panic in a read or a judge propagates; in the shipped binary it is recovered on the row's goroutine (and around an account read), the (row, signal) is marked `a9s fault in <signal>: …` and the fault is recorded as a failure.
- It marks each (row, signal) it could not answer with the cause: the refused call, the row cap (`stopped at the inspection cap`), the page limit of a walk a rerun would repeat, the row's own or an account walk no filter narrows to the row (`stopped at the page limit`), the fan-out limit of a finding that reads the referring items one at a time (`stopped at the fan-out limit`, sg usage and sqs dead-letter sources), the deadline, an incomplete list, or a `notInspected` cause a judge returns. The marks are `IssueEnricherResult.Marks`; `TruncatedIDs` is their one-mark-per-row projection (every distinct cause in declaration order, an incomplete list only when no other cause is). `Answered` names, for a marked row, the codes of every signal that did answer it.
- Opening a row's detail runs `runSignalsOnDemand` only for the signals at the row cap. A signal at the page limit or the fan-out limit would read the same pages or items again, so its detail says the posture is unknown and that opening it does not read further.
- A row check's answer is recorded per signal (`session.EnrichmentSignalAnswered`). A sweep already in flight reports those signals at the cap again; `keepSignalAnswers` drops those marks and keeps the check's codes, and folds the sweep's other signals as usual. A row check that left no mark is kept whole per row (`EnrichmentRowAnswered`).
- The sweep's type-wide detail patch is built from the folded rows, so an open detail of a row answered in part keeps the codes the fold kept, plus every finding the result reported.

The type's `IssueEnricherFieldKeys` is `signalFields(...)` of its signals. `TestT7b_EveryWave2TypeListsAreItsSignals` fails when a Wave 2 type declares no signals, when its signal codes differ from its catalog Wave 2 codes or a code has two owners; `TestT7b_EveryWave2TypeCallsNoSkeletonHelper` and `TestT7b_NoLegacyAdapterOrSkeletonCall` fail on a type file that caps, loops, locks or marks by hand.
- `core/runtime/handlers_availability.go` — `(*Core).startEnrichment()` (builds the queue, dispatches the initial window) and `(*Core).handleEnrichmentChecked()` (folds one Wave-2 result onto the type's cached rows, rebases the probe status on the Wave-1 availability baseline, recomputes the menu badge via `IssueCount`, and refills the next queued type).

**Flow:**

```text
Wave 1 probes complete
  → startEnrichment() builds queue from awsclient.AllWave2() ∩ observed RowStore types
  → dispatches the first enrichDispatchWindow (4) types; the rest stay queued in
    session.EnrichQueue and each EnrichmentChecked completion refills exactly one
    (the refill branch in handleEnrichmentChecked) — dispatch is windowed, never unbounded
  → EnrichmentChecked arrives
    → findings/FieldUpdates fold onto the type's cached rows (applyEnrichment + AmendRows).
      A sweep speaks only for the rows it was handed (`EnrichmentChecked.Handed`,
      the row store's rows at dispatch): a row appended while it ran keeps its
      findings and its mark (`runtime.SkipUnhanded`, used by the runtime fold
      and the controller's alike, and `foldSessionMarks` for the session's
      marks, which also drops the mark of a row the type no longer has), and
      the appended page dispatches a sweep handed that page's rows alone
      (`ProbeEnrichPayload`, built by `Core.sweepTask`). The web host never
      drops a sweep by task key; the executor alone admits a sweep, by its
      work (`Core.sweeps`): a sweep whose work (pair, enrichment epoch,
      type, whole or page, the handed rows with the fields a judge reads)
      is already running is not started again, so a list reopened mid-sweep
      over unchanged rows asks AWS about them once, a reload that changed a
      row's fields is swept again, and a page's sweep, which is other work,
      runs beside the whole one. A whole sweep of a newer enrichment epoch
      cancels the older sweeps of its type in the same pair, whose answers
      would be discarded as stale, so their waiting calls leave the request
      quota to it; a page's sweep cancels nothing. An older sweep that
      starts after a newer one of its type is not run. A slot is its type's,
      so the answer of the sweep that made another needless frees it. A
      result is folded only for the handed rows the store still holds as they were judged
      (`EnrichmentChecked.Judged`, `Core.withoutReplacedRows`), so an older
      sweep that finishes after a newer one never lands on rows a later
      load replaced. A partial load (an error beside the rows it delivered)
      dispatches its sweep too.
      A result replaces the Wave-2 state of the rows it answered for. A row it
      reports as uninspected (`TruncatedIDs`) takes every finding the result
      did prove for it and keeps its other Wave-2 findings; for a type that
      declares signals the fold is per signal: every code of a signal that
      answered the row (`Answered`) is replaced by the answer, so a finding
      that no longer holds clears while another read of the row failed, and
      the codes of an unanswered signal are kept as they were. Every id keeps
      its state when the probe came back empty-handed with an error. The menu
      badge counts the folded rows, never the result map.
      That decision is made once, in the runtime, and rides out on the
      `ListEnrichmentPatch` — `runtime.FoldWave2Answer` is the single fold both
      the stored rows and the rows on screen (`Controller.applyRowFindings`)
      go through, so a row that keeps its glyph in the file keeps it on the
      list, and neither surface re-decides which rows a result speaks for.
      The same set governs the on-screen carry across a later fetch
      (`applyResourcesLoaded`): a row the latest result answered for is
      re-folded from that result, and a row it did not answer for carries its
      previous Wave-2 findings onto the incoming row, since nothing has
      re-checked it and the re-fold has nothing to give it back
    → menu badge recomputed via IssueCount over the folded rows (a healed issue clears)
    → progress indicator updated
  → all done: save cache with enriched rows/findings (when caching enabled; the types the sweep actually answered for are named in `SaveCachePayload.Wave2Answered` and supersede their carried Wave-2 data, a type whose probe failed keeps what the file already knows);
    the RowStore retains the enriched rows for the session
```

**Registry**: Wave 2 capability is declared on each `catalog.ResourceTypeDef` literal's `Wave2` field (`IssueEnricher{Priority, Signals}`); a type with no Wave 2 signal simply omits the field — `Wave2EnricherFor` returns `ok=false` for it. Some types without a `Wave2` enricher still perform in-fetcher Wave 2 work — their fetchers already make per-resource Describe calls and populate health fields at fetch time (e.g., EKS `health_issues_count`, OpenSearch `cluster_health`; since v3.50.x this list-then-describe-each shape is the standard for new types whose pivots live on the describe response: mwaa `GetEnvironment` per environment, transfer `DescribeServer` per server, lt one `DescribeLaunchTemplateVersions("$Default")` per template). An enricher that sends again the per-row describe the list fetch made (sqs, athena, ecs, ecs-svc, ecs-task) passes `describedRow` in its signals' `Applies`, so a degraded row (`details denied` / `details unavailable`), whose finding already states that call failed, is never asked about again; a guard refuses each fetch call of every Wave-2 type and fails when a sweep repeats it. Other passes see degraded rows and mark them themselves (ddb marks one not inspected for DescribeTable). A row marked not inspected that the badge already counts never makes the badge a lower bound (`uncountedMarks`).

**Honest degradation (details denied)**: when the list API names a resource but the per-item describe fails (IAM denial, nil response), the row is KEPT — never dropped — through one shared implementation (`core/aws/degraded_resource.go`: `DetailsDeniedCode`/`DetailsDeniedFindingDef`/`DegradedDetailsDenied`). The row carries a `details denied` Warning finding; rich variants (transfer, lt) keep every list-borne field, name-only variants (mwaa, eks, ng, ddb, opensearch) keep the identity. Per-item failures aggregate into the E3 composite error alongside the partial rows (E5). Rows are kept only through `keepListed` / `describeEach`, which keep list order and drop a resource the service reports gone. A related pivot on a degraded row never answers a proven zero: `RunRelatedDef` routes every checker answer through `DegradedRowAnswer`, so a zero reads unknown and a found relation stands. Every new type with a describe step must adopt this contract — see the extension guide.

**Cache-scan enrichers (zero-API Wave 2)**: a second enricher shape derives findings by scanning a SIBLING type's already-loaded cache instead of calling AWS — `snapshot_cross_ref.go` (dbi-snap/dbc-snap/ebs-snap orphan and past-retention), `lt_issue_enrichment.go` (deprecated AMI via the ami cache), `vpcpeer_issue_enrichment.go` (missing/blackholed routes via the rtb cache), `sg_issue_enrichment.go` (unused group via the eni, lt and sg caches). Every list a finding reads is declared in its `Wave2.Reads`, and read through one reader: `completeList` (`core/aws/issue_enrichment.go`) returns the rows held and a check that is empty only when they are the whole list (`CachedList`, not truncated) and no row lost its details (`anyDegraded`: a row whose describe failed may be the one that refers to this row) — the rule `FetchRelatedTarget` applies to a pivot that matches on details, and `cachedTypedRows[T]`, the typed form for a pivot that asserts every row, is built on it. `completeIDList` is the form for a finding that matches a row by its ID or name, which a degraded row still carries. A finding that needs "none of type X refers to this row" marks the row not inspected under that check when X is partial or unread — never clean and never flagged. A relation AWS offers no reverse read of (an SNS subscription's redrive policy, an EventBridge target's dead-letter queue, a launch template's non-default versions) is read by `fanOutRefs`, one call per item up to the inspection cap; a refused or capped read is that check's mark. A declared read the session has not loaded is prefetched first page only and not stored, so on a list longer than a page the mark names the list to open. Guards (`TestT8_FindingsReadCachedListsThroughOneReader`, `TestT8Dev_FindingFilesReadListsThroughCompleteList`) fail on a `ResourceCache` index, or a raw cached-list read, outside the readers.

**Relations a finding shares with the related panel**: a finding that joins two resources calls the same relation function the pivot calls, in `core/aws/predicates.go`: `amiSnapshotIDs` (the snapshots an AMI is created from: the `ami` and `ebs-snap` pivots, the ebs-snap orphan and aged-automated findings), `snapshotsOfVolume` (the `ebs` → `ebs-snap` pivot, `ebs.no-snapshot`), `trailLogGroup` (the `trail` → `logs` pivot, `logs.missing-metric-filters`), `sqsDeadLetterSources` (the `sqs` → `sqs` pivot, `sqs.missing-dlq`), `ltSecurityGroupIDs` and `sgRuleGroupIDs` (the `lt` → `sg` and `sg` → `sg` pivots, `sg.unused`). What a backup selection is evaluated against is one function per type for the `backup` pivot and the coverage finding (`ebsBackupTargets`: the volume and each attached instance; `ddbBackupTarget`); `addBackupCoverage` takes a row's targets, and a plan covering any of them covers the row.

**Version support**: every "is this version still supported" finding reads `versionSupportIn` (`core/aws/version_support.go`) over AWS's own listing — eks `DescribeClusterVersions`, dbi `DescribeDBEngineVersions`, msk `ListKafkaVersions`. A version listed as ended raises the finding; a version the listing does not name, or a failed read, is not inspected and never raises it — the row carries the not-inspected mark on all three (`versionSupportIn` returns the cause — `versionUnlisted` reads `version not listed by AWS`, `versionUnread` names the read; a version past the page limit of eks's catalogue reads the page limit). Each verdict has one owner, its type's Wave 2 signal, which reads the listing once for the pass, raises the finding and, for eks, writes `version_support`; a verdict not inspected writes no field. No version cutoff is kept in a9s where AWS reports the status. Lambda runtimes are the one listing no API serves: `core/aws/lambda_runtimes.go` holds the dates of the AWS runtimes pages behind the same rule, and `make check-deps` compares it with both pages (a page that cannot be read, or a date cell that is neither a date nor "Not scheduled", exits 2).

**Priority order** (`(*Core).BuildEnrichQueue`): Batchable enrichers that make account-wide calls are dispatched first (e.g., RDS/DocDB maintenance, EC2 instance status). Per-resource enrichers (e.g., DynamoDB PITR, KMS rotation, S3 PAB) iterate over resource IDs/ARNs, capped at `EnrichmentCap` (50). The registry key for each enricher must match the `ShortName` Wave 1 uses when observing rows into the `RowStore` — a mismatch silently skips the enricher. Queue membership comes from the store: a type enriches if its entry was observed at all (`TypeRows.Gen != 0` — observed-empty types still enrich); `Partial`-only entries never enter the queue.

**Resource identity**: Enrichers receive the session `RowStore`'s retained rows for the type (seeded by Wave 1 probes with first-page resources — the role the deleted `session.ProbeResources` map used to play). Account-wide enrichers make a single API call covering all resources. Per-resource enrichers fan out to individual resources, capped at `EnrichmentCap` (50).

**Current contract on `main`**: [`docs/attention-signals.md`](attention-signals.md) is the hand-maintained human reference for Wave 1 (Color func) and Wave 2 (issue-enricher) assignments per resource type; it is no longer machine-parsed. The catalog is the source of truth: `tests/unit/architecture_conformance_test.go` (`TestConformance_EveryCatalogWave2ResolvesThroughAccessor`, `TestConformance_Wave2Registry_IsNonEmpty`) enforces Wave-1 `Color` / Wave-2 enricher completeness directly from catalog data.

**Demo mode**: Wave 2 runs in demo mode as it does on a live account, against the typed fakes. `--no-cache` still runs Wave 2 (it only disables disk persistence, not capabilities).

**Lifecycle**: the `RowStore` retains its rows for the whole session — there is no post-Wave-2 memory free, which is why a warm list open after the sweep seeds instantly — and is cleared only on profile/region switch (`Rotate()`). On a top-level resource list with a registered enricher, Ctrl+R bumps `Session.EnrichmentTypeGen[rt]`, clears `Session.EnrichmentRan[rt]`, and dispatches the list's fetch stamped with the new generation (`handleActionRefresh`, `core/app/actions_list.go`, which both renderers call) to rerun Wave 2 for that type. A list scoped to one resource refreshes its own rows and leaves the type's Wave 2 as it is. The main-menu Ctrl+R path invalidates Wave 2 for all types: it bumps `Session.EnrichmentGen` (the session-wide generation counter), resets `EnrichmentTypeGen` to an empty map, clears `EnrichmentRan` — then reloads the cache from disk. Wave 2 re-runs when the user next navigates to a resource list.

### Issue-Enrichment Visibility Subsystem

After Wave 2 issue enrichment runs, findings are surfaced in list and detail views.

**Types:** the canonical carrier is `domain.Finding` (`core/domain/finding.go`) — `Code` (stable `FindingCode`, never displayed), `Phrase` (short S4 cause), `Detail` (optional S5 operator sentence), `Severity` (`domain.Severity`), `Source` (`"wave1"` | `"wave2:<short>"`) — with supporting rows in `domain.AttentionDetail`.

**List view integration:**
- `ResourceListModel.SetEnrichmentState(issueCount int, truncated bool, findings map[string][]domain.Finding, details map[string]map[domain.FindingCode]domain.AttentionDetail)` — stores Wave 2 results; the TUI calls it when it opens a list, with the cached rows' findings, or with none on a cache miss (`internal/tui/runtime_adapter_navigate.go`).
- Findings reach the visible row through the S2/S4 surfaces: row **color** and the Status-cell **phrase** (with its `(+N)` multi-finding suffix) — both derived from the row's `Findings` slice by the shared controller (the phrase through `domain.StatusPhrase`, called by `ExtractCellValue` in `core/app/list_columns.go`) and consumed by both TUI and web. Row color is the worst severity across **all** findings (the color-findings-conformance rule, `tests/unit/qa_color_findings_conformance_test.go`), so any `!`/`~` finding colors the row off-green rather than annotating a green row; the `!`/`~` glyph is the per-entry marker inside the detail-view Attention section (S5), not a live list-row surface. There is no banner and no row-marker dot — those surfaces were removed with the S1–S5 visualization contract (`docs/attention-signals.md` §Visualization Surfaces).

**Detail view integration:**
- `Controller.ApplyDetailFinding(f *domain.Finding, ad *domain.AttentionDetail)` (`core/app/detail_state.go`) — sets (or, with `nil`, clears) the finding on the open detail; the unified Attention section is built from it by `buildAttentionSectionDetail` (`core/app/detail_body.go`).

**Stacked-view live-update pattern:**
- The runtime's `handleEnrichmentChecked` emits `PatchResourceList` and `PatchDetail` intents scoped to the affected type (`PatchDetail` with an empty `ResourceID` means "all open detail views of this type"). The adapter applies them to every matching view in the stack, not just the active one, so a user can navigate away to a detail view while Wave 2 runs and both the list (behind) and the detail receive the findings without requiring a re-open.

**Current-state ownership (Phase-05, AS-237)**: Session-scoped state lives exclusively in `session.Session`, owned by `runtime.Core` and accessed from `tui.Model` via `m.core.Session()`. The `tui.Model` struct holds only pure UI-shell state (view stack, input mode, flash, tab completion). Profile/region switches call `m.core.Session().Rotate()` which bumps every generation counter and rebuilds the maps — in-flight async messages tagged with the pre-switch gens are then rejected by the handlers' gen guards.

Representative fields on `session.Session` (`core/session/session.go`):
- `EnrichmentRan map[string]bool` — banner visibility signal; `true` only after Wave 2 completed for that type.
- `EnrichmentTypeGen map[string]domain.Gen` — per-type Wave 2 generation counter; bumped on Ctrl+R rerun to invalidate stale in-flight results.
- `EnrichmentTruncatedIDs map[string]map[string]string` — per-type record of the resource IDs the enricher could not inspect, each naming the check that did not answer: the failed API call (read off the SDK operation error by `checkOf`), the permission a call AWS refused the browsing role lacks (`iam:GetLoginProfile denied`: the action the AWS message names, else the operation), the cause an unusable answer stated, or the inspection cap. A row's mark is a set of causes: `joinCauses` is its one writer and `addCauses` its one reader, so `unread`, `projectMarks` and `NotInspectedSentence` name a cause once however many signals or reads of the row carry it. The detail Attention entry renders it as `not inspected: DescribeInstanceStatus`, so the operator is told which check failed and not only that one did. It is the ONLY store for that fact; `Controller.sessionWave2Locked` (`core/app/list_filter.go`) reads it for both rendered surfaces (the list Status cell reads `not inspected`, the detail Attention block gains a `Not inspected` entry), so the two can never disagree. The signal runner is the one place a signal's rows are trimmed to the cap, so the dropped rows land here instead of rendering as inspected-and-healthy; it first drops the rows the signal's `Applies` rejects (an email address for DKIM, a log group no trail delivers to for metric filters, an automated snapshot for public sharing), so the cap is spent only on rows it can answer for and an inapplicable row is never marked. A row whose read the Wave 2 deadline stopped before it started reads `stopped at the time limit`, and the context error is handed back. A refused read marks the (row, signal) and adds the failure `AggregateFailures` folds into the enricher's error; the row's other signals answer as usual. `skipCause` decides the errors that name no refused call: a walk stopped at `PerParentPageCap`, or an account walk whose on-demand rerun would read the same pages (backup jobs), returns `errPageCap`, which reads `stopped at the page limit` and records no failure; an `UnusableAnswerErr` names the call and the field it came back without; a resource that went away is uninspected and no failure. An account walk that a refused page ended names that call on the rows it never reached; one that ran out of page budget returns `errWalkCap`, which reads `stopped at the inspection cap`, since its unread rows are answered on demand. Saved per row (`cache.Row.Uninspected`) by the sweep's own save and read back on replay, so the mark outlives a restart; a row left at the inspection cap gets its checks on demand when its detail opens (`KindEnrichRow`). The Attention entry's sentence is the cause's own (`awsclient.NotInspectedSentence`, beside the cause constants): what was not read and the next step, never the cause text again; a cause a function builds (an incomplete sibling list, an ECR scan status, an unusable answer, a fault) has its family's sentence, recognised by the form its one producer writes; a denied cause, which `skipCause` writes for every error `IsAccessDenied` reports, has the one sentence that names the permission and says to grant it to the role a9s browses with, then press Ctrl+R on the list; an operation name, which `checkOf` returns for any other error of that call, has the one sentence that names the call and claims no refusal. A literal cause that is no operation name, or a cause no family recognises, fails the package's guard (`TestT12Backlog_EveryEmittedCauseHasASentence`). A type no Wave 2 pass answers for (the `ecs_tasks` child) carries a mark its fetch could not decide in `catalog.UninspectedField`, and `HandleResourcesLoaded` folds it into this set. A row that would read healthy is painted in `domain.NotInspectedSeverity`, the severity of a Wave 1 policy that does not parse, so the two not-inspected states look the same; it stays out of the issue count.
- `EnrichmentMarks map[string]map[string]map[string][]string` — the causes of each per-(row, signal) mark of a type that declares signals (`IssueEnricherResult.Marks`), a list until `projectMarks` joins them for the operator, set and cleared with `EnrichmentTruncatedIDs`. The detail open runs `KindEnrichRow` when any signal of the row stopped at the cap, whatever its other marks; `runSignalsOnDemand` runs those signals alone for that row (an account read asks about that row alone, ec2 by `InstanceIds`), returns the row's merged marks and the codes it answered, and the row store folds only those codes.
- `ConnectGen`, `EnrichmentGen`, `AvailabilityGen`, `DetailOpGen` — per-purpose session-wide generation counters; guard stale in-flight async results. `DetailOpGen` doubles as the `DetailOperation` ID source: the detail view's entire open/refresh lifecycle (enrichment + related checks) runs under one operation identity rather than separate counters. **All four are seeded at 1, never 0** — see "Why generation counters?" for why the seed is load-bearing rather than cosmetic.
- `RowStore *session.RowStore` — the single session-scoped per-type row store (see Caching Layers); `RelatedCache` — the related-check LRU. Both cleared on `Rotate()`.
- Sparse related-panel lazy adds — a checker emits IDs outside the top-level fetcher's scope filter (e.g. AWS-managed KMS key, public AMI, IAM `AdministratorAccess`) — land as `Partial` `RowStore` entries via `ObservePartial`. `handleRelatedNavigate` reads one store entry per type (full-beats-partial is a flag on the entry, not a two-map merge), and partial-only entries are visible to related checkers — that is their purpose — but NEVER eligible for the main-menu top-level list, the enrich queue, navigation seeds, or disk saves.

**Wave 2 findings (where they live):** PR-03a-fold deleted the parallel `EnrichmentFindings map[string]map[string]resource.EnrichmentFinding` map from `session.Session`. Wave 2 findings are now written onto each cached `resource.Resource.Findings` slice (with `Source` prefix `wave2:`) and `r.AttentionDetails`, via `Core.applyEnrichment` in `core/runtime/helpers.go`, which folds them into the `RowStore` through `Core.AmendRows`' copy-on-write mutation — findings and field updates apply exactly once, at the store. Readers such as `runtime.IssueCount` and `runtime.IsIssueRow` (`core/runtime/issue_class.go`) read the cached rows. The runtime's view-ready snapshot surface (`runtime.RuntimeState.EnrichmentFindings`, `core/runtime/state.go`) and the `PatchDetail.EnrichmentFindings` intent payload (`core/runtime/intent.go`) carry per-resource findings out to adapters, but neither replaces the cached-row authority — they are derived from it.

### Policy Evaluation

`core/iampolicy` is the one evaluator for resource and trust policies (`Evaluate`) and VPC endpoint policies (`EvaluateEndpoint`). A `Principal: "*"` (or `NotPrincipal`) Allow is public unless a positive condition scopes the caller to **fixed values**, the rule the S3 and EFS "meaning of public" pages state:

- A key is in a table only when an AWS page states that a condition on it makes a `Principal: "*"` grant non-public (`restrictiveKeys`; `endpointRestrictiveKeys` adds the resource-side keys). A trust policy reads the resource table: no AWS page counts `sts:ExternalId` as scoping a wildcard principal, since any caller that knows the value can present it. `aws:username`, `aws:PrincipalIsAWSService` and `sts:ExternalId` are not in any table. Each row carries its AWS citation and the test its value must pass; `RestrictingKeys()` is a view of the same rows.
- `Exposure.PublicConditions` and `Exposure.PublicDenyConditions` list the conditions of the public grants and of the conditional Denies that overlap them without closing them: one item per statement, its entries joined by `and`. The owner (below) renders them as the `Condition` and `Deny when` rows, items separated by `;`, so a grant open to every AWS service, to whoever presents an external ID or to whoever calls over TLS says so.

**The declaration.** A type whose row reads an attached policy declares it on its catalog literal as `Policy: &catalog.PolicyDecl{…}`: the document kind (resource or endpoint), the noun and subject of the wording, the public and cross codes, the public severity, the Wave 1 `Unread` code, the wave, and `Required`. `Required` is set only where the AWS API reference says a successful read always carries a document (a KMS key always has a key policy; ECR, EFS, Lambda, DynamoDB and CodeArtifact answer a missing policy with an error). `core/aws/catalog_policy.go` turns each declaration into the type's policy `FindingDef`s from one template: "<noun> policy open to anyone", "<noun> policy grants another account" and "<noun> policy not inspected", and a detail sentence that states the grant "depending on the actions allowed". Only secrets, ddb, kms, sqs, sns, lambda, ecr, efs and codeartifact declare a cross code; only opensearch, role and vpce declare `Unread`.

**The owner in `core/aws`.** `core/aws/policy_findings.go` is the only caller of `iampolicy.Parse`, `Evaluate` and `EvaluateEndpoint` in `core/aws`, and the only file that reads an `Exposure` field or a parsed statement (a source-scan guard enforces both). `readPolicy(short, document, ownAccount, resourceARN)` reads the type's declaration and returns one `policyReading`, which decides for every type:

1. An empty or `null` document is no policy and raises nothing, unless the declaration is `Required`: then the row is not inspected (`CheckPolicyMissing`).
2. A document that does not parse is never clean. A Wave 2 row is marked not inspected (`CheckPolicyUnreadable`, no failed call, the issue count a lower bound); a Wave 1 row, which has no not-inspected mark, carries the type's declared `Unread` finding ("<noun> policy not inspected", a warning, built from the same template), the finding that needs the verdict is not raised, and the role Trust column reads `unknown`.
3. The own account is the session's, or the one the resource ARN names when STS has not answered (`ownAccountOf`, also used by the related panel). When neither names it and the policy names an account, the row is marked `CheckOwnAccountUnknown`.
4. `raise` (or `raiseIn`, which applies each code through `catalog.Applies` for the row's lifecycle state): a grant to anyone raises the public code, else a grant that admits another AWS account raises the cross code with one `Accounts` row. The evaluator decides which accounts a grant admits: an `AWS` principal names its account, and a `"*"` or service-principal grant admits the account a positive condition on a restricting key names (`aws:PrincipalAccount`, `aws:SourceAccount`, `aws:SourceOwner`, the account of a fixed `aws:SourceArn` or `aws:PrincipalArn`). An organization condition names no account. A type whose finding reads only "is the policy public" (opensearch) reads `public()` and keeps its own rows; apigw asks it per method through `publicFor`.
5. `detail()` is the one set of rows of a public grant: `Principal`, `Actions`, `Condition`, `Deny when`, all in the tier of the public code's severity. A `NotAction` grant has no `Actions` row. A policy that is not attached to a resource (an identity policy, the principals the related panel resolves) is parsed through `parsePolicy` in the same file.
- **Layers beyond the resource policy.** A verdict combines every layer AWS combines, each layer through one owner: the lambda join (`lambdaExposure`) reads the policy's URL grants through `functionURLGrants()` and withdraws a verdict a URL read decides through `publicOnlyIf`, so URL grants are the URL finding when a `NONE` URL they open exists and nothing when no URL does; `functionURLGrant.opens` is the one rule for which grants open a URL (both `lambda:InvokeFunctionUrl` and `lambda:InvokeFunction` for a URL created from October 2025, the URL action for an older one, undecided with one grant and no creation time), for the function's URL and every alias's. The API Gateway verdict reads each method's or route's `AuthorizationType`, never the authorizer count; for a REST API the methods are those each stage's deployments serve (its own and its canary's, `GetDeployment` with the `apisummary` embed), and the resource policy is read for each open method through `publicFor`, which narrows the document to the requests the method serves (`iampolicy.Document.Request`, the method as a pattern: `ANY` and path parameters read as `*`) before `Evaluate`; an HTTP API's routes are those each stage serves (an auto-deploy stage the current routes, any other its exported stage). The OpenSearch public predicate reads `AdvancedSecurityOptions`. A bucket another account owns is public to a trail only when the owner's account block, which a9s cannot read, could not close it: `s3PublicRead.public(foreign)` decides only "not public" there.
- A Deny applies only to the resources it names. `denied` is the one owner: a Deny takes an action from a grant only when its `Resource` patterns contain every resource the grant names (a `NotResource` Deny only when none of its entries overlaps them; a grant with `NotResource` or no `Resource` element is read as every resource). A Deny on part of the grant's resources leaves the rest public and is listed in `Deny when`. Resources compare case-sensitively and actions do not, through the one matcher's case mode.
- Denies are read per caller class (`callerClasses`): AWS service principals and everyone else, split by `aws:PrincipalIsAWSService`. An entry on that key confines a Deny to one class (`BoolIfExists … false` reaches every caller that is not a service, plain `Bool … false` misses anonymous callers; `Bool … true` reaches the services). A grant is fenced only when every class is fenced by the Denies that apply to it. In the service class a `Null aws:SourceAccount false`-style entry on a source key fences, as AWS's `RCPEnforceConfusedDeputyProtection` example states. So the single data-perimeter Deny that spares all services stays public and shows in `Deny when`, and the AWS two-statement perimeter (identity perimeter plus the confused-deputy Deny) fences the grant.
- A value is fixed when it has no `*`, no `?` and no policy variable (`${…}`). Two rows accept one documented wildcard on top: an organization-path row accepts one trailing `*` below a fixed `o-…` ID (`o-…/*`, `…/ou-*`), and the `aws:userid` row accepts one role ID followed by `:*` (every session of that role). The Bool row `elasticfilesystem:AccessedViaMountTarget` scopes only at `true`.
- `aws:SourceIp` scopes only under `IpAddress`, with a range of at least /8 (IPv4) or /32 (IPv6), as S3 counts broader ranges public. `OpenCIDR` (prefix length 0, whatever the base) shares that range parser and is what `core/aws` `CIDROpenToEveryone` calls.
- The confused-deputy check (`HasServicePrincipalWithoutSourceScope`) reads its own table, `sourceScopeKeys` (`aws:SourceAccount`, `aws:SourceArn`, `aws:SourceOrgID`, `aws:SourceOrgPaths`): an ARN that carries an account scopes when that account is a fixed 12-digit ID, whatever its resource; any other value must pass the same fixed-value test.

### Account and Region exposure settings

Some exposure verdicts depend on a setting of the whole account or Region that AWS applies on top of the resource's own configuration. `core/aws/exposure_settings.go` is the one reader of each, and a source-scan guard fails when a function in another file of `core/aws` reads one:

| Setting | Read | Verdicts |
|---|---|---|
| S3 account public access block | S3 Control `GetPublicAccessBlock` (keyed by the caller's account) | `s3.public`, `s3.public-access-block-incomplete`, the s3 Status cell, `trail.log-bucket-public` — each flag of the effective block is the bucket's OR the account's, for a bucket the account owns (on its `ListBuckets` list) |
| Snapshot block public access | `GetSnapshotBlockPublicAccessState` | `ebs-snap.public` (none under `block-all-sharing`) |
| VPC block public access | `DescribeVpcBlockPublicAccessOptions`, then `DescribeVpcBlockPublicAccessExclusions` when the mode blocks | `ec2.internet-exposed`, `ec2.internet-exposed-all` |
| EBS encryption by default | `GetEbsEncryptionByDefault` | `lt.warn.unencrypted` |

Each value is read lazily, the first time a row needs it, and once per account or Region: the `ExposureSettingsStore` on the session's client set holds it (`readSetting`), concurrent callers of one key wait for the first, and `Rotate()` and a refresh of a type that reads it replace the store. The caller's account ID (`accountIDFromClients`) follows the same rule: a read the context cut off is not kept. A refused read is kept too, so every row that needed the setting is marked not inspected with the same cause and no finding is raised or cleared from an unread setting; a throttled, failed-in-transit or server-faulted call and a read the context cut off are not kept, so the next reader asks again (`settingKept`). A task definition revision is read through the same store (`ecsTaskDefinitionOf`), by the ecs-task list join, its Wave 2 pass and the service task list alike. An EC2 client without one of its calls reads the AWS default (off, unblocked); a missing S3 Control client is a failed read.

---

## View Types

All in `internal/tui/views/`:

| View | File(s) | Purpose |
|------|---------|---------|
| **MainMenuModel** | `mainmenu.go` | Category-grouped resource list with availability badges, issue count badges (`issues:N`), ctrl+z quad-state filter, enrichment progress indicator |
| **ResourceListModel** | `resourcelist.go` | Paginated table with filter, sort, child drill-down; owns its ctrl+z attention-only toggle; tracks `issueCount` for the frame-title `!N` issue suffix (`s3(50+) !5`; `!N+` when truncated, `!0+` included; omitted for an exact zero or in ctrl+z attention-only mode) and menu sync-back |
| **DetailModel** | `detail.go`, `detail_fields.go`, `detail_helpers.go` | Two-column: field list (left) + related panel (right) |
| **TextModel** | `yaml.go`, `json.go` | The one text screen renderer for YAML, JSON and the `!` error log: `RenderText` draws the controller's `TextBody` (lines, notice, wrap, scroll, search). `TextLines` seeds a YAML or JSON screen with core's lines in syntax colour (`colorizeYAML`, `colorizeJSON`). No text model holds a resource; `tests/unit/t9b_dev_text_route_guard_test.go` fails on one that does |
| **RevealModel** | `reveal.go` | Displays revealed secret/parameter value |
| **HelpModel** | `help.go` | Context-sensitive key binding reference |
| **SelectorModel** | `selector.go` | Generic list picker (profile, region, theme selection) |
| **IdentityModel** | `identity.go` | Shows `sts:GetCallerIdentity` result |

Views are concrete models with no shared interface: each returns its own concrete type from its update method, and the root model's dispatch (`updateActiveRS`) type-switches on the active renderer state to route and write back.

Cross-view behaviors that older revisions expressed as per-view capability interfaces now live in the renderer-agnostic snapshot, so the TUI and web renderers consume one truth:

| Behavior | Source of truth |
|----------|-----------------|
| Filter / search state | `ViewState` body fields (`ListBody.Filter`, `DetailBody.Search`, `TextBody.Search`, …) populated by the controller |
| Search match set | `app.TextSearchMatches` (`core/app/text.go`), computed once per (content, query) pair and memoised on `TextState` — a document is the most expensive thing a keypress can rescan, and moving the highlight changes neither. It is published on `TextBody.SearchMatches` as BYTE offsets into the painted line with its styling stripped: a display column cannot name a position, because a combining mark occupies none and shares its column with the letter it sits on. The walk is case-insensitive by regexp over the painted bytes rather than over a lowercased copy, whose length differs from what it folds ("İ"). The terminal paints those offsets directly (`SearchModel.setMatches`) and computes no match set of its own. |
| Detail frame title | `DetailBody.FrameTitle`, composed once in the body build by `resource.DetailFrameTitle` from the identifier's and the name's displayed forms. Both lanes paint that string: two builders for one title is two answers, and the operator sees whichever lane painted last — which is how the identifier lane's gate came to have a site nobody had looked at. |
| Layout widths | The body build. `DetailBody.KeyWidth` (`app.DetailKeyWidth`) is the detail key column: the widest key plus its colon, raised to a floor of 22 and then capped at two fifths of the viewport the body was built for — the cap is applied last and wins, so a viewport under 55 columns yields less than the floor; `ListBody.Columns[StatusCol].Width` is widened to the widest status cell by `widenStatusColumn` (`core/app/list_body.go`), because the status phrase is written per row by an enricher after the type declared its column. Both are measured in terminal columns with `domain.Width`, which is also what the painter's `text.Width`/`PadOrTrunc` call underneath — one measure, and it lives in `core` because `core` may depend on no renderer (`make verify-renderer-free`; `charmbracelet/x/ansi` is the measurement library that stack uses, not a rendering one). Renderers read them; a renderer that decided a width of its own would lay the same body out differently from the web lane, which has no renderer to ask. The terminal hands the controller the effective pane width on every resize (`propagateSize` calls `views.DetailContentWidth`, the one statement of the split between the field list and the related panel), so the next body is built for the pane on screen instead of the one before the resize. |
| Footer key hints | `core/app` footer builders (`buildListFooterHints`, `MenuFooterHintsFor`, `CostsFooterHintsFor`) via `ViewState.Footer` |
| YAML / JSON text (`y`, `J`) | `app.ResourceTextLines` (`core/app/navigate.go`): one YAML builder (`RawStruct` through `fieldpath.ToSafeValue`, else `Fields`) and one JSON builder (`encoding/json` of the same source). Both lanes show these lines; the TUI only colours them (`views.TextLines`, `views.ColourText`) when it seeds and when it regenerates the text state, and one `views.TextModel` renders both. `ToSafeValue` is the one value conversion: a number stays a number, a bool a bool, a string a string (YAML quotes `"16"`), a time is RFC 3339 at full precision. It keeps every `false` and `0`, because the SDK cannot tell a stated zero from an omitted one and JSON shows it; it drops nil pointers, empty strings, empty collections and the zero time, so YAML names the fields JSON shows with a value; nested detail rows start from the same conversion (see above). Copy is `app.ResourceText`, the screen's lines joined. A row with no data shows `TextBody.Notice` ("No YAML data available") and copies nothing. `tests/unit/t9b_text_views_test.go` fails on a second marshal site. |
| Copy content (`c`) | `Controller.CopyContent()` (`core/app/copy.go`) — one resolution for list/detail/text/identity, exposed as `ViewState.CopyText`/`CopyLabel`; the TUI's `handleCopy` delegates to it, the web client reads the rendered `data-copy-*` attributes. Only the reveal screen's copy stays adapter-local (the controller has no reveal screen). |
| Console link (`o`/`O`) | `Controller.ConsoleTarget()` (`core/app/snapshot.go`) — one target resolution for list (incl. child lists), detail, and a focused single-target related row (full cached row via `Core.AnyLaneResourceByID`, then `StubCreator`, then bare ID); URL built by `consolelink.Resolve` + `Valid` guard, exposed as `ViewState.ConsoleURL`/`IsDemo`. An RDS-API row (instance, cluster, their snapshots, instance events) gets its console from `consolelink.RDSFamily`, which picks RDS, DocumentDB or Neptune from the engine. A child row carries the parent context its drill declares (`ChildViewDef.ContextKeys`): `childFetcherWithClients` (`core/aws/client.go`), which every child `ChildFetcher` is built with, sets the resolved context on every returned row as `Resource.Parent`, so a child console link reads a parent fact (dbi_events reads the instance `engine`) from its own row; `Fields` stays what the fetcher wrote. `tests/unit/t9b_dev_child_console_context_test.go` fails when a child `ConsoleURL` reads a `Fields` key outside its `FieldKeys` or a `Parent` key a drill into it does not declare. The TUI's `handleOpenConsole` delegates to it and execs the opener ($BROWSER argv-split, then per-GOOS, never a shell); the web client reads `data-console-url`/`data-is-demo` and calls `window.open`/clipboard in its keydown handler — the server never execs. |

### Issue Counting & Attention Filter

The main menu shows `issues:N` badges per resource type, counting resources in warning/error states. The ctrl+z key filters the menu to show only types with issues.

**One issue predicate.** `runtime.IsIssueRow(td, r)` (`core/runtime/issue_class.go`) is the only answer to "is this row an issue": a Wave-1 signal (an issue colour, or a Wave-1 finding at warning or broken) counts; a Wave-2 finding counts only at `!` severity, so a row whose only signal is a Wave-2 `~` finding is not an issue. `runtime.IssueCount(td, rows)` counts those rows, and the list's issues-only filter (ctrl+z) keeps exactly them, so the filtered count is the issue count. `runtime.ShowsIssueBadge(td)` is the only reader of `ExcludeFromIssueBadge`: the menu badge and the list title ask it whether to draw the number; the count itself and the list's issues-only filter treat every type alike, and the issues-only menu follows the badge. The same file reads the catalog's Wave-2 `!` severity for the lower bound (`raisesWave2Issue`). `tests/unit/t6_enrichment_guards_test.go` fails on any other function that decides from a colour whether a row is an issue, and `tests/unit/t6_dev_guards_test.go` on any read of `SevWarn`/`SevBroken` or of `ExcludeFromIssueBadge` outside the owner, except where it only draws.

**One badge source.** `Core.issueBadge(canon)` derives a type's badge from the rows the row store holds and their marks: `IssueCount` over the rows, `issueLowerBound` over the page truncation and `uncountedMarks`. A mark opens the lower bound only when its unread signals can raise a `!` code: `warnOnlyMark` decides it, in the sweep and the on-demand row check alike, from the row's per-signal marks as they stand: the codes the marked signals own (`IssueEnricher.MarkedCodes`) must hold no `!` code. A mark with no per-signal marks, such as a cap, may hide anything. The session keeps the decision in `EnrichmentWarnOnlyMarks` and the type file on the row (`cache.Row.UninspectedWarnOnly`), so the badge after a restart agrees with the live one. The Wave-1 probe (after the Wave-2 carry), the demo prefetch, the sweep's answer and the on-demand row check all emit the menu badge from it, so a menu refresh leaves the badge the Wave-2 answer left. On the app side `MenuState.IssueTruncated` is the one store of the lower bound: the menu entry and the list title (`listIssueBadge`) both read it.

**Row Coloring:**
- `resource.Color` enum: `ColorHealthy` (green), `ColorWarning` (yellow), `ColorBroken` (red), `ColorDim` (grey).
- `(Color).IsIssue() bool` — returns true for `ColorWarning` and `ColorBroken`. Counting and filtering read it only through `IsIssueRow`; the row tint, the Status cell and the detail Attention block read it to draw.
- `ResourceTypeDef.Color func(Resource) Color` — per-type classification function. Classifiers resolve findings-first via `colorFromAnyFinding` (worst finding severity wins, wave1 or wave2-merged); the raw-field branches that remain are fallbacks for rows without findings (e.g., ad-hoc test doubles, states whose finding is still being emitted upstream). The conformance gate (`qa_color_findings_conformance_test.go`) pins color == findings-derived across the demo bench with an empty allowlist. REQUIRED for all registered types.
- `ResourceTypeDef.ResolveColor(r domain.Resource) domain.Color` (`core/catalog/types.go`) — dispatcher: calls `d.Color(r)` when non-nil, falls back to `colorFallback(r.Fields["status"])` for ad-hoc test doubles that omit `Color`.
- `colorFallback(status string) domain.Color` (`core/catalog`) — status-string fallback covering common AWS vocabulary; used only when `Color` is nil (test doubles).
- `styles.ColorStyle(c domain.Color) lipgloss.Style` — maps `domain.Color` to a palette foreground style for row rendering.

**`TierColorStyle`** (`styles.TierColorStyle(tier string) lipgloss.Style`): Maps detail-view tier strings to palette foreground styles. Tiers: `"ok"`, `"!"` (broken), `"~"` (warning/scheduled), `"impaired"`, `"initializing"`, `"ct-danger"`, `"ct-attention"`, `"ct-info"`.

**`IdentityKey` and `IdentityColumnIndex`**: The enrichment row-marker dot is placed in the "identity column" — the column that most clearly names the resource. `ResourceTypeDef.IdentityKey` pins the column by key. When empty, `app.IdentityColumnIndex(cols, td)` (`core/app/list_columns.go`) applies a 4-step cascade:
1. `td.IdentityKey` matches a column's `Key`
2. column `Key == "name"`
3. column `Title` equals `"Name"` (case-insensitive) or equals `td.Name`
4. fall back to column index 0

A column's field path is never consulted: a path that merely contains `Name` names a field of something else, and only the identity column may fall back to the row's own `Name` when its cell resolves to nothing (`ExtractCellValue`).

**`CellDecorators` and `lookupListDecorator`**: `ResourceTypeDef.CellDecorators` is a `map[string]func(Resource, string) string` that transforms a cell's display value before render. `lookupListDecorator(decs, col, lifecycleKey)` (`core/app/list_columns.go`) resolves the right decorator via a fallback chain: column `Key` → column `Path` → `Path`'s final segment (lowercased) → column `Title` (lowercased) → for a status column only, the type's lifecycle key → `"state"`. No built-in type registers one: a lifecycle column reads from Findings only, and a healthy row is blank. A parent that reports its newest child item (cb's newest build, a Glue job's and a state machine's newest run) carries a finding for every item class that is not normal (`setLatestItem`, `latestItem` in `core/aws/lifecycle.go`): failed, in flight, ended by hand, unrecognised. Its phrase is the item's own Status phrase and its severity the class's, so the parent reads and colours like the item through the one finding rule.

**Issue counting flow**:
1. Wave 1 probes (or `Core.DemoPrefetchCounts` in no-cache mode) count the first page's rows with `IssueCount`
2. Counts reach the menu through the `runtime.PatchMenu` intent, rendered as `issues:N` badges
3. Wave 2 enrichment folds findings onto the cached rows, then `IssueCount` recomputes the badge from the folded rows and emits `PatchMenu` — a recount, not an only-increase merge, so a healed issue clears
4. The list-count → menu-badge sync runs at the controller level (`core/app/handle.go`, `handleResourcesLoadedEvent`/`syncExactTotalToMenu`) on every `ResourcesLoaded` for a top-level list, so both the TUI and web renderers get it as soon as a fetch or load-more result lands
5. The availability count itself has one rule and one writer function, `applyAvailabilityObservation` (`core/app/menu.go`), called by both the list-open lane and the probe lane (`PatchMenuAvailability`): an untruncated observation always wins and clears the lower-bound marker; a truncated one wins only when nothing is known, when the stored count is itself truncated, or when it reports at least as many. Two lanes with two rules is what let a canonical list of 5 rows sit under a badge of 200 and queue that 200 to the availability cache writer
6. A count is a lower bound when more pages follow or when the fetch could not list some of its rows: `PaginationMeta.RowsMissing`, set by `parentChildWalk` at every exit when a parent's child list was refused (node groups, ecs services and tasks) and kept by the row store across appended pages until a non-appended load, is read through `PaginationMeta.LowerBound` by both probe lanes (`ProbeAvailabilityResult.RowsMissing` and `AvailabilityChecked.RowsMissing` carry it apart from `Truncated`, which means only that a next page exists) and lands on the list as `ListState.RowsMissing`. It adds the `+`, makes the population unconfirmed, and offers no load-more. Every question about a count or a list being whole reads `LowerBound`; `IsTruncated` is read only by the load-more and continuation decisions, and `TestT7aDev_CompletenessIsReadThroughLowerBound` fails on any other reader. A related drill into a truncated entry with no `NextToken` fetches the list whole, since a fetch-more with no token would read the first page again. The menu entry (`MenuEntry.CountText`, both hosts) and the list title format the count with `resource.FormatTruncated`, the formatter the issue badge uses

**`ExcludeFromIssueBadge`**: When set on a `ResourceTypeDef`, the menu badge and the list title draw no issue number (`runtime.ShowsIssueBadge`). The rows are colored, counted and kept by the list's ctrl+z like any type's. The issues-only menu does not list the type, because it lists only types whose badge has text. Used by ct-events where severity is event-level, not resource-health.

**Tri-state visibility** under ctrl+z on the main menu. Per [`docs/attention-signals.md`](attention-signals.md), every registered resource type has at least a Wave 1 or Wave 2 signal, so there is no "always healthy" escape hatch — a zero issue count is only "CONFIRMED zero" when the probe was not truncated.

| State | Condition | Badge | Visible under ctrl+z? |
|-------|-----------|-------|----------------------|
| Unknown | Not yet probed | None | Yes (prevent cold-start empty menu) |
| Confirmed zero | `issues == 0` AND `!truncated` | None | No — probe completed and saw no issues |
| Truncated zero | `issues == 0` AND `truncated == true` | `issues:0+` | Yes — lower bound; rows went uninspected, so the type needs attention although its issues-only list is empty |
| Nonzero | `issues > 0` | `issues:N` (or `issues:N+` when truncated) | Yes |

`ExcludeFromIssueBadge` types (e.g. ct-events) draw no badge, so the issues-only menu does not list them.

The rule the table encodes, stated once in `menuIsVisibleUnderIssueFilter` (`core/app/menu.go`): the issues-only menu lists exactly the types whose badge has text, a counted number or a lower bound, so every listed type shows its reason as a badge. Before any type is probed, every type that can draw a badge is listed. `app.IssueBadge.Text` (`core/app/viewstate.go`) is the one formatter of that badge for the terminal menu, the web menu, the list-title `!N` suffix and the issues-only title's `(F of T)` count: "" for an exact zero, `N`, or `N+` for a lower bound, zero included.

### What the first screen says about itself

A menu row seeded from the disk cache looks exactly like a freshly probed one unless the menu says otherwise. Three signals do that, all derived from state the sweep already records:

- **Sweep progress in the frame title.** `menuProgressIndicator` (`core/app/menu.go`) is the single formatter for the title's progress slot: `[verifying N/M]` while the Wave-1 availability sweep runs, `[enriching N/M]` while Wave-2 enrichment runs, empty otherwise. `menuFrameTitle` appends it and `MenuBody.Progress` carries it, so the headless body and the TUI cannot describe the same sweep differently.
- **Per-row cause.** A probe that hard-fails emits `PatchMenuProbeCause` carrying the class `classifyProbeErr` already assigned (`access-denied`, `expired`, `throttled`, `timeout`, `tls`, `dns`, `transport`, `region-unavailable`, or a raw AWS code); the row keeps its cached count and shows that class's own word (`denied`, `expired`, `throttled`, `timeout`, `tls`, `dns`, `transport`, `no service`, or `error` for a code the table does not name) in the alias column. A partial result is not a refusal and clears the mark, as does any successful probe. The error text is classified once, in `classifyProbeErr`, and never parsed again.
- **Account-wide cause.** When every probed type failed the same way and none was verified this session, `menuSweepCause` puts one phrase in the title (`sweep: access denied`, `session expired`) and every row drops its mark — an expired session is one fact about the session, not one per resource type.

A profile or region rotation goes through one clear point, `MenuState.ClearAvailability` (`core/app/screenstate.go`), fired by `MenuClearAvailabilityIntent`. Every per-type map on `MenuState` — counts, truncation, issue badges, origin, probe cause — is a fact about the pair that was probed, so all of them go together; what the operator typed and where the cursor sits is not, and stays. A test reflects over the per-type fields, so a field added later cannot be missed.

The rest of the screen stack goes through one step too: every pair change (`Core.rotateTo`: a profile switch, a region switch, and the rollback of one that failed) emits `PairRotatedIntent`, and `Controller.rotatePairLocked` (`core/app/rotation.go`) walks the whole stack, not only the top, and applies one rule per `ScreenID` from `rotationRules`. Screens that hold no pair data (menu, help, selectors, theme, error log, identity) are kept. Screens that show one resource read under the old pair (detail, YAML, JSON, child list, reveal) are dropped, and so is a resource list scoped to such a resource (a related drill, a by-ID lookup, a filtered or child-context list). A type's top-level list and the costs screen are emptied and read again once the new pair connects (`rereadTasksLocked`, reached by `RefreshActiveListIntent`); the costs screen opens the store of the profile it is then read under, so a switch whose connect fails and rolls back reads the old profile again and writes nothing to the new profile's cache. The step also forgets the controller's Wave-2 findings (`resetWave2Locked`, which the menu's Ctrl+R calls too). The TUI applies the same intent through `Controller.ApplyPairRotation` and drops the renderer entries of the screens the controller dropped, so the two stacks stay one. A guard test fails when a `ScreenID` has no rule.

`Session.Clients` answers for the pair the session names, and for no other. `Rotate()` moves the outgoing clients to `Session.PrevClients`, a rollback slot that no read uses, so between a switch and its connect the session has no clients: a read started then fails like one started before the first connect, and the screen is read once the pair connects. A connect that succeeds drops the slot; one that fails rotates the session back, takes the clients from the slot and reads the screens again. A second switch before the first is answered finds no clients to move and leaves the slot as it is, so the rollback target is always the last pair that connected. With an empty slot (no pair ever connected) `ConnectFailedIntent` puts the connect error on every screen that waits for the connect.

A read is identified by what it asks for, the screen that asked, and the visit to the pair it asks under (`runtime.TaskRequest.ReadID`; the visit is `AvailabilityGen`). The web host drops a request as a duplicate only when a read with the same identity is out and is not older (`ReadOrder`), and forgets a read when its own call returns, not when the batch it was drained in ends. A list or costs result goes to the screen instance that asked for it. A costs result whose screen is gone is kept in the profile's store and touches no screen, and one that carries no grid says nothing about a grid. A by-ID lookup carries the generation it was dispatched at, on its success (`messages.Navigate.Gen`) and on its failure.

A completed read or sweep ends the progress message that announced it and no error: `ClearFlash.Clears` is the one rule, and both renderers ask it. The failed-connect message therefore stays until its own timer or a later message. `FlashTickPayload` says how long a message stays, and the host runs the clock: the terminal with `flashTickCmd`, the web host with `startFlashTimers` (`core/web/server.go`), which ends the message through `Controller.ExpireFlash` unless a later one has replaced it.

The web host answers a switch and the menu's Ctrl+R before the availability sweep runs: `IsBackgroundTaskKind` (`core/app/background.go`) classifies the cache load, the per-type probes and the no-cache prefetch as background, and the page fills in as they answer.

Origin has one writer: the `PatchMenuAvailability` intent case. Both lanes that observe a type emit that intent — the sweep's `AvailabilityChecked`, and a live list fetch, which `syncExactTotalToMenu` (`core/app/handle.go`) turns into the same intent rather than writing the menu's maps itself, so a type the operator opened and fetched is not "not yet verified" and its previous probe's failure mark is retired by the same batch. A lane that wrote the map directly would bypass the observation rule below, which is the reason the map has a rule at all.

Both halves of a menu entry — the count and the issue badge beside it — follow one observation rule, and neither half may follow a different one: a seed never outranks a value verified this session (`menuObservationOutranksStored`, the gate both intent cases call), an observation that carries a real answer assigns (a live probe or enrichment result, and a disk seed, which carries the last session's answer — `applyMenuIssueObservation`), and a rows-derived observation, whose zero proves only that the fetched rows carry no findings, only raises (`syncMenuIssueCount` with `authoritative=false`). The persisted issue count is that same reconciled badge, read back by `menuIssueBadge` at the list-open save rather than derived a second time from the same rows: the file records what the screen shows, so a restart cannot change a badge that nothing in the account answered for.

An error becomes words in exactly one place, `core/aws/partial_errors.go`. `ErrClass` assigns the class (`classifyProbeErr` delegates to it) and one table gives each class everything a surface can say about it: the cause `CauseOf` renders, the word `RowWord` puts in the menu row's alias column, and the phrase `SweepTitleForWord` puts in the title when every type failed that way. A class the table does not name is a raw AWS error code, whose own message is its cause and whose row word is the generic `error`. `region-unavailable` is the one class with no title: an account cannot be missing from its own region, so "every type failed this way" is unreachable for it. Every branch that treats the region gap specially — the per-type availability handler and the prefetch sweep — asks `ErrClass` for the class and compares it to `ClassRegionUnavailable`; there is no second predicate to agree with the class by luck. A failure the network caused is three classes, not one, because the operator does three different things about them: `tls` (a certificate that does not verify, or a plaintext answer to a handshake — a proxy or a wrong clock), `dns` (a resolver failure that is not a missing host) and `transport` (a connection refused or reset — the network path). `CauseOf` reads the cause off the error's own fields: the class's phrase where the class says more than the error does, otherwise the API error's code and its message. Nothing is read from the SDK's formatted chain, so the request id, the host id and the `operation error <Service>: <Op>` preamble are never in a cause, and a message whose own words spell one of them keeps them. Within the message field itself — where AWS models the denied action, the encoded authorization blob and any line break — the cause takes the action, drops the blob and keeps the first line. `MessageOf` is the one extraction of that message field for a surface that wants the AWS text verbatim, such as the costs screen's refusal note. `CauseInRegion` names the region, and only for the class that is about the region. Every flash, title and error-history line that names an AWS failure phrases it through `CauseOf`, never through an error's `%v`. In `core/runtime`, `failureLine` builds that sentence from a `failureSubject` — the work, the resource type and the resource, each its own field — then the cause, on one line. The words for the work are the constant block beside it (`fetch`, `availability`, `connect`, `reveal`, `background check of`, `related panel`), and a related check and its lazy add share one subject, so their identical lines collapse. A fault in a9s's own wiring (a detail view handed no session, a check that declares nothing to read) is `awsclient.A9sFault`, whose text is the one operator sentence `a9s fault: …; report it with this line`. The type is named once and by one owner: the event's registry key at the surface, never a string an enricher or a fetcher wrote into its aggregate's label, which names the check: the call when the check is that one call (`background check of ddb: DescribeContinuousBackups failed for 2 of 2 IDs: …`), a phrase when it makes several (`background check of ecr: repository posture failed for 1 of 1 IDs: …`). Both numbers in that line count resources: how many had a refused call, out of how many the pass read. Where a label still leads with its type, the formatter drops its own prefix rather than saying it twice, and a two-pass enricher's joined aggregates are separated the way causes are instead of by the line break `errors.Join` writes. It is subject, then the cause, and the cause alone when there is no subject. Every failed call routes through it: the API error handler, the failed connect, the prefetch sweep's hard and soft failures and its per-type line, the per-type probe's banner and its log entry, the list-enrichment and detail-enrichment failures, the list fetch, the related check and its lazy add, and a failed reveal.

**An error flash is the session's record of the failure.** The controller writes one error-log entry for every error `FlashIntent` it applies, and that is the only place an entry is made — so whether a failure can still be read after its banner has gone does not depend on which host is rendering. Runtime handlers emit the flash and stop there; they no longer carry a second, history-only intent, and the terminal adapter no longer decides. A failure whose rows are already on screen saying what they are — a partial batch, a region gap — sets `FlashIntent.LogOnly`: the entry without the banner. Both bulk-forward sites in the terminal host (`applyIntents` in `app_dispatch.go`, `dispatchDetailOpResultIntents` in `runtime_adapter_resources.go`) withhold banner-raising flashes from their controller forward and re-emit them through `handleFlash`, whose own application is the one that reaches the controller; a log-only flash is never re-emitted and is applied by the forward alone. Either way each flash is applied once, and the web error-log surface shows the same entries the `!` overlay does. `CauseOf` has no caller outside `core/aws` any more; a surface that wants words asks `failureLine`. The banner and the log entry for one probe are therefore the same sentence, differing only in where they land; a banner never carries the internal `ProbeOutcome` or class name in place of the cause. When the probe that completes a sweep is the one that failed, the completion's `ClearFlash` — which exists to retire the progress message — is withheld, so the last type to fail is not the one type whose failure never reaches the screen. `AggregateFailures` reads the same words: a failed per-item call is recorded, never rendered, so nothing hands it a string to reduce back to a cause. The two local cache-save flashes (`core/app/handle.go`, `core/runtime/executor.go`) format a filesystem write error directly; it carries no AWS noise to remove.

A failed per-item call is recorded once, as a class and a cause, never as a string. `FailedCall` (and `UnusableAnswer`, for an answer that carries no error — a nil struct, a page that says it is truncated and names no marker) is the one writer of a `Failure`: the item's id, the class `ErrClass` assigns, and the cause `CauseOf` reads off the error's own fields. The signal runner's mark is the Wave 2 form of the same record, adding the row to `TruncatedIDs` so it renders `?`. No fetcher, checker or enricher formats a failure itself. The record also names the operation, read from the SDK operation error's own fields: one aggregate can cover several calls — a related walk resolves a load balancer's name and then reads its listeners — and the id alone does not say which of them refused. A denied call's cause already names the action, so it is not decorated twice. A row marked uninspected says why. A signal that could not read a resource returns the failed call's error — or an `UnusableAnswerErr`, when the service answered without the field the check needs and there is no error to read a cause from — and the runner records it and folds the records into the enricher's error. Writing `TruncatedIDs` directly is the silent-skip shape, where the row renders `?` and nobody can say what refused, so no enricher does: `markUninspected` is the only writer of the set and every recorder routes through it. The documented race (the resource went away between the list call and the per-item one) is `skipCause`'s own contract, decided at that one site rather than re-spelled at each read. `TestConformance_UninspectedRowsRecordTheirReason` accepts zero direct writes outside `issue_enrichment.go`. A per-item failure travelling out as the enricher's error is not an abort: the walk finishes, every other row keeps its findings, and the marked rows are the whole record of the gap: `issueLowerBound` (`core/runtime/handlers_availability.go`) reads them against the catalog's severities, so a mark lower-bounds the badge only on a type that declares a `!` Wave-2 finding, and any mark makes the type's scan status partial. No enricher states a cut of its own. An enricher stops early only through the cap, deadline, refusal and account-walk helpers (the signal runner's cap, deadline and marks, `errPageCap` and `errWalkCap`), each of which marks the rows it leaves: `TestT6Dev_EnricherCutsGoThroughTheHelpers` fails on a page walk whose cut is recorded on no path and on a return or break out of a loop over the rows, and names each walk whose cut leaves no row unanswered (a count read as `N+`, a walk that decides only `~` findings) with the fact that makes it so. The scan status is computed from the marks that remain after `keepRowAnswers`, and re-derived when an on-demand answer removes one, so "partial" always has a marked row or the enrichment's own error behind it.

**A cap marks whichever fact it made uncertain.** `EnrichmentCap` bounds how many resources an enricher inspects at all, so the rows past it are marked uninspected and render `?` — nobody looked at them. `PerParentPageCap` bounds how far a per-parent walk enumerates INSIDE a resource that WAS inspected: the check completed and what is uncertain is only the number it produced, so its marking is the `+` on that count (`resource.FormatTruncated`), never a `TruncatedIDs` entry. That is why the two stay separate bounds rather than one helper family: a single marking would be a lie in whichever direction it went. A capped walk marked uninspected reports a completed check as one nobody finished, and a capped inspection marked with a `+` claims a check nobody ran.

Partial-batch failures are phrased in exactly one place, `AggregateFailures` (`core/aws/partial_errors.go`): the records are grouped by their recorded cause, and each cause is stated once with how many resources it covered and one example id. Grouping is per cause rather than per class so two actions the same role lacks stay two lines — one denial never speaks for another. A role denied one action fails on every resource of the type at once, so the aggregate names the action the role lacks rather than repeating one AWS error per resource with its request id, host id and encoded authorization message. When every record shares one class the composite carries it, so a fetcher's denied batch still reads as `access-denied` on the surfaces downstream instead of reclassifying as `Unknown`; a mixed batch carries none, because there is no single answer to give. The class travels for the surfaces that branch on it only: a surface that reads the composite gets its whole sentence, count and example included, and never the class word in its place.

Reading an AWS error code is `ClassifyAWSError`'s job alone. A site that acts on a class asks a named predicate — `IsAccessDenied`, `IsNotFoundErr` — and a site that names a code AWS models as an error but an operator reads as an answer (`PolicyNotFound`, `InvalidLaunchTemplateId.NotFound`, `PermanentRedirect`) asks `ErrCodeIs`. No site unwraps the SDK's error type for itself: a modeled exception's error code is not its type's name (IAM's `NoSuchEntityException` answers `NoSuchEntity`), so a second reading is a second answer.

`IsNotFoundErr` reads one table, `notFoundCodes`, and nearly every entry in it is a code alone: a code that means one thing carries the whole fact, and demanding a message from it would tie classification to wording AWS is free to change. Three codes do not mean one thing — autoscaling and CloudFormation both answer `ValidationError`, Athena answers `InvalidRequestException`, and each is also what the service returns for a request it could not parse. Those entries carry the service's own not-found sentence as well, because reading the code alone there turns a call a9s built wrong into a resource that went away and `skipCause` swallows it: the row is marked uninspected and no failure is recorded, which is the one outcome the partial-answer machinery exists to prevent. The stored fragment is the sentence's subject and not its verb — `Stack with id`, not `does not exist` — since a validation failure borrows the verb while describing an argument.

---

## Key Handling

### Bindings

All bindings are defined in one file: `internal/tui/keys/keys.go`. Single `Map` struct, single `Default()` constructor. Views receive `keys.Map` at construction and use `key.Matches(msg, m.keys.XYZ)`. No runtime rebinding.

Key highlights:
- `Enter` — drill into detail/child view
- `d` — detail view, `y` — YAML view, `J` (uppercase) — JSON view. These three are inter-navigable: pressing any of them from another replaces the current view in-place.
- `1`–`9`, `0` — sort by column position (1=first column, 0=tenth). Pressing the same key toggles sort direction.
- `t` — jump to CloudTrail Events for the selected resource (top-level types that declare a `CloudTrailKey`: every top-level type except CloudTrail Events itself)
- `!` — error log (session errors with timestamps, rendered by `TextModel`)
- `Ctrl+Z` — toggle attention filter: on resource lists, keeps exactly the rows `runtime.IsIssueRow` calls issues; on main menu, filters to types with issues using quad-state visibility (unknown→visible, confirmed-zero→hidden, truncated-zero→visible, nonzero→visible)
- `c` — copy resource ID to clipboard
- `o` — open the selected resource in the AWS console (list/detail only; demo mode flashes instead), `O` — copy the console URL
- `e`, `L`, `R`, `s` — child view triggers (Events, Logs, Resources, Source)
- `r` — toggle related panel
- `x` — reveal secret value
- `w` — toggle line wrap (in YAML, JSON, detail, and reveal views)
- `m` — load more (next page for paginated lists)
- `Ctrl+R` — refresh (re-fetch resources, re-run related checks + enrichment)
- `/` — context-dependent: starts filter on list views, starts search on detail/YAML/JSON, view-dependent elsewhere
- `n`/`N` — next/previous search match (in detail/YAML/JSON)
- `g`/`G` — go to top/bottom
- `Esc` — back / cancel / pop view
- `q` — quit the application (in normal mode; swallowed when filter, command, or search input is active)
- `?` — help
- `i` — identity (STS caller identity)

### Global vs View-Local Key Resolution

The root model's `handleKeyMsg` (`internal/tui/app_input.go`) resolves keys in a specific order. Input modes take priority over global keys, which means `q`, `?`, etc. are swallowed during typing:

1. **`Ctrl+C`** — force quit (always global, never delegated)
2. **Input modes** — if filter or command input is active, or the active screen's search is in input mode, or the detail right-column filter is active, **all keys route to that input handler** (including `q`, `/`, `?`). This is why `q` doesn't quit while typing a filter.
3. **`?`** — help (global, pushes the help screen)
4. **`i`** — identity (global, pushes the identity screen)
5. **`!`** — error log (global, pushes a text screen rendered by `TextModel`)
6. **`q`** — quit (`tea.Quit`)
7. **`Esc`** — complex: delegates to the screen first (search cancel, right-column defocus), clears a confirmed filter, then pops
8. **`:`** — enter command mode
9. **`/`** — enters filter mode on the menu, a list or a selector; routed to `updateActiveRS` on help, detail and text screens (search on detail/YAML/JSON); ignored elsewhere
10. **Global action keys** — `c` (copy), `ctrl+r` (refresh), `x` (reveal), `r` (related panel, detail only), `o`/`O` (console link, list and detail only)
11. **Everything else** — falls through to `updateActiveRS` (screen-local handling)

The critical insight: step 2 means `q` only quits in normal mode. During filter/command/search input, all keys are captured by the input handler.

### Sorting

Resource lists support column-position sorting via keys `1`–`9` and `0` (tenth column). `SortByCol [10]key.Binding` in `keys.Map` maps the digit keys to column indices; pressing a key sorts ascending and pressing it again toggles to descending, with a ↑/↓ indicator in the column header. Column position is the only sort model: the `SortField` alias and the `SortName` / `SortID` / `SortAge` sentinels were removed in #283.

**One key names a column.** The controller holds the sort as a column key plus a direction, and that key comes from `app.ColumnDef.SortColKey` — the column's `Key`, or its `Title` when it has none — and from nowhere else. `app.SortColIndex` is the only way back from a key to a column. Both directions of the list-view cache round trip go through the pair: leaving a list stores the sort column's index on the cache entry, and re-entering turns the index back into a key. A second spelling on either side drops the operator's sort silently on re-entry, which is why the header-arrow lookup and the comparator's column lookup ask the same two functions. `Path` is deliberately not in the formula: two columns of one view may read the same RawStruct path, so a path names a column ambiguously.

**One measure reserves and paints.** A header column's width is grown to fit its position prefix, its title and the sort arrow, and the cell is then padded or truncated to that width. Both steps measure in terminal columns through `text.Width`, the same measure `text.PadOrTrunc` uses. Counting runes on the reservation side gave a title carrying a wide rune (CJK, an emoji) half the room it needs: a short one overflowed its column and slid every column right of it off its rows, a longer one was cut by an ellipsis that ate the sort arrow, so the header read as unsorted over sorted rows. The sort key, the direction and the horizontal scroll offset reach `renderHeaderRow` as parameters from the body being rendered, so no render-time state is parked on the list model first.

**A column sorts by its value.** The comparator reads the machine form under the cell (`sortValue`, `core/app/list_columns.go`) and orders it by the column's kind (`domain.CompareValues`): an instant by time, an age youngest first, a size, a duration or a count by number, text as a number when both values are numbers and as text otherwise; a value that does not read as its kind sorts before every one that does. The status column, whose cell shows a finding phrase, sorts by the lifecycle value stored under its key. The value is a stored one rather than the SDK struct on purpose: a list opens on cached rows that have no RawStruct, and the save lane materializes each path column's machine form (`projection.PathValue`) into `Fields`, so the warm frame and the frame the fetch lands order alike. A gate (`tests/unit/sort_one_representation_test.go`) fails the build if `core/app/list_filter.go` reads `RawStruct` again. There is no per-column sort key: a `sort_key` in a view file is ignored.

**A column declares the kind of its value.** A value has one kind (`domain.Kind`: text, time, age, bytes, duration, count, bool, enum) and one source for it: a key a fetcher or an enricher writes declares its kind in the type's `FieldKinds` map (`catalog.ResourceTypeDef.FieldKinds`, on child types too), and a path takes the kind of the SDK leaf type (`catalog.ResourceTypeDef.PathKind`: a `time.Time` is a time, a `bool` a bool, an integer a count, a named string type with a `Values` method an enum); everything else is text. An SDK timestamp that is a plain string (an AMI's `CreationDate` and `DeprecationTime`, a Lambda's `LastModified`) is parsed by the fetcher into a key declared time. `ResourceTypeDef.ColumnKind` is the one resolution, carried on `app.ColumnDef.Kind` and read by the detail row of the same key. `tests/unit/t10_dev_round2_test.go` fails when a demo key holds a bool or an instant, or a list column holds whole numbers, and its type declares no matching kind. `Fields` holds the machine form only — a time or an age as RFC 3339 UTC (`domain.TimeValue`), a size as a decimal count of bytes, a duration as a decimal count of milliseconds, a count as a decimal integer, a bool as `true`/`false`, an enum as the AWS constant — so the cache, the sort and every colour rule and finding read one form, and no reader parses a display string. One formatter, `domain.FormatValue`, turns it into text at the exit of the list cell (`app.ExtractCellValue`, which the web lane serves verbatim) and of every detail row that shows the same key. The forms are one each:

| Kind | Shown as |
|---|---|
| time | `2026-04-07 14:02`, UTC (`domain.TimeLayout`) |
| age | `5m ago`, `3h ago`, `12d ago`, from the stored instant at the moment the cell is drawn |
| bytes | `900 B`, `1 KB`, `1.5 GB`, `2 TB` (1024 scale, TB the top tier) |
| duration | `250ms`, `9s`, `2m 5s`, `1h 4m`, `3d 2h` |
| count | the integer |
| bool | `Yes` / `No` |
| enum | the constant in words (`domain.HumanizeStatusPhrase`), unless it is on `catalog.VerbatimPaths` |
| text | as stored |

An AWS error or failure code (`errorCode`, `ErrorCode`, `FailureCode`, `StopCode`, a health issue's `Code`) is no state enum: it is the token an operator searches the docs and the logs for, so it reads as AWS wrote it on every surface — list cell, status phrase, detail row, Attention row. `domain.HumanizeStatusPhrase` is for state and status enums only; a code reaching a detail row is declared on `catalog.VerbatimPaths`, and a guard fails any `HumanizeStatusPhrase` call that reads a code.

A time, age, size, duration, count or bool that a row does not have reads `-` (`domain.NotApplicable`); a value only the type's enricher writes reads blank until it writes it, in the list cell and in the detail row alike (`unreadKey`, `core/app/list_columns.go`; a struct path the enricher also writes under a key is tied to it by `ReplayKeys`, as role's `RoleLastUsed` to `last_used`), and `-` once it has written it empty: the enricher read the value and found none (the signal runner writes every declared field a row's answer left unset as empty). An Attention or detail row that states yes or no reads `Yes` / `No` through `domain.FormatValue`, like the list column of the same fact. `withManagedResources` (`core/aws/eni.go`) is the one sender of an EC2 read with `IncludeManagedResources`: a Region that rejects the parameter with `UnknownParameter` is read again without it, and the network-interface list then reports its rows as a lower bound (`PaginationMeta.RowsMissing`). A value that is not in its kind's machine form is shown as it is: the kind says how a value reads, never what a value of another shape meant, and a text cell is never rewritten because of how its text looks (an S3 key named `false` reads `false`). The sort compares two values of one column by their kind (`domain.CompareValues`): times and ages by instant, sizes, durations and counts by number, with a lower bound `N+` just above `N`, and text as text only, so `10` sorts before `9` in a text column; a value that does not read as its kind sorts first. A Step Functions execution or a CodeBuild build that is still running stores no duration, so its cell reads `-` until it ends. `catalog.VerbatimPaths` is the production list of identifiers an operator types back (a NAT gateway's `FailureCode`, CloudFront's `MinimumProtocolVersion`, an IAM id), each with the reason, and an enum on it is text.

**A generated view file records what was generated, item by item.** `config.GenerateViewYAML` writes the stamp `generated: 12` (`config.GeneratedViewsVersion`), then `list_hashes:` and `detail_hashes:`: one entry per generated item, in generated order, keyed by the item's key (a column's title; a detail field's path, or `key:<key>`), with the hash of the item as the generator renders it from its parsed content. No copy of the generated content is kept anywhere. Comments, indentation and another YAML spelling of the same value are not edits, because the hash is taken over the re-rendered parsed content.

The resolved view merges the file with the running build's defaults per block and per item (`mergeItems`, `core/config/ensure_views.go`). Against the recorded hashes, a file item is "same" when its hash matches, "changed" when it does not, "added" when its key has no hash, and a key with a hash and no file item was "removed":

| Base | File | Build | Result |
|---|---|---|---|
| has item | same as base | has item (maybe changed) | the build's item |
| has item | same as base | no item | removed |
| has item | changed by the operator | has item | the operator's item, whole |
| has item | changed by the operator | no item | the operator's item (they own it now) |
| has item | removed by the operator | any | stays removed |
| no item | added by the operator | any | the operator's item |
| no item | no item | new item | added |

Order: when the base items left in the file are in base order, the result takes the build's order, and each item the operator owns follows the item it followed in the file. When the operator reordered, the result takes the file's order, and each new build item follows the nearest preceding build item that is present. A renamed column is a removed item plus an added one, so it keeps its place and the old title does not come back. A second copy of an item key in the file has no hash and is the operator's. A block absent from the file stays absent, so the directory below it or the defaults answer for it. A block present with no items (`list: {}`, `detail: []`) is an edit that removed every generated item, and it wins over the directory below it like any other block (`ViewDef` carries presence as nil against empty). A block whose hashes mapping the operator deleted has no base: it is the operator's as written, and a start writes it back without hashes.

The merge runs in `LoadFromDirs` (`ViewDef.mergeWithBuild`) for every directory, for a file stamped with this build's `GeneratedViewsVersion` only. The repository's `.a9s/views/` overlay, which no start writes, therefore merges the same way and still wins over the global directory. At start, `EnsureViewsDir` rewrites a generated file when its merge with this build, or the hashes the next merge is to start from, differ from what the file holds: it writes the merged result under the item hashes of this build's defaults, through a temporary file renamed over the original, so a concurrent reader never sees a partial file and a failed write leaves the original. A file whose meaning would not change is left byte for byte, so comments survive every start of the same build. A rewrite renders the file from its parsed content and does not keep the operator's comments. A file with no edits therefore always equals the build's defaults. A change of defaults needs no migration row and no stamp bump. A file with no stamp is the operator's, hashes or not: it is never rewritten and is used as written. A file with a newer stamp than this build's is left as that build wrote it and used as written.

**A file from an earlier build is replaced.** Every stamp from 1 to 11 was written without hashes, so nothing in such a file says which item the operator edited. On the first start `EnsureViewsDir` replaces it with the file this build generates, edited or not, with no side file and no notice.

---

## Related Views (Right Column)

The detail view has a right-column panel showing related resources.

> ⚠️ **The expected related-panel contract per resource type lives in [`related-resources.md`](./related-resources.md) — the SINGLE SOURCE OF TRUTH.**
> That document is produced from AWS API references + DevOps workflows (six
> independent audits). DO NOT edit the `Related` fields on catalog literals without reconciling
> against the golden table. Drift has already happened once — do not repeat it.

```go
// core/resource/related.go
type RelatedDef struct {
    TargetType       string         // e.g., "vpc"
    DisplayName      string         // e.g., "VPCs"
    Checker          RelatedChecker // async function
    NeedsTargetCache bool           // true = reads from the session RowStore
}
```

**Two checker patterns:**
- **Live API** (`NeedsTargetCache: false`): Calls AWS directly (e.g., `DescribeTargetHealth`), or looks up the targets the source names (`namedTargets`). Fast, specific.
- **Cache scan** (`NeedsTargetCache: true`): Reads a `RowStore.SnapshotAll(true)` snapshot — one entry per type, `Partial` (lazy-add) entries included, and observed-empty types stay present in the snapshot. The dispatcher pre-fetches the target type if absent, through `prefetchFirstPage` (`core/runtime/probes.go`), the one prefetch the related panel and a Wave 2 declared read share: a partial answer keeps the rows it read, marked truncated, and the fetch error travels with them (into the related result, or joined into the enrichment result's `Err`). A `Partial` or disk-restored (`FieldsOnly`) entry is not the type's list: `awsclient.CachedList` (`core/aws/related_fetch.go`) is the one place that says so, and every reader — the fetching ones, the cache-only ones, the issue-scan prefetch — treats such an entry as absent.

`(*Core).HandleRelatedCheckStarted` (`core/runtime/related.go`; TUI adapter `handleRelatedCheckStarted` in `internal/tui/runtime_adapter_related.go`) fans out one goroutine per `RelatedDef`, capped by `MaxConcurrentProbes`. Results carry a generation to discard stale results after Ctrl+R or profile/region switch.

**A checker result cannot carry a count alongside a failure.** `domain.RelatedCheckResult`'s fields are unexported; it is constructible only through four smart constructors, re-exported from `core/resource`:

| Constructor | Meaning | Renders |
|---|---|---|
| `KnownRelated(target, ids, truncated)` | the call succeeded; count is `len(unique ids)` | `N`, or `N+` when truncated |
| `UnknownRelated(target)` | we could not determine the answer | `?` |
| `ErrorRelated(target, err)` | the call failed, with a reason to surface | error marker |
| `DeferredRelated(target)` | not resolved yet by design | deferred |

This exists because the old struct permitted `Count: 0` after a failed call, and ~136 hand-written checkers each re-derived their own error handling — so they disagreed. `dbc_related.go` and `redis_related.go` performed the identical two-hop subnet-group resolution and returned opposite answers on failure; both shipped. A denied `logs:DescribeSubscriptionFilters` rendered as a proven `(0)` on a log group that was actively streaming. **Writing `RelatedCheckResult{Count: 0}` is now a compile error outside `core/domain`**, so the lazy default is unavailable; what the type cannot prevent is a well-typed but wrong choice — calling `KnownRelated` where the code should have caught an error and called `UnknownRelated`.

Checkers never call these constructors. They report what they read as a `relatedRead` — the ids found and the `gaps`, each reason the read is incomplete: a list or walk that stopped short, a reference or row that cannot be read, a failed read with its error, a place not read at all. There is no flag beside the reasons, so an error cannot be left out: a lower bound is a read with a gap, and the failures reported are the ones among the gaps. `relatedResourcesFor`, `fanOut` and the list readers return gaps too. `relatedAnswer` in `core/aws/related_fetch.go` picks the state: exact when every place was read over a whole list, a lower bound when something was read in part or a place could not be read beside ids found elsewhere, unknown when nothing was read, the error when a place's one call failed and nothing was found, and a proven zero only when everything was read and held nothing. A relation that lives in several places folds one read per place with `joinReads` (or `alsoRead` onto a result); a `PageAll` walk's `(complete, err)` becomes a read through `pagedRead`, so the items found before a failure stay a lower bound; a scan with one read per target row tallies them in `rowReads`. `foundNone`, `NotRead`, `keyMissing` (the row lacks the id it would ask with) and `ReadFailed` are shorthands. A read never sent — the session has no client for it, or the row carries no details yet — is decided by `noCallMade`, which `ReadFailed`, `unreadBy` and `rowReads.fail` all consult, so such a row is unknown on every path and never an error. A guard test fails on any constructor call outside that file, and another on a no-call error tested anywhere else.

**A reference to a target** (a role ARN, a KMS alias, a security group ID) becomes an answer in one place, `namedTargets` in `core/aws/related_shared.go`; `namedRelated` and `namedByRegion` are its shorthands. A target counts when it has a row: in the list the session holds, else from the type's `FetchByIDs`, else, for a type without one, in the list's first page. A by-ID read says which IDs do not exist (`Failure.Gone`) and which it could not read; the first leave the count, the second make it a lower bound with the failure reported. A resolver (`RefToID`) only reads the ID out of a reference and never asks whether the target exists. The rows a by-ID read returned travel with the result (`Rows()`), and `RunRelatedDef` adds them to the session, so Enter needs no second read. A pivot that only names its target does not set `NeedsTargetCache`: a source that names nothing makes no read, a list the startup probe holds is not read again, and a page read for a name is not kept for the session. An association AWS itself answers (`InUseBy`, `ListResourcesForWebACL`, `DescribeTargetHealth`) takes the same way, through `ownedTargets` when the answer names the account that owns each target; an answer AWS cannot give for a target that is gone (an attached IAM policy, a rule with a target) counts as it is, and `attestedIDs` in `tests/unit/r261b_ids_guard_test.go` lists those with the AWS sentence. A read that failed and cost no row (`Failure.Aside`, `gapAside`) leaves the count exact and is reported. `TestTrefDev_NamedTargetsAreCountedInOnePlace` lists every other reader of a reference.

**Matching** is done in one place per kind of join. Names join on their boundary (`core/aws/predicates.go`: `textNames`, `nameUnder`, `refNamesResource`, `imageRefersToRepo`, `sesRecipientMatches`), so `api` never matches `api-worker` and an ARN known for a row is compared whole. An EventBridge rule's pattern is read the way EventBridge reads it by `ebPatternMatches` (`core/aws/eb_pattern.go`), with every content filter EventBridge documents: a pattern that can match an event naming the resource is a match, one it cannot read — an undocumented operator, a filter of the wrong shape, a field the events do not carry — or one that matches every resource alike makes the count a lower bound.

**Call budget.** A checker that must make one AWS call per row of its target type passes the rows it calls for through `fanOut`, which keeps `EnrichmentCap` of them and reports the rest as a lower bound. Only the pivots `docs/related-resources.md` rule 7 names, each with the AWS citation that no reverse read answers it, may do so; a guard reads rule 7 and fails when a checker reaching `fanOut` is not named there, a named pivot's checker does not, or a loop makes an AWS call per row without going through `fanOut`. A target list a checker reads must have a fetcher, so no checker is handed a list that was never read.

A genuine zero stays a proven zero: a successful call returning an empty list is `KnownRelated(target, nil, false)`. Turning those into unknowns is the opposite defect and makes every panel useless.

**Truncated-cache contract (`Truncated=true`)**: cache-scan checkers that can't see the full universe — because the target cache's `IsTruncated=true` after its first page — must signal the undercount rather than silently rendering `0`. `KnownRelated(target, ids, true)` carries that signal, and the UI renders `(N+)` or `(0+)` so operators know the real count is at least N. The same shape covers a partial union: when several calls back one pivot and only some succeed, the confirmed IDs render as `N+` rather than a false exact total. Truncation means "the population is larger than what we enumerated" — a hard failure with nothing confirmed is `ErrorRelated`, not truncation.

### Navigable Fields

```go
type NavigableField struct {
    FieldPath  string // e.g., "VpcId"
    TargetType string // e.g., "vpc"
}
```

In the detail view, navigable fields are underlined. Pressing Enter on one emits `RelatedNavigate`, which pushes a filtered list of the target resource type.

**ID-format normalization**: Some navigable fields carry ARNs (KMS `KeyArn`, IAM `RoleArn`, ECS `ClusterArn`, Lambda `FunctionArn`, CloudWatch `LogGroupArn`) while the target resource's `Resource.ID` is a bare name or alias. `resource.NavIDFromValue(targetType, value)` (in `core/resource/related.go`) is a central registry that normalizes these values into bare IDs at navigation time. Target types with registered extractors: `kms`, `role`, `ecs`, `logs`, `s3`, `iam-user`. Other target types pass through unchanged. `projection.buildItems` in `core/semantics/projection/generic.go` applies this transform to every scalar navigable item before rendering so the resolved bare ID matches `Resource.ID` on the target's list.

**List-typed scalar extraction**: `fieldpath.ExtractFirstListScalar(obj, dotPath)` (in `core/fieldpath/extract.go`) walks slice-valued dotted paths to pull a scalar from the first element, enabling navigable fields on fields like `Subnets.SubnetId` without hand-rolled traversal. Returns an empty string when the path is empty, the slice is empty, or any intermediate step is nil — unlike `ExtractScalar`, which only walks struct fields and pointers.

---

## Enrichment

a9s has two distinct enrichment pipelines with disjoint contracts:

1. **Detail enrichment** (on-demand) — `resource.DetailEnricher` in `core/resource/enricher.go`. Fetches additional data when a user opens a detail/YAML/JSON view (e.g., IAM policy documents). See below.
2. **Wave 2 issue enrichment** (background) — `awsclient.IssueEnricherFunc` declared on each `catalog.ResourceTypeDef.Wave2` field and accessed via `awsclient.Wave2EnricherFor(shortName)` / `awsclient.AllWave2()` (shared types in `core/aws/issue_enrichment.go`; read API in `core/aws/wave2.go`; per-resource enricher bodies live in `*_issue_enrichment.go` files per short name). Discovers hidden issues via additional API calls after Wave 1 probes complete. See "Wave 2 Issue Enrichment Pipeline" under Fetcher Patterns.

### On-Demand Detail Enhancement

When a detail, YAML, or JSON view opens (or is refreshed with Ctrl+R) for a resource type with a registered enricher or related defs, all resulting async work runs under one **detail operation**.

**The cursor keeps its row, not its index.** An enrichment result rebuilds the detail body under whatever the operator is reading: a finding that outranks the ones already there sorts above them, so every row below it moves down — sometimes at a block length the rebuild happens to leave unchanged — and a detail enricher can replace the resource itself, moving the content rows too. One build returns one layout record (`detailLayout`: the identity of the row under the cursor and the size of the Attention block it was indexed against), and `snapshot()` — the only build that reaches a screen — stores it on `DetailState`. No build writes to the state it is handed, so a body built for a copy or a navigation lookup cannot record a layout nobody saw. After the rebuild, `relocateDetailCursor` puts the cursor on the row carrying that identity, wherever it landed; Attention rows and content rows go through the one function, so neither is relocated by a rule the other does not use. Only when the row is gone does the cursor fall back to keeping its distance below the block. An Attention row's identity is its finding's code plus its position within that finding — never the prose painted on it, which two findings can share word for word — and the section header has an identity of its own, so a cursor parked on it stays there while the line that counts the findings changes underneath. A content row is identified by its path and its label. One resource can repeat either identity — two targets of one CloudTrail event, two identical lines of a raw document, two findings under one code — so a repeat is numbered in the order it was reported: content rows in projection order, Attention entries in the order the enricher listed them, before the block is sorted by severity. Numbering after the sort would make the number mean "where you are", and two entries of one code would exchange identities the moment one outranked the other. The rendered label is never disturbed to make a key unique. `core/app/detail_identity_gate_test.go` walks every resource of every demo fixture through the real projection and fails on a tie. The cursor never rests on a blank line: the Attention block ends in a spacer, which is the last row of a resource whose projection yields no content, so both the jump to the bottom and the body's clamp walk back to the last row an operator can read, through the one function (`selectableRowAtOrAbove`) — the row the move chooses and the row the screen shows cannot be different rows. Recording the identity at the build rather than reconstructing the old block later is what makes it hold on the sweep's path: the runtime writes the session truncated-ID set (which adds the `Not inspected` entry) before the controller applies the intent, so a block rebuilt at that point is one the operator never saw. The terminal host reads the same `FieldCursor` off the controller's detail body, so both surfaces behave identically.

**The identity rule** (`core/runtime/detail_op.go`): every identity question a detail view's async work can ask — which generation am I, which AWS clients do I use, which in-flight calls may I share, is my result still wanted — has exactly one answer: the `DetailOperation` created synchronously at the user action.

```go
type DetailOperation struct {
    ID           domain.Gen                 // session.DetailOpGen, bumped per open/refresh
    ResourceType string
    Resource     resource.Resource
    Clients      *awsclient.ServiceClients  // captured at creation, under the controller lock
    Refresh      bool                       // Ctrl+R (drives cache-read bypass)
}
```

**Flow:**

```text
View opens or Ctrl+R (TUI keypress or web action — both under the controller lock)
  → Controller.beginDetailWorkloadLocked(rt, res, refresh, forceRelated)
      // the one entry point every such action routes through
    → Core.BeginDetailOperation(rt, res, effectiveRefresh)
        // bumps DetailOpGen, becomes the active op; returns the op AND its
        // complete []TaskRequest workload in one call — no separate
        // half-workload step
        → KindEnrichDetail task   (iff a DetailEnricher is registered;
                                   DetailEnrichmentCtx from op.Clients + session caches,
                                   SkipCache = op.Refresh, OpID = op.ID;
                                   the executor bounds the read at
                                   detailReadTimeout for both renderers)
        → KindRelatedCheck task   (iff related defs are registered)
    → the related task is omitted when a cache replay already populated the
      panel (D6), or dropped after first deleting the stale cache entry when
      the caller is an explicit recompute (forceRelated — refresh, and the
      related-only recheck below)
  → BOTH renderers execute the SAME TaskRequests
      TUI: tea.Cmds — per-def runtime.RunRelatedDef fan-out for progressive rendering
      web: background drain — executor fan-out, same RunRelatedDef
  → results carry OperationID (EnrichDetailResult, RelatedCheckResult / RelatedCheckBatch)
    → ONE acceptance rule, in the shared Controller fold:
      a result folds iff its OperationID matches the active detail operation
```

There are no intermediary dispatch messages: the operation's tasks are created at the action, so there is no window in which a refresh can re-label an older open's work (the older operation's results simply stop matching). `Rotate()` bumps `DetailOpGen`, so results from a previous profile/region can never fold into the next.

**A return to a detail is not a reopen.** A path whose purpose is the open detail — Back onto it, resolving a blank related row in place by key or by click, toggling the related panel on, a YAML or JSON view opened over it — goes through `Core.RecheckDetail` (from `Controller.recheckDetailRelatedLocked`, the one path both the TUI and the web lane take). While the resource's own operation is the active one (`session.DetailOpKey`), every part of its workload is still running or has reported, so only the related checks run, under that operation's ID — a result still in flight for it, a Ctrl+R enrichment among them, still folds — in a pass of their own (`DetailOperation.Pass`, `awsclient.WithDetailPass`), so a re-check is never answered with what an earlier pass read. Each related answer carries its pass, and `Core.AcceptRelatedAnswer` admits it for both lanes: it refuses an answer of another operation and one of a pass older than the pass that last answered the same def (`session.RelatedAnswered`); an earlier pass's answer to a def no newer pass has answered is taken. Otherwise a newer operation may have discarded part of the workload before it reported, and a new operation runs the related checks plus every part still owed: the enrichment when it has not reported since its last dispatch (`session.DetailEnrichDone`), the row check while the row is still at the inspection cap. Nothing that already reported runs again, so a failure is logged once; Ctrl+R stays the retry. A YAML or JSON view opened from a list is an open and runs the complete workload.

**A switch ends an open detail's reads.** `session.PairCtx` lives as long as the session's profile and Region: `Rotate` ends it and starts the next. A `DetailOperation` keeps the one it began under, and its detail read, row check and related checks run under it beside the host's own context (`DetailOperation.under`), so in the TUI and in the web lane none of them asks the old account anything after a switch.

**Sticky refresh**: an explicit refresh (`refresh=true`, Ctrl+R) is a demand on the resource, not on the one operation that happened to carry it. `session.PendingDetailRefresh` records the demanding operation's ID per resource key; `effectiveRefresh` (`beginDetailWorkloadLocked`) ORs the requested flag with any still-pending demand for that key, so a non-refresh operation beginning before the refresh's own enrichment has folded (a reopen of the detail) inherits `SkipCache` too instead of silently reading the stale cached document. The entry is cleared only when an `EnrichDetailResult` for the key folds successfully with an operation ID `>=` the recorded one (`foldEnrichDetailResultLocked`) — a failed refresh never clears it, so it never downgrades the next open back to cache.

**Call coalescing** (`core/aws/coalesce.go`): one pass of a detail operation sends an equal AWS read once — the same service, operation and input — whoever asks: the detail, its row check, a related checker, a list they prefetch. The join is one SDK middleware (`joinedReads`) that `CreateServiceClients` puts at the end of the Initialize step of every client, as it does the quota limiter, so a new service or call needs nothing of its own. There the input is still typed and nothing has been paced, signed or sent: a joined call takes no place in a request quota. The key is the operation ID and pass on the context (`WithDetailOp`, `WithDetailPass`), the SDK operation and the input as JSON, so a paginated read joins page by page, and Ctrl+R, a new open and a related re-check ask again. A call outside an operation (a list, a background check) is never joined. A caller that asks while the read is out waits for it (`await`, which lends its place to another item); a later one gets the answer kept. What AWS answered is kept, a refusal included (`isAWSRefusal`: denied, not found, S3's "not configured" codes), because the same request gets the same answer; a throttle, a server fault or a lapsed deadline is not kept, and the next caller asks again. The read runs under its first caller's own context, so it keeps its deadline and its turn in the quota; when it ends for a reason of that caller's own (`endedForCaller`: it gave up, or it had no time left for a place in the quota or for a retry), whoever waited asks for himself. Each reader gets a deep copy of the decoded output (`ownCopy`, on the struct copier `domain.DeepCopy`), because the SDK itself writes `ResultMetadata` on the output every operation method returns, and a reader may write the rest. At most `maxJoinedReads` answers are kept per client set; all are dropped when it is reached. Demo mode's fakes replace the clients and are not joined.

**Execution engine**: enrichers are `detailEnrichSpec`-based instances of the generic `enrichDetail` engine (`core/aws/detail_enrich_engine.go`) — each type declares its identifier and its list of reads (`detailRead`): the AWS operation, the members it fills, the codes AWS answers for a member that is not configured, the cache key when it is cached, and the call. The engine makes the reads in parallel through `readEach`, inside the operation's one limit; a read marked `after` waits for the ones before it. The wrapper struct embeds the original raw struct, so field extraction and related checkers see the enriched value transparently. `tests/unit/t261_dev_engine_guard_test.go` holds every catalog `DetailEnrich` to a declaration on this engine. Per-def related-check execution — target-cache prefetch, timeout, panic recovery, lazy-add — lives once in `runtime.RunRelatedDef`, shared by both renderers.

**A detail read starts from the listed row.** An enriched `Resource` carries the row it was read from in `Resource.Listed`: the row as the list returned it and the background checks judged it since. `bindTypes` hands every enricher that row, whoever asks and however often, so no member, field or finding of an earlier detail read enters the next one. `Resource.WithDetail` is the one owner of what a read added: the struct, `NotRead`, `ReadInPart`, and the fields and findings the row it started from did not have. A finding of that row which the read no longer has goes with it: a spec whose reads read again what the list judged (`detailEnrichSpec.row`, the scan of an ECR image) gives the row the verdict of what the detail shows. `DetailState` holds one resource. A detail answer puts its additions on the listed row as the screen holds it now, in place of the previous read's (`applyDetailEnrichmentLocked`); a background check's finding, attention row or field is written to the listed row under them (`applyFindingToState`, `applyDetailFieldUpdates`). Either can land first, and what a check cleared does not come back.

**Error handling**: a failed detail read costs only its own members. The enricher returns what the other reads answered with a `domain.PartialDetailErr`: the detail is updated, the error is flashed and logged with the cause of every failed read, and `Resource.NotRead` names each member that has no value because its read failed, so its row reads `not read: <cause>` where an unconfigured one reads `-`. A read that answered in part (a walk that stopped early, an agreement's profile or certificate that was refused) shows what it returned, and `Resource.ReadInPart` gives each cause an Attention entry, `not inspected: <cause>`. YAML and JSON hold the AWS data only. A failed read is never cached, and a pending Ctrl+R demand stays recorded. An S3 bucket of another Region is not read either, but only its rows say so. No state is updated when nothing could be asked: no session, no client for the call, or a row with no identifier. Lazy-add errors surface as an error flash through the same fold.

**Caching policy**:
- **Default**: no cache. Re-fetch on each enrichable view open when the data is cheap enough or may change during a session (`sfn`, `lambda`, `ec2`, `sns`, `s3`).
- **If caching is justified**: use a session-scoped, feature-specific cache owned by `session.Session` and passed to detail enrichers via `*awsclient.DetailEnrichmentCtx`. `SkipCache` (set on refresh) bypasses the cache read so Ctrl+R always fetches fresh.
- **Never**: use package-global cache state for enrichers.

**Enricher inventory** (issue #261 expanded the set): cached via `PolicyDocumentCache` (`session.Session.PolicyDocCache`, keys `managed:<policyArn>@<versionId>` for one version of a managed policy, which never changes, `answer:policy:<policyArn>` for the `GetPolicy` answer that names the default version, `inline:<roleName>/<policyName>`, and `inline:<user|group>/<name>/<policyName>`) — `policy`, `role_policies`. One freshness rule holds for every writer: a read fills a key that holds nothing and never replaces what another read stored while it ran; the detail engine writes through `SetIfNewer`, so its refresh replaces an entry and an older operation never replaces a newer one's. The policy detail reads `GetPolicy` on every open and stores that answer, so the next role, user or group verdict judges the version the detail showed. `managedDocument` is the one read of a managed document; the sweep, the policy detail and a role's policy list (managed and inline rows alike, through the cache the detail context delivers) all read through it and `load`. The same cache is one of the session's client stores (`ServiceClients.PolicyDocs()`), so the Wave 2 issue pass reads documents through it too: `principalPolicyVerdict` (`core/aws/iam_principal_policy_verdict.go`) is the one judge of "administrator" and "privilege escalation" for a role, user (its own policies and its groups') and group, and for each row of a role's policy list (`JudgeRolePolicies`, over that one policy). It joins the statements of every document the principal holds into one document, as IAM evaluates their union, so an explicit Deny in any of them wins, and asks `IsAdmin()` and `Escalation(boundary)` once of that union; a permissions boundary (the role's from `GetRole`, the user's from `GetUser`, read through the same cache) keeps only what it also allows. `core/iampolicy` judges each action on its resource scope: the resources an Allow names (or all but its `NotResource` ones), met with the boundary's, less what the unconditional Denies cover together. `resourceExists` (`core/iampolicy/resources.go`) is the one implementation of resource reach: it searches the product of the patterns' glob automata for a resource every constraint accepts, so containment, overlap and the union of Denies are decided exactly; `AllowsAction`, `Escalation`, `Request` and `Evaluate`'s Deny coverage all ask it. An answer that depends on a policy variable is undecided, and the row is not inspected (`policy resource scope unresolved`). A document, list or boundary that cannot be read makes no verdict and marks the row not inspected. The policy row asks the same `IsAdmin()` of the same cached document, so the policy list and the principal lists cannot disagree. A group's policy lists are cached beside the documents (`group-policies:<name>`) and shared by the group pass and every member's. Concurrent misses of one key share one read; a caller that joined a read which ended for a reason of its leader's own reads again under its own context. Cached via `DetailDocCache` (same ownership/rotation rules, key `cfn:<stackId>:<lastUpdatedUnixSeconds>`, version-keyed so an in-session stack update forces a natural miss) — `cfn` (template body via `GetTemplate`); and under `answer:<type>:<name>` — `role` (`GetRole`), `iam-user` and `iam_group_members` (`GetUser`), for the members their list calls leave out; uncached — `transfer_agreements` (`DescribeProfile` + `DescribeCertificate`, which fill `Fields` and `Findings`), `sfn` (definition/status/role via `DescribeStateMachine` — the ARN survives a redeploy, so caching would serve a stale definition exactly while an operator watches a deploy), `lambda` (`GetFunction`), `ec2` (`DescribeInstanceAttribute` user data, base64/gzip-decoded), `sns` (`GetTopicAttributes`), `s3` (`GetBucketPolicy` + `GetBucketCors` + `GetBucketLifecycleConfiguration`). Both caches are replaced with fresh instances by `session.Session.Rotate()` so entries from a previous account cannot leak into the next.

---

## Child Views

Child views are drill-down lists from a parent resource (e.g., IAM Role → Role Policies).

```go
// core/domain/contracts.go (core/resource/types.go aliases it)
type ChildViewDef struct {
    ChildType         string               // "role_policies"
    Key               string               // trigger key: "enter", "e", "L" or "R"
    ContextKeys       map[string]string    // fetcher params from parent
    DisplayNameKey    string               // field to show in title
    DrillCondition    func(Resource) bool  // optional predicate; when non-nil, drill is allowed only when true. nil = always drill. Example: SFN Executions, where Express state machines have no execution history
    DrillBlockMessage string               // flash text shown when DrillCondition returns false
}
```

**ContextKeys** resolution:
- `"ID"` → parent `Resource.ID`
- `"Name"` → parent `Resource.Name`
- `"@parent.x"` → parent view's `ParentContext["x"]` (for nested chains)
- anything else → `Resource.Fields[key]`

When triggered, `messages.EnterChildView` is emitted. `handleEnterChildView` (`internal/tui/app_screens.go`) passes it to `Core.HandleEnterChildView`, which returns a `PushScreen` intent and a `TaskKindFetchChildResources` task. The task calls the child type's `PaginatedChildFetcher` with the resolved parent context.

---

## Caching Layers

The app has four distinct caches plus one enrichment-visibility state store:

The row-store unification (task #17) landed: every in-memory per-type row copy — Wave-1 probe retention (`ProbeResources`/`ProbeTruncated`), the list cache (`ResourceCache`), lazy related adds (`LazyResourceCache`), and the controller-side row mirror — collapsed into the single `session.RowStore`. Those maps are gone; a type's rows live in exactly one entry regardless of which lane wrote them.

One session field is deliberately EXEMPT from `Rotate()`'s clean-slate rule: `Session.SweptPairs` (v3.51.0) memoizes, per `profile--region` pair, that the availability sweep ran to COMPLETION this process lifetime — switching back to an already-swept pair skips the full re-probe (the menu seeds from the disk cache that sweep wrote), an interrupted sweep is not memoized, and `Ctrl+R` on the main menu clears the current pair's memo to force a re-sweep. It is the only cache-adjacent state that must survive profile switches by design.

| Cache | Location | Scope | Invalidation |
|-------|----------|-------|-------------|
| **Disk availability cache** | `core/cache/` | Persisted at `~/.a9s/cache/<profile>--<region>/` — one directory per pair, one YAML file per resource type (`<shortName>.yaml`). Each pair element is percent-escaped by `cache.EncodePathElem`, injectively — no encoded element contains `--`, starts with `-` or ends with `-`, so the first `--` is always the separator and `team/a` and `team_a` can never share (or overwrite) one directory. Ordinary names pass through unchanged. There is no fallback to the older, non-injective sanitized layout: that name is shared by every pair it collapses, so a pair whose name needs escaping starts cold once rather than inheriting another pair's rows | No TTL by contract (C1: cached content renders stale-marked and is re-verified on sight); each type's file replaced atomically via temp+rename, and a commit older than the last one committed for that file is skipped rather than landing last |
| **Row store** | `session.Session.RowStore` (owned by `runtime.Core`) | In-memory `map[string]session.TypeRows` — one entry per canonical resource type | Cleared on profile/region switch via `session.Rotate()` |
| **Related cache** | `session.Session.RelatedCache` | In-memory LRU with fixed capacity | Cleared on `Rotate()`; entry deleted on Ctrl+R |
| **Detail-enricher caches** | Feature-specific caches on `session.Session`, delivered to enrichers via `*awsclient.DetailEnrichmentCtx` (`PolicyDocumentCache`, `DetailDocCache`); `PolicyDocumentCache` is also wired into `*ServiceClients` for the IAM Wave 2 verdicts | In-memory, session-scoped | Rotated by `session.Rotate()` on profile/region switch; refresh bypasses the read via `SkipCache`, and a refresh of `policy`, `role`, `role_policies`, `iam-user` or `iam-group` replaces `PolicyDocumentCache` |
| **Enrichment visibility state** | `EnrichmentRan`, `EnrichmentTypeGen`, `EnrichmentTruncatedIDs`, `EnrichmentGen` on `session.Session` (Wave 2 progress/control); per-resource findings are folded into `resource.Resource.Findings` on cached rows — see "Wave 2 findings (where they live)" above | In-memory, session-scoped | Cleared per-type on Ctrl+R rerun start; cleared entirely on `Rotate()` |

**Disk availability cache** (`core/cache/cache.go`): Tracks which resource types have resources, their counts, issue counts, and render-sufficient row snapshots. Loaded on startup to instantly grey-out empty types, show issue badges in the main menu, and seed list screens with real rows before any live fetch. Layout: one directory per profile+region pair (`<cache root>/<profile>--<region>/`) containing one self-contained YAML file per resource type (`<shortName>.yaml`) — C7: per-type files, no merge logic. A file named after a type's alias (`rds.yaml` for `dbi`) is canonicalized once, at load, counts and rows together, with the canonically-named file preferred when both exist; `TypeFile.Population()` is the single accessor for how many resources the file knows the type has (its `Count`, which may exceed the rows it stored). Each file is a `TypeFile{Version, HasResources, Count, Exact, Issues, IssuesKnown, IssuesTruncated, Rows, SavedAt}`; `Rows` carry `{ID, Name, Fields, Findings, FindingFirstSeen}`. The schema is v4 (`cache.SchemaVersion`): v4 stores each value of a kind in its machine form (see "A column declares the kind of its value"). `LoadDirIn` reads this version only; a file of any other version holds values in another form and is skipped, so its type is fetched again. The `IssuesKnown` bool distinguishes "probed and found zero issues" from "not yet probed" (both unmarshal as int 0 without this flag). There is deliberately NO TTL ([`design/cache-requirements.md`](design/cache-requirements.md) C1): arbitrarily old rows may render, stale-marked, while re-verification runs in the background. When caching is enabled (not `--no-cache`), per-type files are saved after Wave 1 probes complete and again after Wave 2 enrichment completes (atomic temp+rename per file), so enriched findings persist across restarts; `Core.SaveAvailabilityCache` (`core/runtime/probes.go`) skips a type's write entirely when the counts-only scalars are unchanged against the existing on-disk entry. When `--no-cache` is active, the save lanes are no-ops.

**Row store** (`core/session/rowstore.go`): The single source of truth for every cached resource-list row the session has observed. One `TypeRows` entry per canonical short name carries: `Rows` (immutable once stored — every change produces a new slice, so snapshots can never be invalidated by a later write), `Pagination` (nil is never exact — conservatively treated as truncated, C5), `TotalCount` (may exceed `len(Rows)`), `Origin` (`disk|probe|fetch` — which lane last accepted a rows-carrying write), `Partial` (sparse `FetchByIDs` lazy adds; a full observe clears it — full-beats-partial — and a sparse add never downgrades a full entry), `Gen` (increments on every accepted write; `Gen != 0` makes "observed empty" first-class, distinct from "never observed"), and `ViewState` (filter/sort/cursor/h-scroll, so a warm re-entry restores the exact view the user left). Writes go through `Observe` (full rows), `ObservePartial` (sparse adds), `ObserveCount` (counts-only — never touches rows), and `Amend` (copy-on-write content mutation — the enrichment fold and finding patches apply exactly once, here); reads are defensive-copy `Snapshot`/`SnapshotAll`. **The store copies rows across its boundary in both directions**: `Observe`/`ObservePartial` clone on ingress and on every return path, and `Amend` hands `fn` a copy rather than making copy-on-write each caller's responsibility. This is a locking contract, not tidiness — the caller holds its rows under the controller mutex and the store holds the same `TypeRows.Rows` under `RowStore.mu`, so one shared backing array would have two independent locks, and an `append` into spare capacity on either side would mutate the other's content with no `Gen` bump. The clone depth is `cloneRows`' — see its doc comment for exactly which reference-typed fields of `resource.Resource` are copied and which are deliberately shared. It is the same per-row copy `Snapshot` has always paid on reads, now also paid on the write paths, which previously did none. Reconciliation rules: appends dedup by ID; a disk seed never overwrites a live probe/fetch observation — keyed on `Gen`, not on row count, so a live observation of an empty population outranks the seed too. The store is pair-scoped — `Rotate()` clears it on profile/region switch (C9).

The legacy accessor names survive on `runtime.Core` as store-backed views: `Core.ResourceCache(rt)` reports a hit only for a FULL, `OriginFetch` entry — this gates navigation's cache-hit promotion (a probe- or disk-origin entry seeds the list but still verifies with a live fetch, per C1: cached content renders before any AWS activity, then is verified); `Core.LazyResourceCache(rt)` reads `Partial` entries; `Core.AnyOriginResourceCache(rt)` serves related-navigate's any-origin (full-lane) cache hits; `Core.AnyLaneResources(rt)` returns a type's rows from EITHER lane (full or `Partial`) and is the render-time row source for a related-**filtered** list — the `RelatedIDSet` scopes it, so surfacing the lazy/by-ID `Partial` lane is safe and a cache-hit filtered list renders without a fetch on both the TUI and the web (`Controller.seedRelatedExactRows`, the single seed both renderers share).

**Per-screen views**: the headless controller's `ListState.Rows` is a per-screen VIEW adopted from the store's accepted rows for the canonical top-level list — the store reconciles, the screen adopts, and `ListState.RowsGen` pins the store generation the rows were adopted at. Child, related, and filtered screens stay screen-local (the C6 scope boundary) — their rows never route through the store.

**Fetch provenance** (`messages.FetchProvenance`) is what enforces that boundary. Every fetch lane — canonical list, related-filtered drill, `FetchByIDs`, child list — emits the same `messages.ResourcesLoaded`, so the message alone cannot say whether its rows are a canonical full replace or a scoped subset; `core/app`'s `handleResourcesLoadedEvent` — the one writer of that store for a delivery — admits a write only when `msg.Provenance.CanonicalList()`. The zero value is `FetchProvenanceUnknown` and `CanonicalList()` reports **false** for it, so a lane added later that forgets to declare provenance under-populates the store rather than corrupting it — the failure a test catches, not the one that reaches disk. `ProvenanceForContinuation` classifies `KindFetchMore` continuations from the parent context for both the executor and the TUI adapter; the two lanes share it because independently-written classifiers are how they drift apart.

Provenance gates the screen lane too, in `handleResourcesLoadedEvent`: a screen match on `ResourceType` alone is not enough, because a canonical top-level list screen and a by-ID/filtered/child result can share a type. When a canonical screen matches a result whose provenance is not canonical, the screen is skipped and the top-down stack scan **continues** rather than returning. Continuing is load-bearing, not defensive: every by-ID/filtered/child navigation pushes its own screen on top of whatever it navigated from, so a non-canonical result's true target is always further down the stack whenever it is still open — returning early would swallow the message and strand that screen. Once the scan is exhausted the result is dropped, which is correct: a screen that has already popped has no rows left to apply it to. There is no controller-side row mirror; field updates and finding patches reach every screen through the store's `Amend`. List body rendering is memoized, not rebuilt per frame: `buildListBody` (`core/app/list_body.go`) keeps a per-`ListState` memo invalidated only when `rowsVersion` (bumped on every content-changing row mutation), filter, attention-only toggle, sort column/direction, or the enrichment generation changes.

**One save lane**: every per-type disk save goes through `Core.SaveTypeRows` (`core/runtime/probes.go`), which takes the `session.Pair` the save was prepared for — the chokepoint drops it when the operator has since switched pairs, so a queued save can never write one account's rows into another's directory (C9) — resolves save columns via a view-config-aware resolver injected with `SetSaveColumns`, and hands the rows to `reconcileTypeFile` — the on-disk reconciliation rules ([`design/cache-requirements.md`](design/cache-requirements.md) C5/C6a/C6b, including the exact-authoritative shrink) are reachable from exactly one chokepoint (the former sweep/list two-materializer split persisted different field sets for the same row under user-reordered columns).

**Two rules decide which of two writes to the same type file wins, and they answer different questions.** Within one session, ordering is decided by preparation sequence: `Store.PrepareSave` stamps each `WritePlan` with the next number for its target path, and `CommitSave` refuses a plan older than the last one already committed, so a plan suspended between preparation and commit can never land its staler state on top of a newer plan's. Preparation runs under the session pair lock and does nothing but that stamping: the deep copy the encode needs and the encode itself both happen in `CommitSave`, after the lock is released and straight into the temp file. They used to run under it, and a six-thousand-row type file takes 60ms to encode — one reader per flush waited the whole of it for a snapshot, which is a key press the operator watches the app not answer. Across sessions there is no sequence to compare — the file on disk was written by a process that is gone — so `reconcileTypeFile` decides by content instead: a rows-carrying write that is itself truncated, shallower than what is stored, and whose IDs are a subset of the stored rows is a shallower page of the same list, and it keeps the stored rows (`rowIDsAreSubset`; `Count`/`Exact` still advance per C5). The two live in one place each and are not interchangeable: sequence cannot rank a stored file against this session's first write, and the subset test cannot tell two writes of this session apart, since both would look like refreshes of each other. An exact write is never subject to the subset rule — an exact row set is proof of the live population, including a deletion that makes it a strict subset.

The single availability-count producer is `Core.SaveAvailabilityFromRows`: it derives every type's count, truncation and issue badge from `RowStore` and hands them to `SaveAvailabilityCache`. Both persistence lanes — the sweep's completion save and the menu-badge writer behind the exact-total sync-back — go through it, so the file records one answer. The menu lane used to freeze a clone of the menu's own five maps and write from that, which made the rendered menu a second, older source of truth for the same file.

The numbered rules above (C1, C5, C6, C9) are the cache contract in [`design/cache-requirements.md`](design/cache-requirements.md).

**Related cache**: LRU mapping `"resourceType:resourceID"` → related check results. Avoids re-running related checks when re-entering a detail view for the same resource.

**Enricher caches**: Caching is optional, not automatic. The default is no cache. When an enricher does cache, it should use a session-scoped, feature-specific cache on `session.Session` and reach the enricher through `*awsclient.DetailEnrichmentCtx`, so cache lifetime matches session lifetime and is rotated by `session.Rotate()`. Examples: the policy document enricher (`PolicyDocumentCache`, keys `managed:<policyArn>` / `inline:<roleName>/<policyName>`) and the CloudFormation template enricher (`DetailDocCache`, version-keyed `cfn:<stackId>:<lastUpdatedUnixSeconds>`). An explicit refresh sets `SkipCache`, bypassing the cache read while still writing the fresh result back.

---

## Config System

### View Configuration

Each resource type has configurable list columns and detail field paths:

```yaml
# ~/.a9s/views/ec2.yaml
list:
  Name:
    key: name
    width: 24
  Instance ID:
    key: instance_id
    width: 20
detail:
  - InstanceId
  - { path: State.Name, label: State }
  - InstanceType
```

`list` is a mapping keyed by column title. `detail` is a sequence of paths or `{path|key, label}` items.

**Loading chain** (`config.Load()`):
1. `<configDir>/views/{shortname}.yaml` (user global config)
2. `.a9s/views/{shortname}.yaml` (per-project CWD overrides)

The base config directory defaults to `~/.a9s/` but can be overridden via the `A9S_CONFIG_FOLDER` environment variable (`core/config/config.go:ConfigDir()`).

Missing configs fall back to the built-in defaults: the detail fields from `core/config/defaults_*.go` (one file per service category) and the list columns from the type's catalog literal. An item of a generated file that still matches its recorded hash follows them too (see "A generated view file records what was generated, item by item").

**Column Path vs Key:**
- `Path` — dot-notation SDK struct field path resolved by reflection (e.g., `"State.Name"`)
- `Key` — pre-extracted `Fields` map key populated by the fetcher (e.g., `"lifecycle"`)

A column has one source. A built-in column that a fetcher fills names its `Key` and no `Path`; a column with no producer names only a `Path`. When an operator's column names both and the key is one the type produces (`ResourceTypeDef.Produces`: its `FieldKeys`, its Wave 2 `IssueEnricherFieldKeys`, its `FieldAliases`), the cell reads the key alone, so a Wave 2 value such as the role's `last_used` is never shadowed by a struct member the list call leaves empty. `ResourceTypeDef.ReadsPath` is that rule, and the cell, the render-time `MaterializeListFields` and the save lane all ask it, so neither materializer writes a produced key from the struct.

**The row's struct types are declared.** `ResourceTypeDef.RowTypes` lists every struct a list row of the type carries as its `RawStruct`. Three readers use it: `cmd/refgen` writes `views_reference.yaml` from it, one block per catalog type, so the reference names exactly the paths a row can hold; `config.ColumnFilled` asks `ResourceTypeDef.CellPath`, which accepts a path only when it resolves to a scalar on one of those types without crossing a list or a map; and the load report names a column whose path resolves on none of them (`ec2.yaml: column "X" reads path "Y", which names no value of the row ec2 stores`), while the operator's file stays in use.

**What the list call leaves out is declared.** `ResourceTypeDef.ListOmits` names the members of the row struct that the type's list call never returns (IAM `ListRoles` omits `PermissionsBoundary`, `RoleLastUsed` and `Tags`). The demo fakes answer the list call through `listAnswer`, which clears those members, so the bench cannot show a value production never lists. The detail of role, iam-user and policy reads the item again through its Get call (`detailEnrichSpec.answer`) and takes from that answer exactly the `ListOmits` members (`takeOmitted`); every other member is the one the row listed, so the row and its detail agree. The answer is cached in the session detail cache beside the payload (`answerKey(listType, id)`) and read again on an explicit refresh. The cache key and the fetch of the payload take the answer itself, not the listed item: a read that depends on a member asks for what the item is now. The policy detail is uncached in the engine and reads `GetPolicy` on every open; its document is the one of the default version that answer names, labelled with it, read through `PolicyDocumentCache` by policy and version. A denied Get call is the same as any denied detail read: the row keeps its listed struct and the failure is flashed.

### Theming

Styles live in `internal/tui/styles/`. The default theme is Tokyo Night Dark. Themes are YAML-configurable via `<configDir>/themes/*.yaml` (same `A9S_CONFIG_FOLDER` override as views). `ApplyTheme()` replaces the active theme and reinitializes all `lipgloss.Style` vars. `NO_COLOR` env var disables all colors.

---

## Demo Mode

`./a9s --demo` runs with synthetic fixture data — no AWS credentials needed.

**Architecture:**
- `core/demo/fixtures/` — per-service Go files returning hardcoded SDK response objects
- `core/demo/fakes/` — per-service fake API implementations backed by fixtures
- `core/demo/transport.go` — fake HTTP transport for STS (the only service without a typed fake interface)
- `demo.NewServiceClients()` wires fakes into a `*aws.ServiceClients` struct

Wave 2 enrichment runs against the fakes as it does against AWS; the `isDemo` flag only keeps console links from being opened, since the demo resources exist in no account.

**Fixtures are copied for every reader.** Each fixture set is built once and every `New<Service>Fixtures()` call returns a deep copy of it (`shared` in `core/demo/fixtures/shared.go`), so a fake, a fetcher or a test that writes into what it was handed writes into its own copy. The `tests/unit` `TestMain` takes a copy of every set and of the exported fixture variables before the run (`fixtures.MutationCheckForTest`) and fails the binary when any of them differs afterwards: a write that bypassed the copy would otherwise change what every later test reads.

Demo mode is the primary way to develop and test the TUI without AWS access.

---

## Web Mode (internal-only)

`./a9s --web` (or `A9S_MODE=web`) runs an HTTP server instead of the TUI — unpublished for now, internal-only.

**Architecture:**
- `core/web/` — `server.go`, `handlers.go`, `render.go`, `construct.go`, plus `templates/` and `static/`
- The server renders the same headless-controller state (`core/app.Controller`) the TUI consumes — list/detail/menu/cost bodies are produced once in `core/app` and adapter-rendered per surface
- `--web-addr` sets the listen address; `--web-allow-reveal` gates secret reveal over HTTP
- Integration coverage lives in `tests/integration/web/`; snapshot-driven e2e in `docs/testing/snapshot-web-e2e.md`

---

## App Lifecycle

```text
main.go → parseFlags → tui.New(profile, region, opts...)
```

**`New()` (synchronous constructor):**
- Builds the root `Model` with profile, region, key bindings
- Seeds the main menu as `stack[0]` (the menu is always present)
- Loads `ViewsConfig` from disk
- Creates `appCtx`/`appCancel` for graceful shutdown
- Bootstraps `runtime.Core` (`runtime.Bootstrap`) — its `session.Session` carries the `RowStore`, `RelatedCache`, and generation counters — and wraps it in the headless controller (`app.New(core)`)
- Applies all options (`WithClients`, `WithNoCache`, etc.)

**`Init()` (first Bubble Tea message):**
- If `m.core.PreSuppliedClients() != nil` (demo/test): emits a synthetic `ClientsReady` immediately
- Otherwise: emits `InitConnect{Profile, Region}` to start the async AWS connection, and loads the disk availability cache in the same batch so the cached menu renders before the connection settles

**`ClientsReady` handler** (`handleClientsReady` in `internal/tui/app_session.go`, logic in `Core.HandleClientsReady`):
- Stores the clients on `session.Session` (`s.Clients`)
- If the `-c` flag was set (e.g., `--command ec2`) and the menu is still the only screen, opens that resource type once
- Normal (cached) path: dispatches `TaskKindFetchIdentity` for the status bar and `TaskKindLoadAvailCache`. The `-c` navigation waits until the cache seed has landed
- noCache/demo path: skips the identity fetch and dispatches `TaskKindDemoPrefetchCounts` (`Core.DemoPrefetchCounts`) instead

**Options** (`internal/tui/app_options.go`):
- `WithClients(c)` — pre-supply AWS clients (used by demo mode and tests)
- `WithNoCache(true)` — disable disk cache persistence (availability counts still come from `Core.DemoPrefetchCounts`)
- `WithIsDemo(true)` — mark session as demo mode (console links are not opened; set by `--demo` CLI bootstrap). `--demo` supplies the fake clients and nothing else: whether the app keeps a disk cache is `--no-cache`'s answer there as everywhere else, so `./a9s --demo` runs the cache-load-then-sweep chain an installation runs, which is the path the menu's issue badges are written on. The demo smoke scripts point `A9S_CONFIG_FOLDER` at a temp directory of their own so a smoke neither reads nor leaves anything in the operator's cache.
- `WithProfileForTest(p)` — override the profile string (used in tests to set a specific profile without live AWS)
- `WithRegionForTest(r)` — override the region string (used in tests to set a specific region without live AWS)
- `WithCommand("ec2")` — open directly to a resource type on startup
- `WithActiveTheme(name)` — set the initial active theme filename for the theme selector (from the `theme` key in `config.yaml`; there is no CLI flag)

---

## Extension Guide

Everything a resource type does is declared on ONE `catalog.ResourceTypeDef` struct literal. There is no `Register*` call and no feature-wiring `init()` anywhere — `make verify-zero-init` fails the build if one appears.

### Adding a New Resource Type

1. **Write the catalog literal** — one `catalog.ResourceTypeDef` entry in the matching `core/aws/catalog_<category>.go` file (see the category table above; e.g. the `"ec2"` literal in `catalog_compute.go` is the reference example). Everything is a struct field on the literal:
   - identity/display: `Name`, `ShortName`, `Aliases`, `Category`, `Columns`
   - `Color` — REQUIRED; findings-first classification (see Issue Counting & Attention Filter)
   - `Fetcher` — the Wave 1 paginated fetcher (wrapped via `fetcherWithClients`); add `FetchByIDs` when other types' related pivots target this type (lazy adds)
   - `Wave2` — `IssueEnricher{Signals: ..., Priority: ...}` when the type has hidden issues behind extra API calls; omit for none; declare `IssueEnricherFieldKeys` for any `Fields` keys the enricher writes via `FieldUpdates`
   - `Related` — the right-column pivots. ⚠️ Governed by [`related-resources.md`](./related-resources.md); every entry needs an AWS API field citation or documented DevOps workflow reason
   - `Findings` — the declarative `FindingDef` table: `{Code, Phrase, Severity, Source}` for every Wave 1 and Wave 2 finding the type can emit
   - `Navigable`, `Children`, `Reveal`, `DetailEnrich`, `CloudTrailKey`, `Augment` — as needed
2. **Implement the fetcher** in `core/aws/<shortname>.go`, returning `resource.Resource` values with meaningful `ID`, `Name`, `Type`, `Fields`, `RawStruct`, and Wave-1 `Findings` (the legacy `Status`/`Issues` string fields no longer exist on the model — see §Resource Model). If the fetcher makes per-item describe calls, adopt the honest-degradation contract (`DetailsDeniedFindingDef` — a listed resource whose describe is denied stays as a `details denied` row; see §Wave 2 Issue Enrichment Pipeline).
3. **Add the detail fields** in `core/config/defaults_<category>.go` — the list columns are the literal's own `Columns` and need nothing here — then regenerate the on-disk views (`go run ./cmd/viewsgen/`).
4. **Add demo fixtures and fakes** — `core/demo/fixtures/<shortName>.go` (graph-connected, shared by demo mode and tests) plus the typed fake in `core/demo/fakes/`.
5. **Add tests** in `tests/unit/`: fetcher-level tests (narrow interface mocks) and TUI-level behavior tests (demo fakes). The catalog conformance gates (`tests/unit/architecture_conformance_test.go`, `qa_color_findings_conformance_test.go`) pick the new literal up automatically.

### Adding a Child View

1. Define a `ChildViewDef` in the parent literal's `Children` field, and the child-type entry (with its `ChildFetcher`) installed via `catalog.SetChildTypes`.
2. Implement the `PaginatedChildFetcher` in `core/aws/`.
3. Ensure the parent resource exposes the `ContextKeys` required by the child fetcher (`ResolveChildContext` resolves `"ID"`, `"Name"`, `"@parent.x"`, and `Fields` keys).
4. Add demo data and a navigation test that drives the real root model.

### Adding an Enricher

Both enricher kinds are catalog struct fields — `Wave2` for background issue enrichment, `DetailEnrich` for on-demand detail enrichment. Tests may override them per-test via `awsclient.SetWave2EnricherForTest` / `resource.SetDetailEnricherForTest` (with the matching cleanup); production code never registers anything.

1. Keep the base list/detail fetch path fast; defer expensive or optional data to the enricher.
2. Make the enricher idempotent and safe to re-run.
3. Ensure stale results are rejectable by generation plus resource context (Wave 2 results carry the `Gen` + `TypeGen` dual guard; detail enrichment carries `enrichGen`).
4. A Wave 2 enricher returns `IssueEnricherResult{TruncatedIDs, Findings, AttentionDetails, FieldUpdates}` — findings only, no counts and no cut flag; the badge is recomputed centrally by `IssueCount`. Every emitted `Finding.Code` must have a matching `FindingDef` row in the literal's `Findings` table.
5. If the enricher caches, use a session-scoped cache on `session.Session` reached via `*awsclient.DetailEnrichmentCtx`, and document its scope and invalidation rules.
6. Add tests for success, error, stale-result rejection, and cache invalidation paths.

---

## Test Architecture

### Philosophy

Tests verify **behavior**, not implementation. A test should assert on what the user sees (rendered output, message flow) or what the function returns, never on internal state.

### Directory Layout

Unit tests live in two layers:

- `tests/unit/` — **black-box behavior tests** (package `unit`). The bulk of the suite: they exercise the app through its public surfaces — fetcher functions, the root `tui.Model`, the headless controller — and assert on rendered output or returned values. Run via `make test`; `make test-race` adds `-race`.
- **In-package white-box tests** — ~39 `_test.go` files colocated with the code they test, under `core/app`, `core/runtime`, `core/aws`, `core/session`, `internal/tui`, and `internal/tui/views` (e.g. `core/runtime/handlers_availability_test.go`, `internal/tui/views/coverage_topup_whitebox_test.go`). They cover unexported behavior that has no public seam — internal reconcilers, whitebox regression pins, coverage top-ups. `make test`/`make test-race` run both layers (`go test ./...`).
- `tests/integration/` — gated by `//go:build integration`. Run manually with specific flags.

**Where a new test belongs**: default to a black-box test in `tests/unit/` — if the behavior is observable through a public surface, test it there. Add an in-package white-box test only when the logic is unexported and cannot be exercised meaningfully through the public surface.

### Test Categories

**Fetcher tests** (`aws_*_test.go`):
Test the data transformation layer. Given a specific AWS API response, verify the fetcher returns the correct `[]resource.Resource` with expected fields.

```go
// Pattern: narrow interface mock → call real fetcher → assert on output
// mockEC2Client (tests/unit/mocks_test.go) implements
// awsclient.EC2FetchInstancesAPI: DescribeInstances + DescribeInstanceStatus.
func TestFetchEC2_ParsesFields(t *testing.T) {
    mock := &mockEC2Client{output: &ec2.DescribeInstancesOutput{ /* ... */ }}
    result, err := awsclient.FetchEC2InstancesPage(context.Background(), mock, "")
    // Assert on result.Resources[0].Fields["instance_id"], .Findings, etc.
}
```

**View behavior tests** (for example `app_enrich_test.go`, `tui_root_test.go`):
Test the full message-driven flow. Construct a real `tui.Model`, drive it with messages, assert on rendered output.

```go
// Pattern: create app → send messages → assert on View() output
app := tui.New("demo", "us-east-1",
    tui.WithClients(demo.NewServiceClients()),
    tui.WithIsDemo(true),
    tui.WithNoCache(true),
    tui.WithProfileForTest(demo.DemoProfile),
    tui.WithRegionForTest(demo.DemoRegion))
m, _ := rootApplyMsg(app, tea.WindowSizeMsg{Width: 120, Height: 40})
m, _ = rootApplyMsg(m, messages.Navigate{
    Target:       messages.TargetResourceList,
    ResourceType: "ec2",
})
content := stripANSI(rootViewContent(m))
if !strings.Contains(content, "expected text") {
    t.Error("...")
}
```

**QA story tests** (`qa_*_test.go`):
The most numerous category. Follow a helper-then-story pattern: `newXxxListModel(t)` navigates the demo app to the relevant view and loads fixture data, then individual test functions assert on specific rendered content (column headers, row data, ANSI color presence, key navigation effects).

**Design contract tests** (`*_design_contract_test.go`):
Build a demo app, inject a hand-crafted resource, assert rendered output matches known golden content.

**Config round-trip tests**:
Load `ViewsConfig`, render a detail model, assert field paths and column definitions survive the round-trip through rendering.

### Mock Patterns

Two mock layers serve different purposes:

| Layer | Location | When to Use |
|-------|----------|-------------|
| **Interface mocks** | `tests/unit/mocks_test.go` | Testing a single fetcher function in isolation |
| **Demo fakes** | `core/demo/fakes/*.go` | Testing TUI behavior — full app wired together |

**Interface mocks** are minimal: small structs with `output` + `err` fields. Each implements the narrow AWS API interface a fetcher takes (e.g., `EC2FetchInstancesAPI`). Use when testing data transformation in a fetcher.

**Demo fakes** are rich: they simulate pagination, relationships, multi-method API surfaces, and are backed by realistic fixture data. Use when you need the whole app wired together (e.g., testing view navigation, enrichment flow, related checks).

### Test Helpers

| Helper | File | Purpose |
|--------|------|---------|
| `stripANSI(s)` | `helpers_test.go` | Remove ANSI escape codes for plain-text assertions |
| `rootApplyMsg(m, msg)` | `tui_root_test.go` | Apply a message to the root model, return (model, cmd) |
| `rootViewContent(m)` | `tui_root_test.go` | Render the root model's view |
| `newDemoColdCacheApp(t)` | `testhelpers_demo_harness_test.go` | Create a demo app with cold cache |
| `buildResource(...)` | `helpers_external_test.go` | Construct a `resource.Resource` for tests |
| `configForType(name)` | `helpers_external_test.go` | Load ViewsConfig for a specific type |

### Writing New Tests

1. **Test behavior, not implementation** — assert on what the user sees or what the function returns
2. **Use demo fakes for TUI tests** — `tui.New("demo", "us-east-1", tui.WithClients(demo.NewServiceClients()), tui.WithIsDemo(true), tui.WithNoCache(true), tui.WithProfileForTest(demo.DemoProfile), tui.WithRegionForTest(demo.DemoRegion))`
3. **Use narrow interface mocks for fetcher tests** — one mock per AWS API method
4. **Always `stripANSI` before string assertions** — rendered output contains escape codes
5. **Clean up registries** — use `t.Cleanup(func() { resource.CleanupDetailEnricherForTest(...) })` after `resource.SetDetailEnricherForTest(...)`; detail enrichers are otherwise catalog-declared (`DetailEnrich` field), not registered
6. **If an enricher caches, test session scoping** — different `ServiceClients` instances must get independent caches automatically. If an enricher does not cache, no cache cleanup should be required.

### Integration Tests

Gated by `//go:build integration`. Two modes:
- **Demo integration** — uses `demo.NewServiceClients()`, no real AWS. Tests full boot sequence including `Init()` and message propagation.
- **Live AWS integration** — requires `A9S_CT_PROFILE=<profile>`. Tests real API calls against a live AWS account.

Run: `A9S_CT_PROFILE=<profile> go test -tags integration ./tests/integration/ -run TestName -count=1 -v -timeout 1800s`

### Diagnosing Concurrency Defects: Call Ledger and Trace Stream

Two off-by-default, zero-cost-when-disabled facilities make detail-operation concurrency invariants (the same AWS operation fetched twice while one logical operation is in flight; a stale async result silently accepted) mechanically checkable instead of something a reviewer has to re-derive from reading code.

**Wire** (`core/app/apptest/wire.go`) — `apptest.NewWire(fakes...)` returns the client set `CreateServiceClients` builds, with fakes in AWS's place, so a test drives the join production has in the path of every call. `Wire.Sent()` is every call that left the clients, with its operation, pass and input; `Wire.Repeated()` is each read one pass sent more than once. `TestT261One_AnOpenSendsNoEqualReadTwice` opens every demo row of every type with a detail or related defs over it; a type that must repeat a read is listed there with the operation and the reason.

**Trace stream** (`core/trace`) — a process-wide JSON-lines event stream covering four moments: a detail operation beginning (`core/runtime.Core.BeginDetailOperation`), an AWS call (executed, or served with the answer of an equal one), a cache read/write in the on-demand enrich engine (`core/aws/detail_enrich_engine.go`), and a result fold's accept/reject decision (`core/app/handle.go`). Off by default — `trace.Enabled()` is a single atomic bool read, checked before any event field is even built. Enabled by `cmd/a9s --trace <path>`, or directly in a test via `trace.Enable(io.Writer)` / `trace.EnableFile(path)`. Always writes to a file (or whatever `io.Writer` a test supplies) — never `os.Stdout` — so it can run alongside a live TUI session without corrupting the rendered frame.

### Deterministic Interleaving Harness

The call ledger and trace stream let a test observe one specific run. Neither helps write the test in the first place: the defect shape found repeatedly in the detail-operation orchestration layer is "action B lands while action A is still in flight" — a refresh completing before an earlier open's enrichment, a related-check batch resolving after a newer operation has already superseded it — and an example-based test ("given this state, this action produces that output") never enters that space, because it drives one action to completion before starting the next. `core/app/apptest` makes the interleaving itself the thing under test.

**The scheduler seam.** `Controller.ExecuteOne(ctx, req)` is the single per-task unit — resolve the task's dispatch snapshot, run it through `Core.ExecuteTaskAt`, fold any resulting event through `Handle` — that both production draining (`DrainSyncContextProgress`, which always steps `pending[0]`) and `apptest.Scheduler.Complete(i)` call. A test builds a `Scheduler`, `Submit`s the tasks a user action spawned, and calls `Complete` at whatever index it chooses — including completing a task an earlier action spawned strictly after a later action's own tasks have already completed, the exact ordering `DrainSync*` can never produce. Production gains no scheduler-awareness branch: the FIFO drain loop and the test-chosen order are two callers of the same extracted step, not two code paths.

**The explorer.** `apptest.Explorer` enumerates every legal interleaving of a fixed `[]Action` script against the completion order of the tasks those actions spawn, and runs each one to quiescence against its own fresh `Controller`:

```go
explorer := &apptest.Explorer{
    NewController: newDemoController,
    Actions: []apptest.Action{
        {Name: "open(ec2/i-1)", Run: openDetail},
        {Name: "refresh", Run: refresh},
    },
    Check: func(vs app.ViewState, pending []runtime.TaskRequest, events []trace.Event) error {
        return apptest.NoOrphanLoadingRelated(vs, pending)
    },
}
if f := explorer.Explore(ctx); f != nil {
    t.Fatalf("%s", f) // e.g. "open(ec2/i-1) → refresh → complete(enrich@op1) → complete(related@op2): ..."
}
```

`Explore` returns nil when every interleaving reaches quiescence clean, or a `*Failure` at the first violation whose `Replay` is a directly reproducible sequence ("open(ec2/i-1) → refresh → complete(enrich@op1) → complete(related@op2)") and whose `Err` is whichever invariant fired — the replay string is the point: a failing interleaving must be readable and re-runnable by a human, not just a stack trace from a flaky goroutine race.

**The five invariants**, exported so `Check` (or a hand-driven `Scheduler` test) can call any subset:

- `NoOrphanLoadingRelated` — a detail screen's related-panel row is never stuck `Loading` once no `related-check` task is left in flight to ever resolve it.
- `MonotonicDetailFold` — an accepted enrich/related fold's `OperationID` never regresses across a single Controller's fold history (the acceptance guard actually held, not just claimed to).
- `MonotonicCacheWrites` — a cache write for a given key never lands from an older operation than one that already wrote it (the freshness-guard contract, mechanically checked).
- `NoDuplicateAWSCalls` — `Wire.Repeated()` is empty: no pass of an operation sent an equal read twice.
- `LatchCleared` — a `session.PendingDetailRefresh` entry armed by an explicit refresh is actually cleared by quiescence, not left stuck.

**Single-Controller scoping is a hard rule, not a suggestion.** `TraceRecorder`, `MonotonicDetailFold`, and `MonotonicCacheWrites` all key on `OperationID`, which is per-session (`session.DetailOpGen` restarts at 1 for every fresh `Controller`). `Explorer` constructs a fresh `Controller` per search-tree node, so a `TraceRecorder` wrapped around an entire `Explore()` call accumulates events from many independent op-ID namespaces and reports a violation that is really just two unrelated sessions' numbering colliding — not a regression. Set `Explorer.Trace = true` instead of managing a recorder by hand: the explorer then installs and resets a fresh `TraceRecorder` per replay and passes only that replay's own events to `Check`. Driving one `Scheduler` directly (one `Controller`, one `StartTraceRecorder`) is the other correctly-scoped shape. This was found the hard way — an early smoke-check of the harness itself reported a fold-order violation that turned out to be exactly this cross-session mixing, confirmed clean once the same interleaving was replayed against a single Controller.

**Why `core/app/apptest` is a separate package.** `core/app` already has small, stable non-`_test.go` seams that ship in the binary (`DrainSync`, `testing.go`'s `ApplyResourcesLoaded`) because a test-only file inside the package that other test packages import is an accepted, minimal exception. The interleaving harness is a larger amount of purpose-built machinery with no reason to compile into `cmd/a9s`, so it lives in its own package instead: nothing under `cmd/` or `internal/` imports `core/app/apptest`, which makes its absence from the production binary path a property of the import graph rather than a claim that has to be re-verified by inspection.

---

## Design Decisions

### Why no write operations?

a9s is designed for investigation and monitoring. Write operations are dangerous in a TUI where a single keypress could modify production infrastructure. The CLI and Console exist for mutations.

### Why not use generics for fetchers?

Fetchers return `any` for clients because each AWS service has a different client type. Type assertions happen inside each fetcher. This keeps the registry simple and avoids a complex generic type hierarchy.

### Why `RawStruct` and `Fields` both exist?

`Fields` is fast and sufficient for table columns. `RawStruct` enables deep field extraction via reflection for detail/YAML/JSON views without pre-extracting every possible field.

### Why view stack instead of a router?

The stack model maps naturally to drill-down navigation (list → detail → YAML). Each view preserves its state when covered. Esc always pops back to the previous state.

### Why generation counters?

Async operations (related checks, enrichment) can outlive the view that triggered them. Generation counters (`ConnectGen`, `AvailabilityGen`, `EnrichmentGen`, `DetailOpGen`, `EnrichmentTypeGen`) — all typed `domain.Gen` (`uint64`) after Phase 05a-gens — are incremented on context changes, causing stale in-flight results to be silently discarded.

**Every counter seeds at 1.** This is a correctness requirement, not a style choice. A counter starting at 0 makes the first session's stamps indistinguishable from an unstamped message, so a task dispatched before a profile switch still matches the counter after it — and its result folds into the new session. `ConnectGen` was the one counter left unseeded, which is how a previous account's caller identity, a decrypted secret, and cost data could all surface under the newly-selected profile. Two invariants keep it closed: every counter seeds at 1, and every production dispatch site stamps the live value. The second is enforced mechanically — `tests/unit/event_genstamp_guard_test.go` derives each event's generation field from its own `GenStamp()` method and fails if any production construction site ships unstamped, so a new dispatch site cannot silently reintroduce the gap. Detail-view work (enrichment + related checks) shares the single `DetailOpGen`-derived operation identity (see On-Demand Detail Enhancement) instead of per-concern counters — the earlier split (`RelatedGen`/`EnrichGen`) let the two halves of one user action disagree about freshness. `EnrichmentTypeGen` is a per-type counter for Wave 2: bumped on profile/region switch and on Ctrl+R when the active view is a top-level list with a registered enricher. The dual-generation guard (`Gen` on `EnrichmentChecked` for session-wide staleness, `TypeGen` for per-type rerun staleness) lets multiple types enrich concurrently while rerun invalidation only cancels the refreshed type.

**Every list screen has its own ordering counter.** The session-wide counters answer "is this result from the account and region I am looking at now"; they say nothing about which of two fetches for the same list was requested last. The per-screen counter `listFetchSeq` on `session.Session` (reached through `Core.NextListFetchSeq`) closes that: every list fetch takes the next value for the screen that issued it at dispatch time (`Core.StampListFetchSeq`, called from the Controller's dispatch boundary and from the TUI's, exactly where the dispatch snapshot is stamped), carries it on the task and then on `messages.ResourcesLoaded.ListSeq`, and `Core.ListResultSuperseded` accepts only the newest value handed out. Ordering is one of two questions a result has to answer; the other is WHICH SCREEN asked. Two lists of one type — an AMI's EC2 drill stacked on another drill of the same type — share their type and their lane, so neither the sequence nor the provenance can tell them apart, and a continuation the deeper one is still waiting for lands on whichever is topmost. Every list screen takes a stable instance id when its state is created (`ListState.instance`, session-local and never serialised); every fetch it dispatches carries that id, and the result and the failure carry it back, so a page returns to the screen that asked for it or to nowhere at all. The same id guards the off-lock body build: two screens of one type have equal memo keys whenever their rows, filter and sort agree, so a body built for a screen that has since been popped would otherwise install into the one underneath. The question is asked ONCE per message, at the seam every lane routes a result through (`Core.HandleResourcesLoaded`); its answer, together with the canonical short name it keyed its work by, leaves as a `ListResultVerdict` and is stamped onto the message (`runtime.StampListResult`), so the screen state that applies the result reads what the seam decided instead of deciding again. A superseded message is still delivered to that screen state, which owes the discarded request the retirement of the activity flag it raised — nothing else will ever come to clear it. An on-entry verification overtaken by a Ctrl+R, a load-more or another refresh is discarded whole, whatever its rows look like. This replaced a pair of content heuristics, one on the screen and one in the row store, that guessed staleness from shape: they could recognise only a smaller, still-truncated subset of what was already there, so a superseded result of the same size or an exact one was applied, while a legitimate Ctrl+R reset to page 1 of an already-exact list was discarded. The enrichment-rerun reseed reads the same rule rather than ordering by its own counter: `EnrichmentTypeGen` says which rerun a result answers, never which of two results for the list is newer, and the two disagree whenever the later request is not itself a rerun (Ctrl+R, then `m` before the refresh lands). The counter is keyed by that screen instance and not by the type, which is what lets every lane draw one: a drill's load-more shares the type with the list beneath it, and a shared counter let each supersede the other's requests. A task no list screen issued draws none — there is nothing for it to be ordered against — and an unstamped result (a cache-seed replay) carries no ordering claim and is applied as-is. A screen's counter dies with the screen: an instance is never reused, so once the screen leaves the stack its entry answers nothing and is dropped, which is also what keeps the map from growing by one entry per drill for the life of the session. A failure is the other outcome of the same request and is built beside its success by one seam (`runtime.FetchOutcome.Msg`, the only construction of `messages.APIError` in the tree), so it can never carry a different screen, sequence or lane from the success it replaces — the two used to be hand-built literals side by side, and several sites had drifted. A result that names no screen was dispatched by no screen, so nothing is waiting on it and it reaches none: the by-type scan that used to route those is gone, because two lists of one type share their type and their lane, and returning the topmost of the two was a guess.

**A list result has one apply point.** The list view has no `messages.ResourcesLoaded` case: it renders and handles keys, and every result reaches a screen through the controller, where the sequence is checked. The view used to carry its own copy of the apply and of the auto-open-single-detail branches, unreachable in production because the root `Update` routes the message to its handler first — a second apply point past the check, and a second place for the auto-open rules to drift.

**A re-entered list is re-verified.** Opening a list the row store still holds in full is a cache hit for its rows, never for their freshness: `HandleNavigate` returns the `KindFetchResources` task for that branch itself, so the TUI and the headless controller both seed the retained rows, mark the surface refreshing, and fetch. The task is not synthesised by whichever adapter happens to notice — that asymmetry is what left the TUI treating a re-entry as permanently fresh while the headless lane re-verified.

### Why a separate enricher pattern?

Detail views render from pre-fetched `Fields`/`RawStruct`. Some data (like policy documents) requires additional API calls that are too expensive to make at list-fetch time. The enricher pattern fetches this data on demand when the user actually opens the detail, YAML, or JSON view.

### Why four separate caches?

Each cache serves a fundamentally different access pattern: disk cache survives restarts for instant startup; the session row store is the one in-memory copy of every type's rows (probe retention, disk seed, list cache, and lazy related adds are lanes into it, not separate copies) and enables instant back-navigation; related cache avoids redundant API fanouts; enricher caches prevent repeated expensive single-resource fetches. Collapsing them would conflate invalidation and eviction policies.
