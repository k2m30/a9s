# a9s Development Process

This is the **single source of truth** for how work flows through a9s — from request to release. If a rule here conflicts with an ad-hoc instruction, this document wins until it is updated.

It is short on purpose. Process rot starts the moment a doc becomes too long to re-read in five minutes.

## Goals

1. **Quality is gated, not hoped for.** Each stage has explicit entry and exit criteria. Nothing advances without its gate.
2. **TDD is non-negotiable.** Tests exist before implementation merges, full stop.
3. **Failures fail loudly and locally.** The gate suites run on the developer's machine and are the only gate. CI publishes releases and measures coverage after a push; it gates nothing.
4. **The process corrects itself.** When a release goes wrong, the retro names the rule change that prevents it, and that change lands in this document.

## Subagents and skills are tools, not owners

Work is done inside a Claude Code session. The developer may delegate scoped sub-tasks to **subagents** (`.claude/agents/*.md`) or invoke **skills** as tools. They are tools, not approvers — they hold no authority, sign off on nothing, and never own a stage. The developer owns the work end to end.

Surviving subagents and their write boundaries:

| Subagent | Writes to | Use for |
|---|---|---|
| `a9s-qa` | `tests/` | The red test per spec row before dev starts, blind to the implementation; never production code |
| `a9s-dev` | `core/`, `internal/`, `cmd/`, `.a9s/`, `scripts/`, its own probe tests under `tests/`, generated docs | The implementer: makes QA's tests pass, probes its own edge cases, runs the tests its change can break; never edits a QA test |
| `a9s-facilitator` | `TASKDIR/spec.md`, `TASKDIR/log.md` | Binding ruling on `OFF` / `LOOP` / `BLOCKED`, and at round 3 on spec growth |
| `a9s-acceptance` | `TASKDIR/` | Skeptical end-user acceptance on rendered surfaces, docs and gates |
| `a9s-qa-stories` | Nothing (read-only) | Given/when/then stories from the design spec, zero source knowledge |
| `a9s-consistency-checker` | Nothing (read-only) | Cross-file drift: code ↔ docs ↔ website ↔ config |
| `a9s-devops` | All | AWS-practitioner consult: resource priorities, real-world workflows |
| `tui-designer` | Design artifacts | TUI wireframes, color schemes, preview mockups |

The dev/QA write split is the TDD guardrail: dev cannot edit QA's tests, QA cannot edit production code. Keep it. A spec is frozen at dispatch, at most eight rows, each with an operator-observable witness; growth past that is the facilitator's ruling, never the orchestrator's addition. The loop itself — task workspace, round log, statuses, escalation to the facilitator, final acceptance — is defined once in `.claude/skills/a9s-team-loop/SKILL.md`.

## Definitions

### Definition of Ready (DoR) — required before implementation begins

A unit of work is Ready when **all** are true:

- One-sentence problem statement.
- Acceptance criteria written (or a pointer to a spec doc).
- Sized: `XS` (≤30 LOC, single file) · `S` (≤200 LOC, ≤3 files) · `M` (≤600 LOC) · `L` (≤1500 LOC) · `XL` (split first — see Splitting below).
- Linked to a goal, refactor phase, or release milestone if applicable.

If any of those is missing, do not start fuzzy — resolve it first.

### Definition of Done (DoD) — required before work is considered complete

- Acceptance criteria demonstrably met (test, screenshot, or live run).
- Stage 6 (`make ready-to-push`) gates green locally.
- Docs sync respected: README is regenerated when `docs/shared/` changes; `CHANGELOG.md` updated for any user-visible change; `docs/architecture.md` aligned for cross-cutting changes.
- Single-source-of-truth invariants intact (no dual-authoring, no permanent dual API surface).
- Conventional commit message on every commit.

### Splitting

`XL` (>1500 LOC, or touches >3 packages, or no clear single concern) is **always** split before work starts. Size by one mechanical concern per task, with stabilization checkpoints between phases.

## Lifecycle — stages

Every unit of work goes through these stages. Stages 2, 4, 6.5 may be **skipped** for trivial bug fixes (`XS`, single file, no behavior change visible to users). Stages 3, 5, 6 never skip — except in the Trivial-docs fast-path below.

```text
1. Intake → 2. Spec → 3. Tests → 4. Impl → 5. Review → 6. Validate → 6.5 Post-merge AWS → 7. Release → 8. Retro
```

### Trivial-docs fast-path (`XS`-docs)

**When the lane applies — all of the following must hold:**

1. The change touches **only** `*.md`, `docs/`, `website/`, `specs/`, `.claude/`, or `LICENSE`. No Go source, tests, fixtures, Makefile, `.github/workflows/`, `core/`, `internal/`, or `cmd/`.
2. Size is `XS`: ≤ 30 LOC added/changed across ≤ 2 files.
3. The change is one of: typo fix, link fix, formatting/style fix, or clarification.
4. The change does **not** reverse an existing rule. Reversing a rule routes through normal Stages 1–5.

**Lane procedure:** author the diff directly (no spec/tests/review ceremony), single conventional commit (`docs(scope): ...`) on `main`, run `make mdlint` — the only gate.

### Stage 1 — Intake

- **Trigger**: a request, bug report, or ready backlog item.
- **Action**: triage type (bug · feature · refactor · ops · docs), set priority, set size, draft acceptance criteria.
- **Exit**: the work meets DoR.

### Stage 2 — Spec & Design

- **Trigger**: DoR met and size ≥ `M`. Skipped for `XS`/`S` bug fixes.
- **Tools**: `a9s-resource-spec` skill (writes `docs/resources/<short>.md`); `a9s-devops` for AWS-practitioner priority sanity.
- **Action**: produce a spec doc. Resources use `a9s-resource-spec`. Refactor work references the per-phase spec in `docs/historical/refactor/`. Features write to `specs/<n>-<feature>.md`.
- **Exit**: spec doc committed to the feature branch. The spec is the contract; existing implementation is disposable.
- **Anti-pattern**: skipping the spec for "obvious" features. If it is so obvious, the spec is one paragraph — write it anyway.

### Stage 3 — Tests

- **Trigger**: spec published (size ≥ M) or scoped task (`XS`/`S`).
- **Tools**: `a9s-qa-stories` (given/when/then, zero source knowledge), `a9s-qa` (the failing Go test per spec row, red output pasted in the round log).
- **Action**: `a9s-qa` writes the behavioural test for each spec row from the spec and the stories, blind to the implementation, runs it red and commits it before `a9s-dev` enters the worktree. Dev makes them pass and runs the tests its change can break; there is no QA verify round.
- **Exit**: failing tests committed.
- **Anti-pattern**: a test written after the fix and never seen red. The round log carries the red output; a test with no red output proves nothing.

### Stage 4 — Implementation

- **Trigger**: Stage 3 tests landed and red.
- **Tools**: `a9s-dev` (Go production code, fixtures via the `a9s-create-demo-fixture` skill, catalog, generated docs).
- **Action**: make the failing tests pass. Touch only files in scope. Rebuild the binary (`make build`) after every change.
- **Exit**: the task's tests and the tests of the types and functions changed pass; `make build` and `golangci-lint run` on the changed packages are green, from captured output. The whole suite and the long gates are Stage 6's, once per push.
- **Anti-pattern**: a fix without its red test in the same commit. Editing files outside scope. Adding spec rows mid-task for siblings that belong on the backlog. Two agents in one worktree at once.

### Stage 5 — Review

Work lands as commits on `main`. There is no pull request and no CI verification, so review happens on a **committed range** in the local repository, before the range is tagged.

Lenses, used as tools:

- `a9s-consistency-checker` — cross-file drift (code ↔ docs ↔ website ↔ config).
- Direct review for Bubble Tea v2 / Lipgloss v2 correctness (see the `a9s-bt-v2` skill), security (read-only AWS invariant, no secrets), and test-coverage gaps.
- `arch-review` skill — architecture checklist for size ≥ `M`.
- `/ponytail-review` on the integrated diff — over-engineering only; it does not hunt correctness. Inside the team loop every dev and QA round already ran it on its own diff and recorded the outcome on the round entry's `simplified:` line, so the integrated pass is the second look, not the first.

External passes, once per task and pre-tag, never per fix: the area review — a `general-purpose` agent on model `opus` per concern the change touches, reviewing all code in that area, with the prompt in [`review-prompt.md`](review-prompt.md) — Codex (read-only, code only, the `a9s-external-review` skill) and CodeRabbit:

```bash
coderabbit review --committed --base-commit <base>
```

A reviewer's suggested patch is a proposal, not verified code: read every snippet against the actual file before applying it. Flag only gaps that affect correctness or the stated requirements; a finding you cannot tie to either is disproved with `file:line` evidence, not filed and not waved off.

- **Exit**: every external finding resolved or disproved on the record.
- **Anti-pattern**: running the area review per fix. Treating a reviewer's patch as compiling code.

**Deleted symbols are swept out of the live docs only.** When a symbol, file or flag is deleted, every page that names it is corrected — `docs/*.md`, `docs/resources/`, `docs/shared/`, `website/`, `README.md`, `CLAUDE.md`. `docs/historical/` is **exempt from that sweep**: those pages are the record of a world that existed before a refactor, and editing them to name today's symbols destroys the traceability they are kept for. A historical page that has gone wrong about the past is a bug in the record; a historical page that names a symbol which no longer exists is the record working. The same exemption is why `make mdlint` skips `docs/historical/refactor/`.

### Stage 6 — Pre-push Validation (single command)

```bash
make ready-to-push
```

This target is the canonical gate. It MUST pass locally with zero edits before any push. It runs, in Makefile order:

1. `make verify-hooks` — aborts unless `git config core.hooksPath` is `.githooks`. The sensitive-term half of `check-no-real-data` lives in the git hooks; an unhooked clone would silently lose it.
2. `make check-no-real-data` — blocks real AWS/environment identifiers (account IDs in ARNs, previously-leaked terms) from tracked files; tree mode also term-scans NEW content against the merge-base with `origin/main`.
3. `make security` — govulncheck.
4. `make check-deps` — `scripts/check-deps-current.sh`: outdated direct Go modules, a newer Go toolchain patch for the pinned minor, or a newer release of a pinned GitHub Action fail the push; bump first. It also fails (exit 2) when a section could not run, so a network outage never reads as a pass — set `DEPS_CHECK_OFFLINE_OK=1` to knowingly accept the gap.
5. `make gofix` — `//go:fix inline` directives applied.
6. `make verify-readonly` — read-only invariant via `cmd/readonlycheck`: an AST-based scan that flags write-verb method call nodes in `core/aws/` and `core/runtime/`, so comments, strings, and formatting are structurally irrelevant; SDK-typed receivers are always flagged, and exemptions are exact method names on non-SDK receivers.
7. `make verify-zero-init` — zero `init()` bodies in `core/aws/` and `core/catalog/`: registration lives in catalog literals, not package `init()` (design record: `docs/historical/refactor/landed/AS-795-init-cycle-break.md`).
8. `make verify-renderer-free` — runs `go list -deps` over `core/` and fails on any `charm.land` or `internal/` dependency (the renderer-agnostic boundary, architecture invariant 1).
9. `make check-readme` — README in sync with `docs/shared/`.
10. `make check-catalogen` — the generated blocks in `docs/attention-signals.md`, `docs/related-resources.md`, and `docs/resources/*.md` are in sync with the catalog declarations (runs `cmd/catalogen` and fails if regeneration changes anything).
11. `make mdlint` — markdown lint across `docs/`, `CLAUDE.md`, `CONTRIBUTING.md`, `CHANGELOG.md`.
12. `make lint` — golangci-lint, including the gofmt formatter: an unformatted Go file fails the gate.
13. `make smoke` — tmux-driven demo smoke over the compiled binary (`scripts/smoke-demo.sh`): rendered menu counts, humanized statuses, per-row issue causes, the reference bucket's related panel. Requires tmux. The four demo smokes share `scripts/smoke-lib.sh`, and a smoke never types a number or a row position the demo data decides: a count comes from `demo_count` (`go run ./cmd/democount`, the fixture store `a9s --demo` loads), a row is reached by filtering on its name (`select_row`), and a marker in a view that scrolls is found with `page_until`, which prints PASS like every other check. `tests/unit/smoke_script_literals_test.go` fails on a `<type>(<digits>)` literal in any `scripts/smoke-*.sh` and on a second copy of a shared helper. A fixture row added or removed moves no smoke expectation.
14. `make smoke-related` — tmux-driven demo smoke dedicated to the RELATED panel (`scripts/smoke-related-demo.sh`): exact fixture witness badges, the zero-count-row cursor skip, a count-1 drill landing on the target detail, a circular drill re-showing cached counts, and the ec2 IAM Role pivot. Requires tmux.
15. `make smoke-costs` — tmux-driven demo smoke of the Cost Explorer (`scripts/smoke-costs-demo.sh`): month→week→day zoom, metric cycle, account pivot, the planted growth-story drill to usage types, the 14-day resource boundary message. Fixtures anchor to the current month, so assertions stay evergreen. Requires tmux.
16. `make smoke-enrichers` — tmux-driven demo smoke dedicated to on-demand detail enrichment (`scripts/smoke-enrichers-demo.sh`): every catalog-registered detail enricher's fetched payload asserted on the rendered surface — SFN ASL definition, CFN template body, Lambda deploy-state fields, EC2 decoded user data, SNS topic attributes, S3 policy/CORS/lifecycle documents, IAM policy documents, and the two child-view enrichers (role-policy documents, transfer agreement profile resolution). Session-cache hit behavior is unit-tested, deliberately not asserted here. Requires tmux.
17. `make snapshot` — golden-file render checks.
18. `make e2e` — the Playwright suite in `tests/e2e/` against `a9s --demo --web` in a real Chromium: rendered status phrases, row colors, child views and key parity for the browser lane, which no Go gate exercises. Requires `make e2e-install` once per clone (Node 18+).
19. `make integration` — the build-tagged demo-bench suite under `tests/integration/` (scenario harness, full-integration walks, visual scenarios). `make test` does not compile it, so a demo fixture or fake change that breaks a rendered surface is invisible to every other gate.
20. `make test` — the unit suite, without the race detector.

`make test-race` (the race detector with `-shuffle=on`) is not a pre-push step: on every push to `main` the CI `coverage` job runs the tests under `-race` without shuffle (`.github/workflows/ci.yml`), and the nightly race matrix runs `make test-race` (`-race -shuffle=on`) on three operating systems. Run it locally when a change adds a goroutine, a shared cache or a fake that parallel reads call; a gate that runs in declaration order cannot catch order-dependent leaks, and one green run is one ordering, so sweep seeds when order-dependence is suspected. Its `-timeout` is `RACE_TIMEOUT`, 1500s by default, while `make test` and `make integration` keep 300s. Under `-race` the `tests/unit` package runs its ten thousand tests one after another; measured on 2026-11-23 over eleven shuffle seeds it took 925-931s with three race runs of itself on the machine, and 1143-1224s with four race runs of itself plus another agent's integration run. The ceiling is the heaviest of those, 1224s, plus 20%, rounded up to the next 100s. A run that crosses it is a hang or a new cost to find, not load to absorb by raising it; re-measure before changing the number. The nightly race matrix (`.github/workflows/nightly-race-matrix.yml`) runs `make test-race RACE_TIMEOUT=5400s`: on the hosted runners `tests/unit` under `-race` took 1183s on ubuntu-latest, 1543s on windows-latest and more than 2400s on macos-latest (3 CPU, 7 GB).

This enumeration is pinned against the Makefile's `ready-to-push` dependency list by a unit test (`tests/unit/docs_gate_sync_test.go`) — when the target changes, that test fails until this list is updated to match.

For changes that touch `core/aws/` real-account behavior, additionally run the live integration test against a real AWS profile (this is also the entry to Stage 6.5):

```bash
A9S_CT_PROFILE=<profile> go test -tags integration ./tests/integration/ \
  -run TestFullRelatedViewValidation -count=1 -v -timeout 1800s
```

The 1800s budget is sized from practice: the full per-type walk takes
~19 minutes against a moderately populated account, so a 600s budget
panics mid-walk with zero assertion failures.

- **Exit**: all green locally, read from captured output. This gate is the only verification there is.
- **Anti-pattern**: reading a gate's result from a wrapper's status instead of its captured exit code.

#### Docs-only exception

For pure docs changes (`*.md`, `docs/`, `website/`, `specs/`, `.claude/`, `LICENSE`), `make ready-to-push` is **not** required. `make mdlint` is.

### Stage 6.5 — Post-merge real-AWS validation

- **Trigger**: a merge to `main` touches `core/aws/`, fetchers, child views, related-resource pivots, or fixtures. Skipped for pure-docs and pure-tooling changes. For a multi-task refactor program, also run a batch pass at each phase boundary (≥ 3 tasks landed since the last real-AWS sign-off), since mocks cannot fully cover large refactor surfaces.
- **Tools**: the integration test binaries under `tests/integration/`; `make smoke-live PROFILE=<profile>-readonly [REGION=...]` — a data-independent TUI sweep over every non-empty resource type in the account (raw-enum and vacuous-status forbids, related-panel settle checks); `make smoke-related-live PROFILE=<profile>-readonly [REGION=...]` — the RELATED-panel-dedicated companion (settled counted badge, drill-and-return, a blank unknown or deferred row staying actionable, no retired `(?)` badge). Live smoke runs only on `*readonly` profiles by construction.
- **Action**: run the integration suite against a real AWS profile (`A9S_CT_PROFILE=<profile>`), run `make smoke-live` and `make smoke-related-live`, exercise the changed surface (list → detail → child view → related view) across ≥ 4 distinct resource types for a phase-boundary pass, and capture pass/fail per scenario.
- **Exit**: all real-AWS scenarios green, or a scoped regression note with a follow-up fix.
- **Anti-pattern**: treating Stage 6 (`make ready-to-push`) as sufficient for changes that depend on real AWS API behavior.

### Stage 7 — Merge & Release

- **Land on `main`**: Stage 6 green locally and Stage 5 review resolved. Work is committed to `main` directly; there is no PR and no CI gate to wait on.
- **Release path** (when cutting a tagged version):
  1. `make ready-to-release PROFILE=<readonly-profile> REGION=<region>` — ADDITIVE on top of Stage 6, it does NOT re-run the push gate: prerequisite is a green `make ready-to-push` on this same tree, and this target adds only the live read-only smokes `smoke-live` and `smoke-related-live`. All green. Requires read-only AWS credentials and tmux; the live smokes require an explicit `PROFILE`/`REGION` (no default) and refuse any profile whose name is not `*readonly*`.
  2. `CHANGELOG.md` updated with a Keep-a-Changelog entry; `releases/vX.Y.Z.md` written.
  2b. CodeRabbit and the area review resolved on the committed range being tagged. Never tag without both.
  3. `docs/architecture.md` aligned with the codebase. Outdated architecture docs are a release blocker.
  4. **Busywork audit**: every test added or modified in the release is reviewed and deleted if it is a tautology, a mock asserting its own input, a struct-shape pin instead of a behavior pin, or duplicate coverage. Coverage earned by busywork is a liability.
  5. The real-AWS pass is now a mandatory automated gate, not a manual step: the live read-only smokes run as part of `ready-to-release` (step 1) and must be green against a real account before the tag is cut.
  6. Tag cut from `main` and pushed. GoReleaser publishes from the tag; never create a GitHub release by hand.
- **Exit**: tag exists, artifacts published, `releases/vX.Y.Z.md` committed.

> Releases are cut from tags by CI (GoReleaser). Never create a GitHub release manually.

### Stage 8 — Retro (periodic)

When something in the process failed during a release — a gate missed a defect, a rule was ambiguous, a step was skipped because it was unclear — write a five-line retro at the bottom of `releases/vX.Y.Z.md`: what slipped, why, and the **specific** rule change that prevents it. Land that rule change in this document in the same commit; do not "remember to fix it later."

No failure, no retro. A retro written to fill a template teaches that the template matters more than the rule.

## Branching and Commits

- **Trunk-based**: work lands on `main`, and `main` is always releasable. A worktree branch exists for the length of a task and is integrated by the orchestrator, not pushed, following the landing checklist in `.claude/skills/a9s-team-loop/SKILL.md`: signed-off hash equals the dispatched hash and nothing sits above it, cherry-pick onto a clean landing branch, full gates there, fast-forward `main`, acceptance on a fresh detached checkout, then delete the branch.
- **One commit per concern**. Refactor work follows the per-phase spec in `docs/historical/refactor/<phase>.md`.
- **Conventional Commits**: `feat:`, `fix:`, `refactor:`, `docs:`, `chore:`, `test:`, `ci:`.
- **Never `--no-verify`, never `--no-gpg-sign`**. Hook failures are diagnosed, not bypassed.
- **Never amend a published commit**. Always create a new commit.

## Bug Triage

- **P0 (critical)**: data corruption, crash on launch, security regression. Drop everything. Hotfix branch off `main`.
- **P1 (high)**: broken core workflow, real AWS profile fails. Schedule into the current sprint.
- **P2 (medium)**: edge case, demo-only, cosmetic. Schedule against the next release.
- **P3 (low)**: nice-to-have. Backlog only; never auto-promoted.

A bug fix follows the same lifecycle. The cheap path for `XS` bug fixes is Stages 1 → 3 → 4 → 5 → 6 → 7 (skip 2 and 6.5 if the change does not touch real-AWS surface). "I just changed one line" is how regressions hide.

Before the red test or the fix, ask whether the defect is architectural: two places computing the same fact, an invariant nothing enforces, or the same mistake possible at a site nobody has visited. If it is, fix the shape, not the instance.

## Incident & Rollback

If a regression lands in `main`:

1. Record an incident note: timestamp, symptoms, suspected commit.
2. If user-visible and not safely forward-fixable in <60 minutes: revert the offending commit. Reverts are commits; they go through Stage 5 (lightweight) and Stage 6.
3. After mitigation: a written post-incident note covering root cause, blast radius, what gate failed to catch it, and the gate change that prevents recurrence. The gate change lands the same week.

A regression that the process did not catch is a process bug, not a coder bug.

## Anti-patterns (call them out, fix them)

- **Naming a subagent as an owner or approver.** Subagents are tools; the developer owns the work.
- **Routing implementation work to a consult-only tool.** `a9s-devops` is advisory; PRs, branches, fixtures, tests, doc edits are real work, not consults.
- **"Test along with the code."** Tests precede implementation in commit order.
- **Pushing to find out.** `make ready-to-push` runs locally and green before any push; nothing downstream will catch what it misses.
- **Skipped gates.** A gate skipped is a gate deleted; either run it or remove it from the gate list.
- **Dual-authoring.** Two sources of truth for the same fact. Always wrong.
- **Documentation drift.** Docs that contradict code are a release blocker, not a backlog item.
- **Two agents in one worktree.** Parallelism belongs across tasks; inside a task the rounds are sequential.

## Updating this document

When the process changes, the change lands as a single commit that:

1. Edits this document.
2. Edits any enforcement (Makefile target, hook, CLAUDE.md pointer).
3. Mentions the retro that motivated the change, if applicable.

There is no parallel "process v2" doc. There is one document, and it always reflects the current rule.
