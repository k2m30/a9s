---
shortName: mwaa
name: Managed Airflow
awsApiRef: https://docs.aws.amazon.com/mwaa/latest/API/API_Environment.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# mwaa — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `mwaa`
- **Display name**: Managed Airflow
- **AWS API reference**: <https://docs.aws.amazon.com/mwaa/latest/API/API_Environment.html>
- **List API**: `ListEnvironments` (returns environment name strings only, paginated)
- **Describe API (if any)**: `GetEnvironment` (per environment, Wave 2)

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `alarm`, `ct-events`, `kms`, `logs`, `role`, `s3`, `sg`, `subnet`.

### `alarm`

- **Why related**: CloudWatch alarms on this environment's Airflow metrics — first triage stop during an incident. Airflow metrics are published under the `AmazonMWAA` namespace with an `Environment` dimension; `AWS/MWAA` carries the container, queue and database metrics.
- **How discovered**: cross-reference the already-loaded `alarm` list by namespace `AmazonMWAA` or `AWS/MWAA` and dimension `Environment` (or `EnvironmentName`) == environment name (workflow pivot; no ARN field on `Environment`).
- **Count shown**: yes.

### `kms`

- **Why related**: `KmsKey` encrypts the metadata database, logs, and queue.
- **How discovered**: read field `KmsKey` on the environment.
- **Count shown**: yes.

### `logs`

- **Why related**: five per-component log groups; a failed DAG run sends the operator straight to TaskLogs/SchedulerLogs.
- **How discovered**: read fields `LoggingConfiguration.{DagProcessingLogs,SchedulerLogs,WebserverLogs,WorkerLogs,TaskLogs}.CloudWatchLogGroupArn` on the environment, each when its module's `Enabled` is true ([API_ModuleLoggingConfiguration](https://docs.aws.amazon.com/mwaa/latest/API/API_ModuleLoggingConfiguration.html)).
- **Count shown**: yes.

### `role`

- **Why related**: `ExecutionRoleArn` is the role Airflow tasks assume for AWS access ("why can't my DAG write to S3").
- **How discovered**: read field `ExecutionRoleArn` on the environment.
- **Count shown**: yes.

### `s3`

- **Why related**: `SourceBucketArn` holds DAGs, requirements.txt, and plugins ("why isn't my DAG showing up").
- **How discovered**: read field `SourceBucketArn` on the environment.
- **Count shown**: yes.

### `sg`

- **Why related**: `NetworkConfiguration.SecurityGroupIds` — "why can't Airflow reach RDS / my internal API".
- **How discovered**: read field `NetworkConfiguration.SecurityGroupIds` on the environment.
- **Count shown**: yes.

### `subnet`

- **Why related**: `NetworkConfiguration.SubnetIds` — where the environment's ENIs live; AZ and routing debugging.
- **How discovered**: read field `NetworkConfiguration.SubnetIds` on the environment.
- **Count shown**: yes.

### `ct-events`

- **Why related**: audit trail for environment changes ("who ran UpdateEnvironment"). Universal pivot — applies to every registered type; see docs/related-resources.md §Policy.
- **How discovered**: CloudTrail LookupEvents by resource name.
- **Count shown**: yes.

Explicitly excluded: `vpc`, `sqs` and `vpce` — `docs/related-resources.md` § `mwaa`.

## 3. Attention / Issues Algorithm

**Source API**: [GetEnvironment](https://docs.aws.amazon.com/mwaa/latest/API/API_GetEnvironment.html)

Transcribed from `docs/attention-signals.md § Signals § DATA & ANALYTICS` row `mwaa`.

### 3.1 Wave 1 — zero extra API calls

The list API returns environment name strings only, so the fetcher reads each environment with `GetEnvironment` before it builds the row. Every signal below is computed from that response as the row is built, with no second pass. The pattern matches `eks`, `ng` and `ddb`.

AccessDenied contract: when the profile's role denies `mwaa:ListEnvironments`, the main-menu row shows the error state — never `0`. An operator who reads "0 environments" during an incident wrongly concludes the account runs no Airflow.

- **Signal**: `Status` in `CREATING` / `CREATING_SNAPSHOT` / `PENDING` / `UPDATING` / `ROLLING_BACK` / `MAINTENANCE`.
  - **State bucket**: Warning.
  - **API call**: `GetEnvironment`, one per environment.
  - **Cost shape**: per-resource.

- **Signal**: `Status == CREATING_SNAPSHOT`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Status == PENDING`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Status == UPDATING`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Status == ROLLING_BACK`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Status == MAINTENANCE`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Status` in `CREATE_FAILED` / `UPDATE_FAILED` / `UNAVAILABLE`.
  - **State bucket**: Broken.
  - **API call**: `GetEnvironment`, one per environment.
  - **Cost shape**: per-resource.

- **Signal**: `LastUpdate.Status == FAILED` on an `AVAILABLE` environment — the last update silently failed while the environment keeps serving the previous configuration ("my change didn't take"). Surface `LastUpdate.Error.ErrorMessage` (and a humanized `ErrorCode`) as the cause.
  - **State bucket**: Broken.
  - **API call**: `GetEnvironment`, one per environment (same call as above).
  - **Cost shape**: per-resource.

- **Signal**: `Status == UNAVAILABLE`.
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Status` in `DELETING` / `DELETED`.
  - **State bucket**: Dim. Tearing down or ended: the last-update and web-server findings are not shown.
  - **API call**: `GetEnvironment`, one per environment.
  - **Cost shape**: per-resource.

- **Signal**: `Status == DELETED`.
  - **State bucket**: Dim.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `LastUpdate.Status == FAILED` on `AVAILABLE`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `WebserverAccessMode` in `PUBLIC_ONLY` / `PUBLIC_AND_PRIVATE` — the Airflow webserver is reachable from the internet (still IAM-authed, but exposed; analogous to `dbi` `PubliclyAccessible`).
  - **State bucket**: Warning.
  - **API call**: `GetEnvironment`, one per environment (same call as above).
  - **Cost shape**: per-resource.

- **Signal**: `airflow:GetEnvironment` denied for a listed environment name — the row is KEPT with the name only ("you can't see it" ≠ "it isn't there"; live witness 2026-07-14: a readonly role allowed `ListEnvironments` but denied `GetEnvironment`, which must not fake an empty list). The per-name failures also aggregate into the fetch error (flash + `!` log).
  - **State bucket**: Warning.
  - **API call**: `GetEnvironment`, one per environment (the denial IS the response).
  - **Cost shape**: per-resource.

Deliberately not signals (a9s-devops 2026-07-14): any `LoggingConfiguration` component disabled (logging is opt-in per component and cost-driven; a warning would fire on most environments — noise, not signal; detail-view fact only) and `AirflowVersion` EOL (no stable AWS source for the deprecation schedule; a hardcoded table goes stale and lies; fact only).

- **Signal**: `GetEnvironment` answered with nothing usable.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Status` outside `EnvironmentStatus.Values()`.
  - **State bucket**: Warning. The row shows the value AWS reported.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

All signals come from `GetEnvironment` per environment (N+1; accounts run 1–5 environments, so the fan-out is small).

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: CloudWatch `AWS/MWAA` metrics: `SchedulerHeartbeat` (the classic MWAA-outage canary), DAG-processing `ImportErrors`/`TotalParseTime`, `QueuedTasks`/`RunningTasks`, worker/scheduler CPU+memory.
- OUT OF SCOPE: AirflowVersion-EOL check (no stable API source).

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `mwaa`: Wave 1 issue-colored rows only — this type registers no Wave 2 enricher, so nothing else bumps the count.
<!-- END GENERATED: badge -->

One row per signal from §3. `ListEnvironments` is opaque, so `GetEnvironment` runs as the row is built and every signal is Wave 1; yellow or red is the attention signal in the list, and the detail view's Attention section carries one entry per finding:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `Status == CREATING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `creating` |
| `Status == CREATING_SNAPSHOT` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `creating snapshot` |
| `Status == PENDING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `pending: awaiting VPC endpoints` |
| `Status == UPDATING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `updating` |
| `Status == ROLLING_BACK` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `rolling back: update failed` |
| `Status == MAINTENANCE` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `maintenance in progress` |
| `Status == CREATE_FAILED` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `create failed` |
| `Status == UPDATE_FAILED` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `update failed: rolled back` |
| `Status == UNAVAILABLE` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `unavailable: not stable` |
| `Status == DELETING` | 1 | Dim | n/a | S2, S4 | `deleting — environment teardown` |
| `Status == DELETED` | 1 | Dim | n/a | S2, S4 | `deleted` |
| `LastUpdate.Status == FAILED` on `AVAILABLE` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `last update failed` |
| `WebserverAccessMode` public | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `webserver public` |
| `GetEnvironment` denied | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `details denied` |
| `GetEnvironment` answered with nothing usable | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `details unavailable` |
| `Status` outside `EnvironmentStatus.Values()` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<status> (unrecognised)` |

Notes:

- Every mwaa signal moves the row off green: the colour is the signal, and per the color-findings conformance contract any issue-severity finding is colour-bearing. S1 is driven by all issue-coloured rows under the standard aggregation.
- When `LastUpdate.Status == FAILED` coincides with another signal row (e.g. `ROLLING_BACK`), S4 keeps the state cause with the `(+N)` suffix; the failed-update sentence still appears in S5.
- `WebserverAccessMode` reads in words. `LastUpdate.Error.ErrorCode` is AWS's own error code, the token an operator searches for, and its Error Code row quotes it as AWS wrote it.
- AccessDenied on `mwaa:ListEnvironments`: the main-menu row carries the error state, never `0` — "you can't see it" must be distinguishable from "it isn't there".
- `GetEnvironment` denied: an authorization failure renders `details denied`; a non-authorization describe failure (nil body, transient error) renders the neutral `details unavailable`.

## 4.1 UX review (two sentences)

At 3am every problem row names its cause in the Status column — `pending: awaiting VPC endpoints`, `rolling back: update failed`, `last update failed`, `webserver public` — so the operator can triage without opening detail. The one nuance that needs the detail view is the failed-update error message itself (`LastUpdate.Error.ErrorMessage`), which is too long for the list and lives in S5.

## 4.2 Detail Page

The detail also shows `NetworkConfiguration` and `AirflowConfigurationOptions` from `GetEnvironment`. No new read.

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above).
- Logging-component-disabled and AirflowVersion-EOL as attention signals — detail-view facts only (a9s-devops 2026-07-14: majority-fire noise / no stable EOL source).
- `sqs` and `vpce` related pivots (§2 Explicitly excluded).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").

## 6. Citations

- Related-panel target set (`alarm`, `ct-events`, `kms`, `logs`, `role`, `s3`, `sg`, `subnet`) — `docs/related-resources.md` § Per-type contract, row `mwaa`.
- Per-target discovery fields and exclusions (`vpc`, `sqs`, `vpce`) — `docs/related-resources.md` § `mwaa`.
- `alarm` pivot via `EnvironmentName` dimension — `a9s-devops (2026-07-14): possible=yes, worth=yes. First triage stop; join key is the env name, no ARN field.`
- `sqs` exclusion — `AWS SDK Go v2 — mwaa/types.Environment § CeleryExecutorQueue` (queue ARN in an AWS-owned account) + `a9s-devops (2026-07-14): possible=no (not drillable), worth=no. Pivot dead-ends in AccessDenied.`
- `vpce` exclusion — `AWS SDK Go v2 — mwaa/types.Environment § WebserverVpcEndpointService, § DatabaseVpcEndpointService` (endpoint-service names, not endpoint IDs) + `a9s-devops (2026-07-14): possible=no, worth=no.`
- Names-only list response — `AWS SDK Go v2 — mwaa § ListEnvironments`.
- Status enum and bucket mapping — `docs/attention-signals.md § Signals § DATA & ANALYTICS` row `mwaa`; `AWS SDK Go v2 — mwaa/types.Environment § Status` (all twelve values documented on the SDK shape, incl. PENDING "paused until you create the required VPC endpoints", UPDATE_FAILED "restored to its previous state … ready to use", UNAVAILABLE "did not return to its previous state and is not stable").
- `LastUpdate.Status == FAILED` finding + error surface — `docs/attention-signals.md § Signals § DATA & ANALYTICS` row `mwaa`; `AWS SDK Go v2 — mwaa/types.Environment § LastUpdate` (`LastUpdate.Status`, `LastUpdate.Error.ErrorMessage`); `a9s-devops (2026-07-14): possible=yes, worth=yes. "My change didn't take" case; Warning not Broken because the environment still serves.`
- `WebserverAccessMode` public finding — `docs/attention-signals.md § Signals § DATA & ANALYTICS` row `mwaa`; `AWS SDK Go v2 — mwaa/types.Environment § WebserverAccessMode`; `a9s-devops (2026-07-14): possible=yes, worth=yes (low-severity). Analogous to dbi PubliclyAccessible.`
- Logging-disabled and AirflowVersion-EOL exclusions — `a9s-devops (2026-07-14): possible=yes, worth=no. Majority-fire noise / no stable EOL source.`
- AccessDenied honest-degradation contract — `a9s-devops (2026-07-14): worth=yes. "0 environments" during an incident misdirects triage; error state, never 0.`
- Wave 3 metric names — `docs/attention-signals.md § Not yet implemented`.
- S1–S5 surface definitions — `docs/attention-signals.md § Visualization Surfaces`.
- Read-only invariant — `docs/architecture.md` § "What is a9s?".

<!-- BEGIN GENERATED: header -->
mwaa — DATA & ANALYTICS. Status key: `status` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| mwaa.warn.creating | creating | warn | wave1 | The environment is still being provisioned, so Airflow is not reachable and nothing it schedules is running yet. Wait for it to become available; provisioning takes tens of minutes and a much longer wait points at the VPC endpoints or the execution role. |
| mwaa.warn.creating_snapshot | creating snapshot | warn | wave1 | The metadata database is being snapshotted before an update, so the environment is briefly read-only and scheduling is paused. Nothing to do; let it finish before starting another change. |
| mwaa.warn.pending | pending: awaiting VPC endpoints | warn | wave1 | Creation is waiting for the VPC endpoints the environment needs, so it will sit here indefinitely until they exist. Create the required interface endpoints in the environment's VPC, or let AWS create them by using a VPC with the right access mode. |
| mwaa.warn.updating | updating | warn | wave1 | An update is being applied, so workers and the web server are being replaced and a task can be interrupted and retried. Confirm your pipelines tolerate a retry, and wait for the environment to become available before starting another change. |
| mwaa.warn.rolling_back | rolling back: update failed | warn | wave1 | An update failed and the environment is restoring its previous metadata snapshot, so scheduling is stopped until it finishes. Wait for it to come back, then read the logs for what the update tripped on before retrying. |
| mwaa.warn.maintenance | maintenance in progress | warn | wave1 | AWS is applying scheduled maintenance, so the environment can be briefly unavailable and a task running across the window may be retried. Nothing to fix; move the maintenance window if it keeps landing on your peak. |
| mwaa.broken.create_failed | create failed | broken | wave1 | The environment never came up, so no Airflow scheduler, web server or worker exists and every scheduled pipeline behind it has stopped. Read the environment's CloudWatch logs for the failing step, usually the execution role or the VPC endpoints, then delete it and create it again. |
| mwaa.broken.update_failed | update failed: rolled back | broken | wave1 | The update did not take and the environment was rolled back, so it is running and serving on its previous configuration while the change you asked for is not applied. Read the logs for what the update tripped on before retrying it. |
| mwaa.broken.unavailable | unavailable: not stable | broken | wave1 | The environment failed and did not recover on its own, so it is neither serving nor going to. Open a support case; an environment in this state cannot be repaired from the console and recreating it is the usual outcome. |
| mwaa.dim.deleting | deleting — environment teardown | dim | wave1 | — |
| mwaa.dim.deleted | deleted | dim | wave1 | — |
| mwaa.warn.unrecognised_status | <status> (unrecognised) | warn | wave1 | Amazon MWAA reports an environment status a9s does not recognise, so a9s cannot tell whether Airflow is scheduling. Check the environment in the MWAA console before relying on it. |
| mwaa.warn.last_update_failed | last update failed | warn | wave1 | The last update to this environment failed, so it is still running its previous configuration; the error code and message are listed below. Fix the cause and update again. |
| mwaa.warn.webserver_public | webserver public | warn | wave1 | The Airflow web server answers from the public internet, so its login page is reachable by anyone; the access mode is listed below. Switch the environment to private-only access from your VPC. |
| mwaa.warn.details_denied | details denied | warn | wave1 | Reading this environment was denied, so its configuration and health are unjudged rather than clean. Grant the role you browse with permission to read the environment, then refresh. |
| mwaa.warn.details_unavailable | details unavailable | warn | wave1 | The per-item describe call for this row failed, so a9s can show its name and nothing about its posture — the row is unjudged, not healthy. Retry the refresh; if it persists, check the service's health and whether the call is being throttled. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| alarm | CW Alarms | yes |
| kms | KMS Key | no |
| logs | Log Groups | no |
| role | IAM Roles | no |
| s3 | S3 Buckets | no |
| sg | Security Groups | no |
| subnet | Subnets | no |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
