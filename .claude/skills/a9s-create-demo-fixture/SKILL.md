---
name: a9s-create-demo-fixture
description: Create or extend the demo fixtures and the demo fake for one resource type, connected to the sibling fixtures so every related pivot resolves, and faithful to the AWS request contract. Used in round 0 of `a9s-implement-resource` or when a type needs new demo or test data.
argument-hint: <shortName>
allowed-tools:
  - Read
  - Glob
  - Grep
  - Bash(go doc *)
  - Bash(go test *)
  - Bash(ls *)
  - Bash(rg *)
  - Bash(make build)
  - Write
  - Edit
---

# a9s Demo Fixture Skill

Produce **realistic, graph-connected** demo fixtures for one resource type, and the demo fake that serves them, that both `./a9s --demo` and the test suites import. A type's fixtures live in one file under `core/demo/fixtures/` — the existing file that already holds the type, or `<shortName>.go` for a new type. No duplication between demo and test data.

## Why this skill exists

A fixture that compiles and passes its own unit tests is not enough. The demo is the product's showroom — an operator opens `./a9s --demo`, navigates to the resource list, opens the detail view, and expects every pivot in the related panel to render a sensible count. If the dbi fixture references `kms-key/abcd-1234` but no KMS fixture has that key, the `kms` related row shows `0` and the demo looks broken — even though the fetcher, the related checker, and the unit tests are all correct. The graph must be stitched.

Writing the fixture blind is not the hard part. The hard part is:

1. Knowing what IDs/ARNs every related-panel checker actually reads, so the fixture references values that exist in sibling fixture files.
2. Covering the state matrix the spec describes (one fixture per Wave 1/Wave 2 state in §3–§4).
3. Appending matching entries to sibling fixture files (alarm dimensions, CloudTrail events, snapshots) so the cross-resource graph lights up.
4. Knowing when not to add a fixture to the demo file (adversarial nil-pointer / error-path fixtures corrupt the demo and belong inline in tests).
5. The fake must answer like AWS — pages, filters, omitted fields, refused calls — or tests on it cannot fail for the defects external review finds most.

## Inputs

- `<shortName>` — the resource type, e.g. `dbi`, `ec2`, `lambda`.
- The fixture rows in `TASKDIR/spec.md` (see `a9s-team-loop`).

## Files the skill reads

- `docs/resources/<shortName>.md` — spec, for state coverage, §1 list call contract and §2 related-panel targets.
- The type's catalog entry (`ShortName: "<shortName>"` in `core/aws/catalog_<category>.go`): `Related`, `Navigable`, `ListOmits`, and the checkers it names, to know exactly which fields each pivot reads.
- The existing fixture file for the type, if any (read it so we extend rather than duplicate).
- `core/demo/fixtures/<peer>.go` for every related-panel target — to check whether the IDs/ARNs this fixture references already exist and to plan sibling updates.
- The type's fake in `core/demo/fakes/`.

Not read: `tests/**` — test files never influence demo fixture design.

## Fixture shape

Follow the shape of `core/demo/fixtures/dbi.go`: a typed struct (`DBIFixtures`), a constructor (`NewDBIFixtures()`), exported ID/ARN constants (`ProdDbiID`, `ProdDbiARN`), a baseline plus mutators.

- **Raw SDK types only** (e.g. `rdstypes.DBInstance`, not `resource.Resource`). The demo app runs the real fetcher over these; tests feed them into fetchers directly. Single source of truth.
- **Exported stable IDs/ARNs as `const`** so sibling fixture files reference them by symbol, not by string literal. When the ID needs to change, one rename ripples through.
- **Each state variant is its own element** in the slice — one row per state the spec demos. Prefer a `baseline*()` helper + mutator functions (`withStatus`, `withPendingModifiedClass`, etc.) so shared fields stay in one place.

## Adversarial fixtures — out of scope

These stay inline in the test file with a comment:

- Nil pointers on fields the spec marks required (the demo would crash or render "(nil)").
- Malformed/unparseable AWS responses (bad ARN format, empty identifier).
- API error paths (timeouts, throttling, permission denied) that a test drives on its own fake.
- Resources the spec explicitly marks Wave 3 / out-of-scope. The demo should not display what the spec says not to display.

The demo fake's own refusals of malformed input (phase 5) are in scope: they are how AWS answers, not test data.

## Phases

### Phase 0 — Intake

Confirm the fixture rows in `TASKDIR/spec.md` and `docs/resources/<shortName>.md` §2 (related targets) are readable.

List the contents of `core/demo/fixtures/` to see which sibling files exist. Note any missing peers the related panel needs.

### Phase 1 — Build the coverage matrix

From the task spec, list each fixture with:

- Its purpose (which test / which demo state).
- The state bucket it represents (Healthy / Warning / Broken / Dim).
- Whether it is adversarial (excluded from this skill's scope).

From the spec §2, list every related-panel target for this resource. For each, read the checker the catalog entry's `Related` names and record the exact AWS field the checker reads (e.g. `DBInstance.VpcSecurityGroups[].VpcSecurityGroupId` for `sg`).

### Phase 2 — Graph plan (cross-file references)

Plan every §2 pivot against the sibling fixtures; record the plan in the round log. For each target:

- Read the sibling fixture file.
- Check whether the ID/ARN the fixture references exists in the sibling's constructor output.
- If not, plan a sibling update: append one realistic entry that matches this fixture's reference.

The graph-root row and its targets use an ID, a name and an ARN that all differ, so a checker that returns the wrong form lands nothing. At least half of the pivots get two or more targets (`TestScenario_GraphRootAtLeastHalfPivotsCountGE2`).

### Phase 3 — Write the fixture file

- Exported `const` block for every ID/ARN this fixture defines (for sibling files to reference by symbol).
- Baseline constructor + mutator helpers.
- One entry per non-adversarial fixture in the coverage matrix, plus the request-contract rows: an item on the second page, an item the default filter excludes.
- No adversarial fixtures (they belong inline in tests).

### Phase 4 — Sibling file updates

Apply the phase-2 plan. For each sibling file:

- Append the new entries to the existing constructor.
- Reference IDs by the `const` symbols exported from this type's fixture file (fixture files may depend on each other; this is how the graph connects).
- Alarms: add MetricAlarm entries with `Dimensions=[{Name=<field>, Value=<fixture const>}]` matching this resource type's CloudWatch dimension name.
- CloudTrail events: add LookupEvents entries with `Resources=[{ResourceName=<fixture const>}]` for the write APIs spec §2 names for the `ct-events` pivot.
- Parent / child / peer graphs: if the resource has a parent (e.g. dbc for aurora members), add a parent fixture that references this one via its `Members[]` or equivalent field.

### Phase 5 — The fake

Services use typed fakes in `core/demo/fakes/`; `registerAllHandlers` (`core/demo/handlers.go`) serves only the HTTP-level calls (STS, Cost Explorer). The type's fake answers as spec §1 says AWS does:

1. List calls return pages and require the token for the next page, with the type's fixtures spread over at least two pages.
2. Request filters and AWS defaults are applied: an empty filter returns what AWS returns by default, not everything.
3. List answers go through `listAnswer` (`core/demo/fakes/list_omits.go`), so the catalog `ListOmits` fields are empty.
4. Every `*Arn` parameter rejects a non-ARN with the service's own error code (`validateARN` in `core/demo/fakes/ec2.go` returns `ValidationError`; `validateSFNArn` in `core/demo/fakes/sfn.go` returns `InvalidArn`).
5. A not-found ID returns the service's not-found error (`core/demo/fakes/notfound.go`).

Most fakes do not page yet. Put the pager in `core/demo/fakes` once and reuse it, rather than one per fake.

### Phase 6 — Check

1. `make build`.
2. `go test -tags integration ./tests/integration -run 'TestScenario_RelatedDrillThrough_All|TestScenario_GraphRootAtLeastHalfPivotsCountGE2' -count=1`.

### Phase 7 — Report

Report in the round log: files changed, sibling entries added, the two test results.

## What this skill does not do

- Does not write under `tests/` — QA owns tests.
- Does not edit the fetcher, related checker, or enricher. The fake is in scope (phase 5).
- Adds no lifecycle state the spec does not list; request-contract rows (second page, filter-excluded item) are required.
- Does not duplicate an existing sibling entry. If `vpc-abc` already exists in `ec2.go`, the new dbi fixture references it by the sibling's const; it does not add a second VPC with the same ID.
- Commits with the dev round per `a9s-team-loop`; does not push.
