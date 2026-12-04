# Detail View Test Coverage Guide

How to properly cover a resource's detail view + all related resources with tests. Distilled from the ct-events v2.1 test-suite work where shortcuts cost multiple rework rounds.

Target audience: the orchestrator scoping test tasks, `a9s-qa` writing them, humans reviewing coverage claims.

---

## 1. Scope — what "properly covered" actually means

"Detail view covered" ≠ "the tests pass." The user's definition is: **every visible interaction lands on a real resource and you can prove it**.

Six distinct layers must be tested independently. Each layer catches a class of bugs the other layers miss.

| Layer | What it catches | What it misses |
|-------|-----------------|----------------|
| **1. Golden snapshot** — pixel-exact rendered `View()` per case | Layout drift, section ordering, spacing, typography | Navigation, dispatch, resolution |
| **2. Section structure** — assertions about which sections appear, their order, which rows they contain | Missing/extra sections, wrong ERROR hoist position, drop-boring-defaults violations | Rendering bugs, navigation |
| **3. Navigation dispatch** — cursor to a navigable row + enter captures a `messages.RelatedNavigate{TargetType, TargetID}` | Wrong TargetType, wrong TargetID | Whether the TargetID actually resolves to a real resource |
| **4. Navigation resolution** — the dispatched TargetID must exist among the demo rows of TargetType (the type's catalog fetcher run over `demo.NewServiceClients()`) by `r.ID == TargetID` | Fixture drift, ARN→name extraction bugs, missing fixtures | Whether pushing the target view actually produces the right UI state |
| **5. End-to-end navigation** — run the dispatched `tea.Cmd` through the root `Model.Update` and inspect the resulting view stack | Bugs in `handleRelatedNavigate`, child-type resolution, filter propagation | — (this is the deepest layer) |
| **6. Related column coverage** — right-panel rows: counted, deferred (blank, with a `FetchFilter`), proven zero | All right-column behavior | — |

**All six layers are required before claiming full detail-view coverage for a type** — apply the full stack when a type's detail view gets a dedicated coverage push; for smaller changes, cover the layers the change touches. Skipping layer 4 is how "links lead to random resources" bugs ship. Skipping layer 6 is how the right panel breaks silently.

### Current state

Two types have the deepest stack today:

- **ct-events** — golden files `tests/testdata/golden/ctdetail_demo/case_a.txt` … `case_i.txt` (a test compares case D: `ctevent_demo_golden_case_d_test.go`), plus the right-column dispatch/resolution/e2e tests (`ct_events_rightcol_dispatch_test.go`, `ct_events_rightcol_e2e_test.go`, `ctdetail_demo_rightcol_nav_test.go`, `ctevent_demo_invariants_test.go` in `tests/unit/`). Layer 4 looks targets up in `buildFakeResourceCache` (`ctevent_demo_invariants_test.go`), which runs the real fetchers over the typed demo fakes.
- **ec2** — golden sets `tests/testdata/golden/issue140/` and `ec2_related_view/`, plus the end-to-end chains in `tests/unit/ec2_stories_nav_chains_test.go` and `tests/integration/ec2_nav_chain_spec008_test.go`. Layer 4 is proven through the chain assertions on the target view's rendered content rather than a separate fixture lookup.

All other resource types rely on layer-6-style related-panel unit tests plus the integration `scenario_*_visual` tests in `tests/integration/` (backup, dbc, dbc-snap, dbi, dbi-snap, ddb, efs, lt, mwaa, opensearch, redis, redshift, s3, ses, transfer, vpcpeer, and the all-types sweeps), which walk list → detail → related panel per type without golden snapshots.

---

## 2. The fixture alignment invariant

The load-bearing rule that makes everything else work:

> **Every ID referenced inside a demo fixture's event payload (ARNs, keys, IDs) must exist as a real `Resource.ID` in the corresponding target type's fixture set.**

The fixture sets live in `core/demo/fixtures/<service>.go` (`fixtures.New<Service>Fixtures()`). The typed fakes in `core/demo/fakes/` serve them to the real fetchers, and `demo.NewServiceClients()` wires the fakes into a `*aws.ServiceClients`. A target's demo rows are therefore what its catalog fetcher returns over those clients.

Concrete examples from ct-events:
- Event JSON contains `arn:aws:iam::333:user/bob` → the `iam-user` fixture set must have an entry with `ID: "bob"` (the extracted bare name, NOT the full ARN)
- Event JSON contains `requestParameters.bucketName: "prod-logs"` → the `s3` fixture set must contain `ID: "prod-logs"`
- Event JSON contains `keyId: "2f7e9a5b-..."` → the `kms` fixture set must contain that exact UUID

If the extractor produces a different form than the fixture IDs store (e.g. extractor → `bob`, fixture → `bob.smith`), navigation silently falls through to random-list mode. The app "works" in the sense that nothing crashes — it just lies to the user.

### Enforce the invariant with a test

Every navigation test that captures a `messages.RelatedNavigate` MUST also assert that its target resolves. In package `unit` (`tests/unit/`):

```go
// demoTargets returns every demo row of targetType: the type's catalog
// fetcher run over the typed fakes.
func demoTargets(t *testing.T, targetType string) []resource.Resource {
    t.Helper()
    fetch := resource.GetPaginatedFetcher(targetType)
    if fetch == nil {
        t.Fatalf("no paginated fetcher for %q", targetType)
    }
    clients := demo.NewServiceClients()
    rows, err := collectAllPages(func(token string) (resource.FetchResult, error) {
        return fetch(context.Background(), clients, token)
    })
    if err != nil || len(rows) == 0 {
        t.Fatalf("demo rows for %q unavailable (err=%v): fixture missing", targetType, err)
    }
    return rows
}

func assertTargetResolves(t *testing.T, nav messages.RelatedNavigate) {
    t.Helper()
    targets := demoTargets(t, nav.TargetType)
    ids := make([]string, 0, len(targets))
    for _, r := range targets {
        if r.ID == nav.TargetID {
            return
        }
        ids = append(ids, r.ID)
    }
    t.Errorf("TargetID %q not found among demo %q rows. Available: %v",
        nav.TargetID, nav.TargetType, ids)
}
```

An empty fixture set MUST fail (`t.Fatalf`), not skip. An empty set is a bug: either the fixture is missing or the test asked for the wrong type. A child type (for example `s3_objects`) has no top-level fetcher; use `resource.GetPaginatedChildFetcher` with the parent context instead.

---

## 3. Coverage matrix

For resource type **X**, build this matrix before writing any tests:

### 3.1 Case corpus

Every wireframe case / demo fixture of X. One row per fixture. For ct-events this was 9 cases (A–I). For a simpler resource type it might be 1–3 cases.

### 3.2 Per-case navigable field inventory

For each case, enumerate:
- **Left-column navigable fields**: rows in the detail body where `IsNavigable == true` (Principal, Bucket, Object, Instance, Key, Role, User, etc.)
- **Negative coverage**: fields that should NOT be navigable (e.g. Root principal, AWSService row)

### 3.3 Per-case expected related groups

For each case, enumerate:
- **Counted rows**: each `RelatedDef` in the `Related` field of X's catalog literal (`core/aws/catalog_<category>.go`; read it with `resource.GetRelated("X")`) with the expected count for that specific event
- **Deferred rows**: each entry whose checker returns `DeferredRelated(target, filter)` — a blank, navigable row that carries a `FetchFilter`
- **Negative coverage**: rows expected to be a proven `(0)` (visible but dim)

### 3.4 Expected target IDs

For every navigable pair (case, field), the exact `TargetID` string that navigation will dispatch. This is the source of truth the test asserts against — no inference, no "whatever the current code produces."

Example ct-events Case C:

| Case | Field | TargetType | Expected TargetID | Resolves to fixture? |
|------|-------|------------|-------------------|----------------------|
| C | Principal (IAMUser bob) | `iam-user` | `bob` | `bob` ∈ iam-user fixtures |
| C | Bucket | `s3` | `prod-logs` | `prod-logs` ∈ s3 fixtures |
| C | Object | `s3` | `prod-logs` (bucket, not object path) | same |
| C | [related] IAM Users | `iam-user` | `bob` | same |
| C | [related] S3 Buckets | `s3` | `prod-logs` | same |

Build this matrix for every case. **No shortcuts.** The matrix IS the test's expected values.

---

## 4. TDD protocol — non-negotiable

Per the TDD rule in `CLAUDE.md` and hard lessons from this session:

### 4.1 QA first, always

Every production code change driven by tests. No exceptions. Even for "obvious" bug fixes — write the failing test first. The failing test is the contract that defines what "fixed" means.

### 4.2 Every test earns its place

`a9s-qa` writes the failing tests from the spec and the stories, blind to the implementation, before `a9s-dev` starts. Tautological checks, duplication of existing coverage, and "assertion exists" tautologies are busywork; leave them out.

**Keep a near-duplicate when the existing coverage has demonstrable holes.** If your coverage judgment has been wrong recently (bugs shipped despite "covered" tests), treat near-duplicates as cheap insurance.

### 4.3 Never weaken assertions to make tests pass

If a test fails with a buggy expected value → the test is correct, the production code is wrong. FIX the production code.

If the dev reports "test fails, I updated the expectation to match the actual behavior" → the dev made the bug permanent. Reject and re-dispatch. A dev never alters a QA test.

Example from this session: 4 Principal nav tests (A, C, F, G) silently updated their expected TargetID from `bare_name` to `arn:aws:sts::...` because the production code dispatched the full ARN. Those "passing" tests LOCKED THE BUG. When the user ran the app, navigation landed on random resources because no role ID matched the ARN. The fix was to restore the original assertions (bare name) and fix the production code.

### 4.4 Never ship a "things to verify manually" list

After the test suite passes, do NOT hand the user a checklist of "run this, press that, confirm the thing." If something is worth verifying, it's worth a test. Handing a manual-verification list is outsourcing QA to the user and guarantees bugs ship.

The correct end of a test dispatch batch: "N tests passing, 0 failing, here's the delta." Not "please run `./a9s --demo` and verify X, Y, Z."

### 4.5 Rebuild the binary after production code changes

Per `CLAUDE.md`: `make build` after every production change (version is resolved via ldflags at build time — a bare `go build` produces a version-less binary). Otherwise the `--demo` run uses a stale binary and the user sees the old buggy behavior. Multiple fix dispatches during this session got blamed for "not fixing anything" because the dev didn't rebuild at the end.

---

## 5. Test dispatch checklist

For each resource type X being covered, dispatch atomic QA tasks in this order. Each is independent and parallel-safe unless noted.

### Pre-flight (the orchestrator reads these before dispatching)

- [ ] Demo fixtures for X exist and render a usable detail view
- [ ] X's catalog literal declares its `Related` entries, and they match [`related-resources.md`](related-resources.md)
- [ ] The expected deferred rows (checkers that return `DeferredRelated`) are documented
- [ ] Every ID referenced in X's demo event payloads exists in the corresponding target type's fixture set (fixture alignment invariant — §2)

### Layer 1: Golden snapshots (one dispatch per case)

- [ ] For each case, a `TestXDemoGolden_CaseK` function that loads the demo fixture, renders `View()` at a wide terminal (e.g. 180×40), strips ANSI, compares against a committed file under `tests/testdata/golden/<group>/` (e.g. `tests/testdata/golden/issue140/ec2_020_counts_arrived.golden.txt`)
- [ ] First run: `UPDATE_GOLDEN=1 go test` to seed, then commit the golden file
- [ ] Golden files are inspected visually at commit time — don't rubber-stamp

### Layer 2: Section structure (one or two dispatches)

- [ ] Section ordering: expected order per design doc (e.g. ACTOR → ACTION → TARGET → CONTEXT → ERROR → REQUEST → RESPONSE)
- [ ] Conditional sections (e.g. ERROR only when error present) appear in the right position
- [ ] Empty-section omission rule: sections with zero rows are dropped entirely
- [ ] Drop-boring-defaults: specific rows that should never appear regardless of input

### Layer 3: Left-column navigation dispatch (one dispatch per case)

- [ ] For every navigable field in every case: cursor walk + enter → captures a `messages.RelatedNavigate`
- [ ] Assert exact `TargetType`, `TargetID`, `SourceType` — the matrix from §3.4 is the source of truth
- [ ] Negative coverage: non-navigable rows (Root, Service, etc.) dispatch nil or a non-navigate message

### Layer 4: Navigation resolution (extend Layer 3 subtests)

- [ ] For every navigable subtest, after capturing the dispatch, call `assertTargetResolves(t, nav)` (§2), which looks up `nav.TargetID` among the demo rows of `nav.TargetType`
- [ ] Empty fixture set is a hard fail, not skip
- [ ] Failure message shows the expected TargetID + available fixture IDs

### Layer 5: End-to-end navigation follow-through

- [ ] For each navigable pair, run the dispatched `tea.Cmd` through the root `Model.Update`
- [ ] Assert the view stack has a new view pushed
- [ ] Assert the new view is the expected type (resource list, detail, filtered list)
- [ ] Assert the new view shows the expected resource (cursor on it, or it's the only item, or title matches)
- [ ] **Limitation**: `tui.Model` has unexported fields. Read the result through the rendered view (`rootViewContent`) or through a pure helper such as `resource.ResolveNavigationTarget`. If neither is enough, extract a testable helper as a separate dispatch.

### Layer 6: Right-column related groups

- [ ] Registration test: `TestXRelatedGroups_AllTypedRegistered` asserts every expected TargetType from [`related-resources.md`](related-resources.md) is in `resource.GetRelated("X")`
- [ ] Per-case count test: for each case, for each `Related` entry, assert the expected count (many will be zero — that's fine, it's negative coverage)
- [ ] Per-case dispatch test: cursor to each non-zero related row + enter → captures the correct `messages.RelatedNavigate`
- [ ] Resolution test: every right-column navigation's TargetID resolves via §2 invariant
- [ ] Deferred rows: a blank row with a `FetchFilter` (`DeferredRelated`) — separate dispatch test because the flow differs

---

## 6. Pitfalls (learned the hard way)

### 6.1 Stale gopls diagnostics

The editor's LSP cache lags behind the actual file state during rapid agent iterations. 15+ times in this session a diagnostic said "undefined X" or "X imported not used" while `go build` was clean. **Always verify with `rtk go build` before acting on a diagnostic.** Never dispatch a "fix" based on a diagnostic alone.

### 6.2 ARN vs bare-name TargetID

CloudTrail ARNs look like `arn:aws:sts::123:assumed-role/RoleName/session`. If the extractor stores the full ARN in `Row.Value` and the navigation dispatch uses `item.Value` as TargetID, navigation will never match because a9s's role registry keys by bare name.

Fix pattern: add a separate `NavID` field to `Row` / `FieldItem` for the navigation identifier, keeping `Value` as the display string (per wireframe).

### 6.3 Child types vs top-level types

`resource.FindResourceType(name)` only searches top-level types. Child types (e.g. `s3_objects`) are declared in the per-category child-type slices (for example `dataChildTypes` in `core/aws/catalog_data.go`) and installed by `catalog.SetChildTypes`; `FindResourceType` does not see them. Resolve a navigation target with `resource.ResolveNavigationTarget`, which checks `resource.GetChildType` first, otherwise pressing enter on a child-type related row reports an unknown type.

### 6.4 `fmt.Sprintf("%v", mapValue)` in a generic walk

Go's default formatting of `map[string]any` produces `map[k1:v1 k2:v2]` — ugly, unstable, unfit for UI. Use explicit type switches in summarizers and render slices/maps with readable formatting (JSON-like compact form or one row per key).

### 6.5 `assertTargetResolves` is not the same as actual resolution

Looking up `TargetID` among the demo rows of `TargetType` is Layer 4 — it verifies the ID matches a fixture. It does NOT verify that `handleRelatedNavigate` actually pushes the right view (Layer 5). Both layers catch different bugs. Don't conflate them.

### 6.6 "Nothing changed" = you didn't rebuild the binary

If the user runs `--demo` and says "nothing changed," 90% of the time it's because no one ran `make build` after the last fix. Put the rebuild in the verification checklist of every dev dispatch.

### 6.7 Async agent file collisions

Parallel agents editing the same file (e.g. 7 golden-test dispatches all appending to `ctdetail_demo_golden_test.go`) will collide on stale reads and silently drop each other's edits. If collisions are possible, serialize them or split into different files from the start.

### 6.8 Right-column checker counts in demo mode

Demo mode runs the production `Checker` of each `RelatedDef` against the typed fakes. There is no demo-only checker. If a row shows `(0)` in demo mode where a count is expected, the fixtures are not linked: add the referenced rows to the target's fixture set in `core/demo/fixtures/` (the `a9s-create-demo-fixture` skill describes the graph rules).

### 6.9 Design doc section references can be stale

Design docs referencing "§7b.10 registers 14 typed groups" may not match the `Related` entries on the current catalog literal. When in doubt, read the literal (or `resource.GetRelated`) and treat the doc as advisory until verified.

### 6.10 "Already covered by existing test" is a dangerous claim

When someone drops a test because an existing test "already covers it," verify the overlap claim explicitly. This session had multiple cases where "already covered" meant "a different test touches the same function" — not actually the same contract. If your coverage judgment has been wrong recently, write the duplicate test as cheap insurance.

---

## 7. Minimum test count estimate

For a resource X with:
- C cases
- F average navigable fields per case
- G `Related` entries
- P deferred rows

Full coverage is approximately:
- Layer 1: **C** golden tests
- Layer 2: **~5–10** structure assertions
- Layer 3 + 4: **C × F** navigation tests (each with dispatch + resolve assertions)
- Layer 5: **C × F** end-to-end tests (if Model is testable; otherwise fewer via a resolver helper)
- Layer 6 registration: **1**
- Layer 6 counts: **C × G** subtests
- Layer 6 dispatch + resolve: **~C × G / 3** (non-zero counts only)
- Layer 6 deferred rows: **P**

For ct-events (C=9, F≈2.5, G=13, P=4): ~180 tests minimum. This session landed ~170 and still had gaps; 180–200 is the realistic target.

**If the total test count looks like "~20 tests for a detail view with 9 cases and a right column" — coverage is incomplete.** Ask "what bug would I miss?" for every skipped layer.

---

## 8. Dispatch-order template

A concrete dispatch sequence that respects TDD and produces working coverage:

1. **Reconnaissance** (the orchestrator reads design docs + current code state)
2. **Fixture alignment audit** (the orchestrator cross-references event-payload IDs against target fixtures — §2 invariant)
3. **Layer 6 registration test** (`a9s-qa`; fails if any expected `Related` entry is missing)
4. **Layer 6 registration fix** (`a9s-dev` — add the missing `Related` entries and checkers on the catalog literal, per `related-resources.md`)
5. **Layer 6 per-case count tests** (`a9s-qa`; fail where the fixtures are not linked)
6. **Layer 6 fixture fix** (`a9s-dev` — link the rows in `core/demo/fixtures/`)
7. **Layer 1 golden snapshots** (`a9s-qa`, one dispatch per case; parallelize cautiously — file collision risk)
8. **Layer 3 + 4 navigation matrix tests** (`a9s-qa`, one dispatch per case)
9. **Layer 3 + 4 failures drive fixture alignment** (`a9s-dev` — add missing target fixtures OR fix extraction)
10. **Layer 5 helper refactor if needed** (`a9s-dev` — e.g. `ResolveNavigationTarget`)
11. **Layer 5 helper test** (`a9s-qa`)
12. **Rebuild binary** (`a9s-dev` OR explicit verification step)
13. **User runs `--demo` for visual acceptance** (optional, as a sanity check — NOT as the primary coverage mechanism)

---

## 9. Anti-checklist — things that feel like coverage but aren't

- ✗ "The test suite is at N,NNN passing" (counts without a coverage model mean nothing)
- ✗ "Here are things to verify manually" (outsourced QA)
- ✗ "I captured the dispatched message and it looks right" (proxy for navigation, not real navigation)
- ✗ "The golden file matches" (catches drift, not semantics)
- ✗ "The test passes" (passing tests can lock bugs if assertions are weak)
- ✗ "Already covered by TestXxx" (verify overlap or write the duplicate as cheap insurance)
- ✗ "The design doc says N groups are registered" (read the catalog literal)
- ✗ "The build succeeded, diagnostics are probably stale" (right 80% of the time, catastrophic 20%)

---

## 10. TL;DR for whoever scopes coverage

If you're scoping a detail view coverage task:

1. **Build the fixture alignment matrix FIRST.** Every ID in every event payload maps to a fixture ID in the target set. No matrix → no coverage.
2. **QA writes tests for every layer.** Golden, structure, dispatch, resolve, end-to-end, related column (counted + deferred rows). Every layer catches different bugs.
3. **Every test earns its place.** Drop tautologies; keep a near-duplicate when "already covered" has recently been wrong.
4. **Never weaken assertions.** If the test fails, the code is wrong. Re-dispatch the dev with the failing test as the contract.
5. **Never ship a manual-verification checklist.** If it matters, it's a test.
6. **Rebuild the binary at the end.** Or the user will tell you "nothing changed."
7. **Verify stale diagnostics with `rtk go build`.** Don't dispatch fixes for hallucinated compile errors.
