---
shortName: athena
name: Athena Workgroups
awsApiRef: https://docs.aws.amazon.com/athena/latest/APIReference/API_WorkGroup.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# athena — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `athena`
- **Display name**: Athena Workgroups
- **AWS API reference**: <https://docs.aws.amazon.com/athena/latest/APIReference/API_WorkGroup.html>
- **List API**: `ListWorkGroups` — returns `WorkGroupSummary[]`. The SDK confirms `Name`, `State`, `CreationTime`, `Description`, `EngineVersion` are on the summary shape, so the Wave 1 `State` signal is reachable with zero extra calls.
- **Describe API (if any)**: `GetWorkGroup` per workgroup — used in Wave 2 to read `Configuration.EnforceWorkGroupConfiguration` and `Configuration.ResultConfiguration.EncryptionConfiguration`, neither of which is on `WorkGroupSummary`.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `ct-events`, `kms`, `logs`, `role`, `s3`.

### `kms`

- **Why related**: KMS key encrypting Athena query results written to S3 (workgroup result encryption).
- **How discovered**: The keys the workgroup configuration names: `ResultConfiguration.EncryptionConfiguration.KmsKey`, `ManagedQueryResultsConfiguration.EncryptionConfiguration.KmsKey` and `CustomerContentEncryptionConfiguration.KmsKey` ([API_WorkGroupConfiguration](https://docs.aws.amazon.com/athena/latest/APIReference/API_WorkGroupConfiguration.html)).
- **Count shown**: yes (up to three keys: query results, managed query results and customer content).

### `logs`

- **Why related**: CloudWatch Log group where the workgroup publishes query/session logs (Spark workgroups) — first stop when investigating why a query or session failed.
- **How discovered**: call `GetWorkGroup`; read `Configuration.MonitoringConfiguration.CloudWatchLoggingConfiguration.LogGroup` when `Enabled==true`. Cross-reference the loaded `logs` list by log-group name. Logging disabled or not configured is a proven 0 — `PublishCloudWatchMetricsEnabled` is a metrics switch and names no log group, and no group name is derived from the workgroup name. Logging enabled with no `LogGroup`, or a `GetWorkGroup` that fails, leaves the row unknown.
- **Count shown**: yes (0 or 1).

### `role`

- **Why related**: Execution role the workgroup assumes to access user data (Spark sessions and IAM Identity Center enabled workgroups). For SQL-only workgroups the role is user-policy-based and not stored on the workgroup.
- **How discovered**: call `GetWorkGroup`; read `Configuration.ExecutionRole` (an IAM role ARN). Cross-reference the loaded `role` list by ARN. a9s-devops: `ExecutionRole` is populated only for Spark / IAM IC workgroups; for SQL-only workgroups the pivot is suppressed (count=0) and operators go to CloudTrail events instead. `docs/related-resources.md` § `athena` itself flags `role` as a 1/6-audit borderline pivot, consistent with this partial-field reality.
- **Count shown**: yes (0 or 1 depending on workgroup type).

### `s3`

- **Why related**: S3 bucket where query results are written (`OutputLocation`). Operators pivot here to find the actual result CSV/Parquet, check result retention/lifecycle, or diagnose "result not found" errors.
- **How discovered**: call `GetWorkGroup`; read `Configuration.ResultConfiguration.OutputLocation` (an `s3://bucket/path` URI), parse out the bucket name, and cross-reference the loaded `s3` list by bucket name.
- **Count shown**: yes (0 or 1 — one output location per workgroup).

### `ct-events`

- **Why related**: Universal pivot — who created, updated, enabled, or disabled this workgroup; which principals ran queries or changed its configuration.
- **How discovered**: pre-built CloudTrail query scoped to the workgroup name (Athena events reference workgroups by `Name`, not ARN, in CloudTrail event payloads).
- **Count shown**: unknown (CloudTrail queries are windowed; a reliable total isn't available without a separate count call).
- Universal pivot — applies to every registered type; see `docs/related-resources.md` §Policy.

## 3. Attention / Issues Algorithm

**Source API**: [GetWorkGroup](https://docs.aws.amazon.com/athena/latest/APIReference/API_GetWorkGroup.html)

Transcribed from `docs/attention-signals.md § Signals § DATA & ANALYTICS` row `athena`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

- **Signal**: `State == DISABLED`.
  - **State bucket**: Warning.
  - **How obtained**: `WorkGroupSummary.State` from `ListWorkGroups`. Admin-off — the workgroup exists but will reject new query submissions.

- **Signal**: `GetWorkGroup` was denied for this workgroup.
  - **State bucket**: Warning.
  - **How obtained**: the list fetch reads each workgroup's configuration with `GetWorkGroup` to fill the result location and cost cap columns. A workgroup whose read failed keeps its listed state; its result location and cost cap cells stay empty because nothing read them, and the row's finding says so; a workgroup the call reports gone was deleted after the list call and is dropped without a failure.

- **Signal**: `GetWorkGroup` failed for this workgroup for any reason but a denial.
  - **State bucket**: Warning.
  - **How obtained**: as above; the row reads `details unavailable` instead of `details denied`.

- **Signal**: `State` outside `WorkGroupState.Values()`.
  - **State bucket**: Warning. The row shows the value AWS reported.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal.

- **Signal**: `Configuration.EnforceWorkGroupConfiguration == false` and
  `Configuration.EnableMinimumEncryptionConfiguration` not `true`. With minimum
  encryption on, no query can drop below the workgroup's encryption, so the
  workgroup is not flagged.
  - **State bucket**: Warning.
  - **API call**: `GetWorkGroup` per workgroup.
  - **Cost shape**: per-resource. A workgroup that does not force its settings leaves every setting it defines advisory — the client chooses.

- **Signal**: `Configuration.ResultConfiguration.EncryptionConfiguration == nil`
  on a workgroup that does not store results in Athena owned storage
  (`ManagedQueryResultsConfiguration.Enabled`), where they are always encrypted.
  - **State bucket**: Warning.
  - **API call**: same `GetWorkGroup` per workgroup — no additional call.
  - **Cost shape**: per-resource. Query results land in S3 unencrypted, so whatever a query returns is readable by anyone who can read the bucket. Evaluated independently of enforcement: a workgroup can fail either without the other.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: `ListQueryExecutions` + `BatchGetQueryExecution` failure-rate per workgroup.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `athena`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `State == DISABLED` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `disabled` |
| `EnforceWorkGroupConfiguration == false` without minimum encryption | 2 | Warning | `~` | S2, S3, S4, S5 | `settings can be overridden per query` |
| `ResultConfiguration.EncryptionConfiguration == nil` without Athena owned storage | 2 | Warning | `~` | S2, S3, S4, S5 | `result encryption not set` |
| `GetWorkGroup` was denied for this workgroup | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `details denied` |
| `GetWorkGroup` failed for this workgroup for any reason but a denial | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `details unavailable` |
| `State` outside `WorkGroupState.Values()` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<state> (unrecognised)` |

Rules for filling list and detail text:

- Banned words (internal jargon must never appear here): `Wave 1`, `Wave 2`, `Wave 3`, `finding`, `enrichment`, `probe`, `truncated`, `lower bound`, `bucket`, `severity`.
- A bare state keyword (`DORMANT`, `stopped`, `available`, `failed`) in the List text column is not acceptable. Pair it with the cause, or put the cause in the adjacent description column. Tests will assert the cause is present.
- For signals that legitimately have no operator-actionable cause (e.g. pure `Healthy`), you may omit the row from this table entirely; §3 still describes it.
- Keep the List text short enough to fit: ≤ 40 chars. The Detail cell quotes the finding's Detail constant verbatim, however long it is.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? All problem rows are self-explanatory in the list — a yellow row reading `disabled` tells the operator the workgroup is admin-off, and a yellow row reading `result encryption not set` names the exposure and where to fix it. The two governance settings are two rows rather than one merged phrase, because a workgroup that enforces its settings can still leave result encryption to the bucket default, and a merged cell could name only the first. Operator can triage without opening detail.

## 4.2 Detail Page

The detail also shows `Configuration`, held from `GetWorkGroup`: where results go, how they are encrypted and with which limit. No new read.

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").
- `role` pivot for SQL-only workgroups — a9s-devops: possible=partial (ExecutionRole is nil on SQL workgroups), worth=marginal; surface only when the field is populated, do not synthesize a role by reading IAM policies.

## 6. Citations

- a9s golden doc — athena contract row (related targets and AWS API URL) — `docs/related-resources.md` § Per-type contract, row `athena`, and § `athena` subsection.
- a9s golden doc — Wave 1 `State==ENABLED`/`DISABLED` mapping — `docs/attention-signals.md § Signals § DATA & ANALYTICS` row `athena`.
- a9s golden doc — Wave 2 `EnforceWorkGroupConfiguration==false`, `ResultConfiguration.EncryptionConfiguration==nil` — `docs/attention-signals.md § Signals § DATA & ANALYTICS` row `athena`.
- a9s golden doc — Wave 3 `ListQueryExecutions`/`BatchGetQueryExecution` is out of scope — `docs/attention-signals.md § Not yet implemented`.
- a9s golden doc — read-only invariant — `docs/architecture.md` § "a9s is a read-only terminal UI for AWS".
- AWS Go SDK v2 — `ListWorkGroups` returns `WorkGroupSummary` with `Name`, `State`, `CreationTime`, `Description`, `EngineVersion` — `AWS SDK Go v2 — service/athena/types.WorkGroupSummary § State`.
- AWS Go SDK v2 — `State` enum values `ENABLED`/`DISABLED` — `AWS SDK Go v2 — service/athena/types.WorkGroupState § WorkGroupStateEnabled`.
- AWS Go SDK v2 — `GetWorkGroup` returns `WorkGroup.Configuration` (not on `WorkGroupSummary`) — `AWS SDK Go v2 — service/athena/types.WorkGroup § Configuration`.
- AWS Go SDK v2 — `EnforceWorkGroupConfiguration`, `ResultConfiguration`, `ExecutionRole`, `CustomerContentEncryptionConfiguration`, `MonitoringConfiguration` all on `WorkGroupConfiguration` — `AWS SDK Go v2 — service/athena/types.WorkGroupConfiguration § EnforceWorkGroupConfiguration, § ResultConfiguration, § ExecutionRole`.
- AWS Go SDK v2 — `OutputLocation` (S3 URI) and `EncryptionConfiguration` on `ResultConfiguration` — `AWS SDK Go v2 — service/athena/types.ResultConfiguration § OutputLocation, § EncryptionConfiguration`.
- AWS Go SDK v2 — `KmsKey` on `EncryptionConfiguration` (populated when `EncryptionOption` is `SSE_KMS` or `CSE_KMS`) — `AWS SDK Go v2 — service/athena/types.EncryptionConfiguration § KmsKey`.
- AWS Go SDK v2 — `CloudWatchLoggingConfiguration.LogGroup` — `AWS SDK Go v2 — service/athena/types.CloudWatchLoggingConfiguration § LogGroup`.
- a9s-devops consultation — glue discovery via region-local Glue Jobs list (no per-workgroup field) — `a9s-devops (2026-04-20): possible=yes, worth=yes. Athena↔Glue binding is namespace-level; Glue Data Catalog is account/region-scoped. Operator workflow: failed query → pivot to Glue Jobs that populate the referenced tables.`
- a9s-devops consultation — role pivot is partial (Spark/IAM IC only) via `Configuration.ExecutionRole` — `a9s-devops (2026-04-20): possible=yes (partial), worth=yes. Spark workgroups have ExecutionRole; SQL-only workgroups fall back to ct-events for audit. Matches the 1/6-audit borderline note in docs/related-resources.md § athena.`
- a9s-devops consultation — count shown = yes for kms/logs/role/s3 (singular fields when set); glue = yes (region count); ct-events = unknown (windowed CloudTrail queries) — `a9s-devops (2026-04-20): possible=yes, worth=yes. Per-target singular or account-wide; consistent with acm/s3/ec2 specs in docs/resources/.`

<!-- BEGIN GENERATED: header -->
athena — DATA & ANALYTICS. Status key: `state` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| athena.workgroup-disabled | disabled | warn | wave1 | Every query submitted to this workgroup is rejected, so whatever schedules work through it is failing rather than running slowly. Re-enable the workgroup if that was not deliberate, or repoint the callers at a workgroup that is accepting queries. |
| athena.state.unrecognised | <state> (unrecognised) | warn | wave1 | Athena reports a workgroup state a9s does not recognise, so a9s cannot tell whether the workgroup accepts queries. Check it in the Athena console before relying on it. |
| athena.warn.details_denied | details denied | warn | wave1 | Reading this workgroup's configuration was denied, so its result location and per-query scan cap are unknown rather than unset. Grant the role you browse with permission to read the workgroup, then refresh. |
| athena.warn.details_unavailable | details unavailable | warn | wave1 | The per-item describe call for this row failed, so a9s can show its name and nothing about its posture — the row is unjudged, not healthy. Retry the refresh; if it persists, check the service's health and whether the call is being throttled. |
| athena.settings-not-enforced | settings can be overridden per query | warn | wave2 | Every query submitted to this workgroup may override the settings it defines, so the result location and encryption configured here are advisory rather than binding. Turn on the workgroup's configuration enforcement so its settings apply to every query. |
| athena.results-unencrypted | result encryption not set | warn | wave2 | The workgroup sets no encryption for query results, so they take whatever default the results bucket applies (S3-managed keys at minimum), a key the workgroup neither chooses nor controls access through. Set an encryption option on the workgroup's result configuration so every result is encrypted the way the workgroup requires. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| s3 | S3 Buckets (results) | no |
| kms | KMS Keys | yes |
| logs | Log Groups | no |
| role | IAM Roles | no |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
