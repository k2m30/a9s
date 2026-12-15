---
name: a9s-implement-resource
description: "Implement or rebuild one a9s resource type from its spec at `docs/resources/<shortName>.md`: plan, fixtures and fake, QA red tests, dev implementation, render and cross-type gates. Use when the user asks to implement, wire up, finish or rebuild a type that has a spec."
argument-hint: <shortName>
allowed-tools:
  - Read
  - Glob
  - Grep
  - Write
  - Edit
  - Bash(go *)
  - Bash(git *)
  - Bash(gh run list *)
  - Bash(mkdir -p *)
  - Bash(ls *)
  - Bash(make *)
  - Agent(a9s-qa)
  - Agent(a9s-dev)
  - Agent(a9s-acceptance)
  - Agent(a9s-facilitator)
---

# a9s Resource Implementation Skill

Take a resource that has a spec at `docs/resources/<shortName>.md` and make the code match it.

Run from the main session. QA and dev are separate subagents so the tests come from the spec, not from the plan notes. The loop protocol (task workspace, `TASKDIR/spec.md`, round log, statuses) is `a9s-team-loop`, and the main session's checklist (writing the spec, dispatching, landing) is `a9s-orchestrate`; this skill says only what is particular to a resource type.

## The contract

The spec is the contract for behaviour. Its AWS facts are premises: each one is checked against the AWS API reference or `go doc` before tests are written, because a wrong premise passes both the spec-derived tests and the code. The existing code and tests are not the contract.

## Inputs

- `<shortName>` — e.g. `ec2`, `dbi`, `s3`. The spec at `docs/resources/<shortName>.md` must exist; if it is missing, run `a9s-resource-spec` first.

## What planning reads

Planning reads the spec, the type's catalog entry in `core/aws/catalog_<category>.go`, and the files the entry names. It does not copy expectations from existing tests; QA rewrites the tests that the spec contradicts (`a9s-qa`).

The catalog entry is a `catalog.ResourceTypeDef` literal (`core/catalog/types.go`) with `ShortName: "<shortName>"`. The type's fetcher (`Fetcher`), related defs (`Related`), navigable fields (`Navigable`), reference resolver (`RefToID`), findings (`Findings`), colour (`Color`), state enum (`StateEnum`), list-omitted fields (`ListOmits`), list columns (`Columns`) and Wave 2 signals (`Wave2: IssueEnricher{Signals: ...}`) are fields of that entry. The functions they name may live in a shared service file (`rds.go` for dbi).

## Order

Spec check and AWS premises → task spec and fixture list → fixtures and fake (dev) → red tests (QA) → implementation (dev) → acceptance.

### 1. Spec check and AWS premises

Read the spec: identity, §2 related targets, §3 signals per wave, §4 phrases, §6 citations. If spec §3.2 has no Wave 2 signals, the catalog entry has no `Wave2` field and there are no Wave 2 tests.

List every AWS premise the spec rests on: the list call and its pagination token, default filters and subsets (e.g. ACM key types, `DescribeAlarms` alarm types, `ListTasks` desired status), per-call limits, which fields the list call fills (they become `ListOmits`), the status enum, and the error codes. Each premise carries the sentence from the AWS API reference or `go doc`. A premise without one is checked before the task spec is written; a premise that is wrong is fixed in the spec first.

### 2. Open questions in the spec

Settle each TBD from AWS facts and the spec skill's rules; record it in spec §6 as `decision (<date>): <choice>, <reason>`, and list the decisions in the final report so the owner can overrule one. A TBD with no AWS surface moves to §5 Out of Scope; code that pretends to cover it is deleted.

### 3. Task spec

Write the task spec at `TASKDIR/spec.md` per `a9s-orchestrate`: one given/when/then row per §4 signal (exact phrase), one Healthy row (blank Status), one multi-finding row (`<top> (+N)` and every phrase in the detail), and one row per AWS premise. Cross-type rules (colour, badge, Attention, drill-through, ARN use) are covered by the existing conformance tests; the new type is added to their tables. `a9s-orchestrate` limits the rows per task, so a type with more rows runs as several tasks (for example list and Wave 1, then Wave 2, then related).

The task spec lists the fixture rows: one per §4 signal, one Healthy, one with two or more findings, the graph root, and the request-contract rows: an item on the second page, an item the default filter excludes, and the list-omitted fields empty in the list answer.

### 4. Round 0 (dev): fixtures, fake, stubs

Dev runs `a9s-create-demo-fixture <shortName>` and lands zero-value stubs for the symbols the spec pins, so QA's red is an assertion failure. Dev reports the exported fixture symbols in the log; QA imports them by name. One agent in the worktree at a time.

### 5. QA

Red tests for every row of `TASKDIR/spec.md`, per `a9s-qa` (which also owns the AWS-premise check and the faithful test fake).

QA writes the type's scenario test (`tests/integration/scenario_<short>_visual_test.go`): Healthy blank, each §4 phrase, the multi-finding row and its detail, `sc.AssertNoEnrichmentErrors()`. Dev adds the `drillThroughFixtures` row. Missing harness helpers are added once in `tests/integration/scripted_scenario_helpers_test.go`, not as per-type assertions.

### 6. Dev

Implement against QA's tests per `a9s-dev`. Files: the type's catalog entry and the functions it names, its fake, its detail fields, generated views and docs. SDK types: `go doc github.com/aws/aws-sdk-go-v2/service/<svc>/types.<Shape>`.

Cleanup in the same task: delete every stub, commented-out block, or "pretend-to-work" fallback tied to a TBD that step 2 settled:

- Hard-coded defaults that silently cover a deferred signal → remove.
- Empty switch branches that log and return nil → remove.
- Functions named `TODO*` / `FIXME*` / `stub*` / `fake*` in production paths → remove.
- Fields populated with literal "" or 0 where the spec says "blank" — fine; where the spec demands a real value — remove the lie, fail closed.

### 7. Acceptance

Acceptance captures the multi-finding row's list and detail and checks each phrase on screen.

### After landing

After a push, check the CI run on main (`gh run list --branch main --limit 3`); fix a failure before the next task. External review follows `a9s-external-review`; a finding outside the task's concern becomes a backlog row.

## What the type must meet

### Surfaces

Surfaces S1-S5 and the wave-to-surface mapping are defined in `docs/attention-signals.md` § Visualization Surfaces. Read that section; this skill does not restate it. The menu badge, list title and `ctrl+z` filter all count through `IsIssueRow` (`core/runtime/issue_class.go`).

- List columns are the catalog entry's `Columns`: one column titled `Status` whose key is the type's `LifecycleKey`, and no flag or code columns (`tests/unit/qa_status_column_uniformity_test.go`). Detail fields are in `core/config/defaults_<category>.go`. Run `go run ./cmd/viewsgen/` after a change.
- Warning, Broken and Dim rows render the exact §4 "List text" phrase from the spec.
- The Status cell is `domain.StatusPhrase`: the top finding by severity (ties keep slice order) plus `(+N)` for the other issue-severity findings. The fetcher emits its Wave 1 findings in spec §4 order. Nothing else writes `(+N)`.
- Phrase and detail sentence come from the type's `FindingDef`; per-row facts go in `AttentionDetails` rows, never into the phrase.

### Related panel and navigation

- Every §2 pivot with `count shown: yes` shows a non-zero count on the graph-root fixture and drills to a non-empty list. A pivot that cannot is a defect of this task.
- Add the graph-root fixture to `drillThroughFixtures` (`tests/integration/scenario_related_drill_through_test.go`); the ≥2 ratio (`TestScenario_GraphRootAtLeastHalfPivotsCountGE2`) and the landings (`TestScenario_RelatedDrillThrough_All`) are checked there. Give the graph-root row and its targets an ID, a name and an ARN that all differ, so a checker that returns the wrong form lands nothing.
- A checker or navigable field returns the ID the target's rows are keyed by. The conversion from an ARN or name is the target's `RefToID` on its catalog entry (`resource.ResolveRef`, `core/resource/related.go`); add it there, not in the checker. A navigable path that does not resolve on the stored struct is removed.

### Wave 2

Wave 2 is the `Signals` list of the entry's `IssueEnricher`; each `Signal[T]` (`core/aws/issue_enrichment.go`) declares its codes, fields, read and judge, and `runSignals` (`core/aws/issue_signals.go`) runs them.

- A cross-reference signal (orphan, past retention) reads sibling caches declared in `IssueEnricher.Reads`; the snapshot pattern is `EnrichSnapshotCrossRef` in `core/aws/snapshot_cross_ref.go`.
- If a signal produces no findings in demo: the type's fake may lack a method the read calls (the read errors and the row is marked not inspected), or the fake's answer has a different shape than the read expects; `handleAvailabilityPrefetched` (`core/runtime/handlers_availability.go`) seeds the cache the enrichment results merge into.

### AWS calls and errors

- Call the SDK directly; the SDK retryer owns throttle retry and an error it returns is final (pinned by `tests/unit/t582_*`).
- A function that reads many items keeps going on a per-item error and returns the partial result plus `AggregateFailures(...)` (`core/aws/partial_errors.go`).
- Wave 2 signals: the signal runner records each failure and marks the row not inspected; a judge never turns a failed read into a clean verdict. Related checkers return `domain.ErrorRelated(target, err)` on a failed read, or `domain.UnknownRelated(target)` when nothing could be searched, never a zero count.
- Enrichers, checkers and FetchByIDs read an ARN from `Fields["arn"]` (or `<key>_arn`), not from `ID`, unless the catalog entry's fetcher sets `ID` to the ARN. `TestNoIDAsARN_StaticGuard` checks it. The type's fake rejects a non-ARN in every `*Arn` parameter with the service's error code (`validateARN` in `core/demo/fakes/ec2.go`, `validateSFNArn` in `core/demo/fakes/sfn.go`).
- QA's row tests drive a failing call of each read the type adds (refused, throttled, a partial page), per `a9s-qa`.

## Scope

- One shortName per invocation.
- Commits land on `main` per CLAUDE.md; push only under the owner's push rule.
- An existing test that contradicts the spec is rewritten by QA with a one-line reason, unless it holds an AWS fact the spec gets wrong; then the spec is fixed.
- Defects in the task's concern are fixed in the task; others go to the backlog as rows.
- A spec row that contradicts AWS is fixed in `docs/resources/<short>.md` with the AWS sentence in §6, then the task spec row changes by a facilitator ruling (`a9s-team-loop`), and the tests that rest on it are re-derived.
