---
shortName: dbi
name: DB Instances
awsApiRef: https://docs.aws.amazon.com/AmazonRDS/latest/APIReference/API_DBInstance.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# dbi — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `dbi`
- **Display name**: DB Instances
- **AWS API reference**: <https://docs.aws.amazon.com/AmazonRDS/latest/APIReference/API_DBInstance.html>
- **List API**: `DescribeDBInstances`
- **Describe API (if any)**: `DescribePendingMaintenanceActions` (one account-wide call) — used by Wave 2 to discover scheduled maintenance. No per-instance `Describe*` is required on top of the list API; `DescribeDBInstances` already returns the full `DBInstance` shape.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `alarm`, `dbc`, `eni`, `kms`, `logs`, `dbi-snap`, `role`, `secrets`, `sg`, `subnet`, `vpc`, `ct-events`.

### `alarm`

- **Why related**: CloudWatch alarms on CPU/Storage/Connections — the first place an on-call engineer looks when an RDS instance starts misbehaving.
- **How discovered**: cross-reference the already-loaded `alarm` list by `MetricAlarm.Dimensions[].Name == "DBInstanceIdentifier"` matching `DBInstanceIdentifier` on this instance — a9s-devops: the only scalable discovery path is the cached-sibling scan; calling `DescribeAlarms` per DB instance does not scale for accounts with hundreds of alarms.
- **Count shown**: yes — a9s-devops: the alarm list is already loaded in cache, so an exact count is cheap and directly tells the operator "how many alerts are watching this DB".

### `dbc`

- **Why related**: Aurora instance → cluster. The cluster owns endpoints, failover policy, and backup configuration the operator needs to reason about.
- **How discovered**: read `DBClusterIdentifier` on the `DBInstance`; look up the already-loaded `dbc` list by that ID (engines outside a cluster leave the field empty and the row is simply absent). A Neptune instance names its cluster, but DB Clusters does not list Neptune, so the count is a proven 0.
- **Count shown**: yes — 0 for stand-alone instances and Neptune members, 1 for Aurora and DocumentDB members.

### `eni`

- **Why related**: DB instances back onto ENIs — reachability problems (SG rule changes, subnet route changes, AZ failures) manifest at the ENI level, and operators need to see which ENI is attached where.
- **How discovered**: `DescribeNetworkInterfaces(Filters=[{Name=requester-id,Values=amazon-rds}, {Name=vpc-id,Values=<DBSubnetGroup.VpcId>}])`, then filter client-side where `Description` begins with `RDSNetworkInterface` for this instance identifier — a9s-devops: RDS-owned ENIs are not referenced by field on `DBInstance`; the service-owned filter + description-prefix match is the documented workflow; possible=yes, worth=yes because ENI disappearance is a common root cause for "DB unreachable".
- **Count shown**: no — the matches are candidates (heuristic coverage): an ENI records no DB instance, and another instance sharing a security group shares its ENIs. Rendered as a blank, navigable row.

### `kms`

- **Why related**: `KmsKeyId` — storage encryption key. Key disabled, pending deletion, or rotation failure directly breaks the DB.
- **How discovered**: read `KmsKeyId` on the `DBInstance`; look up the already-loaded `kms` list by ARN/KeyId.
- **Count shown**: yes — always 0 when `StorageEncrypted==false`, 1 when encrypted.

### `logs`

- **Why related**: DB engine log exports (e.g. `/aws/rds/instance/<id>/error`) — operators tail these during incident triage.
- **How discovered**: derive log group names from `DBInstanceIdentifier` + `EnabledCloudwatchLogsExports[]` using the AWS-documented pattern `/aws/rds/instance/<DBInstanceIdentifier>/<export-type>`; look up the already-loaded `logs` list by exact log-group name — a9s-devops: the names are deterministic from two fields that come for free on `DescribeDBInstances`; possible=yes, worth=yes because engine logs are the primary non-metric observability surface for RDS.
- **Count shown**: yes — equals `len(EnabledCloudwatchLogsExports)`.

### `dbi-snap`

- **Why related**: Snapshots of this instance — operators pivot here to verify recent backup success or to plan a restore.
- **How discovered**: cross-reference the already-loaded `dbi-snap` list with the same parent match as `dbi-snap` §2 `dbi`: `DBSnapshot.DbiResourceId == DBInstance.DbiResourceId` when the snapshot carries one, `DBSnapshot.DBInstanceIdentifier` otherwise. A cross-region or cross-account copy (`SourceDBSnapshotIdentifier` set) never counts. No extra API call.
- **Count shown**: yes.

### `role`

- **Why related**: `MonitoringRoleArn` / S3-integration role — enhanced monitoring and S3 import/export both break silently if the role is missing or its trust policy is wrong.
- **How discovered**: read `MonitoringRoleArn` plus `AssociatedRoles[].RoleArn` on the `DBInstance`; look up the already-loaded `role` list by role name (parse ARN).
- **Count shown**: yes — 0 to N.

### `secrets`

- **Why related**: Secrets Manager entries holding master credentials. When app connections fail with "access denied", the password in Secrets Manager is the first suspect.
- **How discovered**: read `MasterUserSecret.SecretArn` on the `DBInstance`; look up the already-loaded `secrets` list by ARN — a9s-devops: this field only exists when RDS-managed passwords are enabled; for classic password-auth instances the field is nil and the row is simply absent; possible=yes, worth=yes.
- **Count shown**: yes — 0 or 1.

### `sg`

- **Why related**: `VpcSecurityGroups` — SGs attached to the instance. SG rule changes are the most common cause of "suddenly can't connect" and the operator needs one keypress to see them.
- **How discovered**: read `VpcSecurityGroups[].VpcSecurityGroupId` on the `DBInstance`; look up the already-loaded `sg` list by group ID.
- **Count shown**: yes — typically 1–5.

### `subnet`

- **Why related**: `DBSubnetGroup.Subnets` — subnets the instance spans. An operator checking AZ/zonal failure patterns pivots here.
- **How discovered**: read `DBSubnetGroup.Subnets[].SubnetIdentifier` on the `DBInstance`; look up the already-loaded `subnet` list by subnet ID.
- **Count shown**: yes.

### `vpc`

- **Why related**: `DBSubnetGroup.VpcId` — the VPC that hosts the DB, needed to reason about routing, flow logs, peering.
- **How discovered**: read `DBSubnetGroup.VpcId` on the `DBInstance`; look up the already-loaded `vpc` list by VPC ID.
- **Count shown**: yes — always 1.

### `ct-events`

- **Why related**: Audit trail for DB config / `ModifyDBInstance`. "Who changed this and when" is the universal incident question.
- **How discovered**: `LookupEvents` with `LookupAttributes=[{AttributeKey=ResourceName,AttributeValue=<DBInstanceIdentifier>}]` — universal pivot, applies to every registered type; see `docs/related-resources.md` §Policy.
- **Count shown**: unknown — a9s-devops: CloudTrail `LookupEvents` returns windowed results; the panel typically shows a page rather than a total count, so "N" is misleading.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeDBInstances](https://docs.aws.amazon.com/AmazonRDS/latest/APIReference/API_DescribeDBInstances.html)

Transcribed from `docs/attention-signals.md § Signals § DATABASES & STORAGE` row `dbi`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

The lifecycle rows map every status in the DB instance status tables of the Amazon RDS User Guide ("Viewing Amazon RDS DB instance status") and the Amazon Aurora User Guide ("Viewing DB instance status in an Aurora cluster"). `dbc` reads its status through the same rule, so `stopped` and a status in neither table render alike on both.

- **Signal**: `DBInstanceStatus` in transitional set (`backing-up`, `backtracking`, `configuring-enhanced-monitoring`, `configuring-iam-database-auth`, `configuring-log-exports`, `converting-to-vpc`, `creating`, `delete-precheck`, `maintenance`, `modifying`, `moving-to-vpc`, `rebooting`, `renaming`, `resetting-master-credentials`, `starting`, `stopping`, `storage-config-upgrade`, `storage-initialization`, `storage-optimization`, `upgrading`) → Warning.
  - **State bucket**: Warning.
  - **How obtained**: `DBInstance.DBInstanceStatus` on the `DescribeDBInstances` response.

- **Signal**: `DBInstanceStatus == inaccessible-encryption-credentials-recoverable` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `DBInstance.DBInstanceStatus` on the `DescribeDBInstances` response.

- **Signal**: `DBInstanceStatus == incompatible-create` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `DBInstance.DBInstanceStatus` on the `DescribeDBInstances` response.

- **Signal**: `DBInstanceStatus == insufficient-capacity` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `DBInstance.DBInstanceStatus` on the `DescribeDBInstances` response.

- **Signal**: `DBInstanceStatus == upgrade-failed` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `DBInstance.DBInstanceStatus` on the `DescribeDBInstances` response.

- **Signal**: `DBInstanceStatus` is in neither AWS table → Warning, `<status> (unrecognised)`, with a detail saying a9s does not recognise it.
  - **State bucket**: Warning.
  - **How obtained**: `DBInstance.DBInstanceStatus` on the `DescribeDBInstances` response.

- **Signal**: `failed`.
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `DBInstanceStatus == inaccessible-encryption-credentials` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `DBInstance.DBInstanceStatus` on the `DescribeDBInstances` response.

- **Signal**: `incompatible-network`.
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `incompatible-option-group`.
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `incompatible-parameters`.
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `incompatible-restore`.
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `restore-error`.
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `inaccessible-encryption-credentials`.
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `BackupRetentionPeriod == 0` → Warning (no automated backups), on an instance that is not a cluster member: a member's backup retention is the cluster's.
  - **State bucket**: Warning.
  - **How obtained**: `DBInstance.BackupRetentionPeriod` on the `DescribeDBInstances` response.

- **Signal**: `PubliclyAccessible == true` → Warning (CIS RDS.2).
  - **State bucket**: Warning.
  - **How obtained**: `DBInstance.PubliclyAccessible` on the `DescribeDBInstances` response.

- **Signal**: `StorageEncrypted == false` → Warning (CIS RDS.3).
  - **State bucket**: Warning.
  - **How obtained**: `DBInstance.StorageEncrypted` on the `DescribeDBInstances` response.

- **Signal**: `DeletionProtection == false` → Warning, on an instance that is not a cluster member: a member's deletion protection is the cluster's.
  - **State bucket**: Warning.
  - **How obtained**: `DBInstance.DeletionProtection` on the `DescribeDBInstances` response.

- **Signal**: `MultiAZ == false` on a standalone instance: a cluster member's Availability Zones are the cluster's, and a read replica is not judged on it.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `AutoMinorVersionUpgrade == false`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `IAMDatabaseAuthenticationEnabled == false` (supported engines).
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `MasterUsername` is a vendor default.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `CertificateDetails.ValidTill` within 90d (but more than 30d out).
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `CertificateDetails.ValidTill` within 30d.
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `DBInstanceStatus == stopped`.
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `DBInstanceStatus == deleting`.
  - **State bucket**: Warning. The instance keeps its state finding only: posture findings and Wave 2 reads stop for a database that is being removed.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal.

Each read is a signal, answered and marked on its own: `backup coverage`, `DescribePendingMaintenanceActions` (one account-wide walk) and `DescribeDBEngineVersions` (one read per distinct engine and version, so a refused pair is one refused call and every instance on it is marked with it). A refused read leaves the other signals' findings and their clearing as they answer.

- **Signal**: A `PendingMaintenanceAction` for this instance has `ForcedApplyDate` or `AutoAppliedAfterDate` in the past, or is otherwise actionable — scheduled maintenance overdue.
  - **State bucket**: Warning.
  - **API call**: `DescribePendingMaintenanceActions` — one account-wide call.
  - **Cost shape**: account-wide.

- **Signal**: Engine version no longer available.
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type: `DescribeDBEngineVersions(Engine, EngineVersion, IncludeAll)` once per (engine, version) pair, and the finding when no row AWS returns for the version has status `available`. A version the answer does not list, or a refused read, leaves the instance not inspected.

- **Signal**: no backup plan selection matches this instance. An instance in a cluster (Aurora, DocumentDB, Neptune or a Multi-AZ DB cluster) is judged by its cluster's ARN, tags and engine, by the rule in dbc.md §3: AWS Backup protects it through the cluster, and `arn:aws:rds:*:*:db:*` selects no Aurora, DocumentDB or Neptune instance. For any other instance, a match on `*`, a service name (`arn:aws:<service>:*`) or tags alone counts only when the Region has the resource's type opted in to AWS Backup (`DescribeRegionSettings`, read with the backup list); a pattern naming the resource type or the exact ARN counts regardless. When the opt-in could not be read and a match rests on it, the count is unknown. A row the check cannot decide — a plan whose selections were not all read, tags or the Region opt-in that were not read, a selection tag clause returned without its value — is marked not inspected, naming the check that stopped it.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: CloudWatch `FreeStorageSpace`.
- OUT OF SCOPE: CloudWatch `CPUUtilization`.
- OUT OF SCOPE: CloudWatch `ReplicaLag`.
- OUT OF SCOPE: CloudWatch `DatabaseConnections`.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `dbi`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| transitional status (`modifying`/`rebooting`/etc.) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<transitional status>` |
| `failed` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `failed` |
| `storage-full` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `storage-full` |
| `incompatible-network` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `incompatible-network` |
| `incompatible-option-group` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `incompatible-option-group` |
| `incompatible-parameters` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `incompatible-parameters` |
| `incompatible-restore` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `incompatible-restore` |
| `restore-error` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `restore-error` |
| `inaccessible-encryption-credentials` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `encryption key unavailable` |
| `inaccessible-encryption-credentials-recoverable` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `encryption key unavailable (recoverable)` |
| `incompatible-create` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `incompatible-create` |
| `insufficient-capacity` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `insufficient capacity` |
| `upgrade-failed` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `engine upgrade failed` |
| `DBInstanceStatus` in neither AWS table | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<status> (unrecognised)` |
| `BackupRetentionPeriod == 0`, not a cluster member | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `no automated backups` |
| `PubliclyAccessible == true` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `public endpoint` |
| `StorageEncrypted == false` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `unencrypted storage` |
| `DeletionProtection == false`, not a cluster member | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `deletion protection off` |
| `MultiAZ == false` on a standalone instance | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `single-AZ` |
| `AutoMinorVersionUpgrade == false` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `auto minor version upgrade off` |
| `IAMDatabaseAuthenticationEnabled == false` (supported engines) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `IAM database authentication off` |
| `MasterUsername` is a vendor default | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `default master username` |
| `CertificateDetails.ValidTill` within 90d (but more than 30d out) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `server certificate expires in <N day(s)>` |
| `CertificateDetails.ValidTill` within 30d | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `server certificate expires in <N day(s)> — rotate now` |
| `DBInstanceStatus == stopped` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `stopped (storage still billed)` |
| Pending maintenance overdue | 2 | Warning | `~` | S2, S3, S4, S5 | `maintenance scheduled` |
| Engine version no longer available | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `engine version deprecated` |
| no backup plan selection matches this instance | 2 | Warning | `~` | S2, S3, S4, S5 | `not covered by a backup plan` |
| `DBInstanceStatus == deleting` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `deleting` |

Notes on the table:

- **Transitional S4 suffix**: when `DBInstanceStatus` is in the transitional set and `PendingModifiedValues` has at least one non-empty field, S4 = `<status>: <first-non-empty key>`. Key iteration order is the field order on `types.PendingModifiedValues` (deterministic via reflection or explicit priority list). When no pending value is set, S4 = bare status keyword. Rationale: §4.1 + §6 a9s-devops (2026-04-20, possible=yes, worth=yes); user decision (2026-04-21).
- **Per-failure S5 sentences**: each failure status has its own remedy sentence. Rationale: §4 groups them for brevity but operators need the specific remedy at 3am; user decision (2026-04-21).
- **Broken precedence**: when `DBInstanceStatus` is itself broken (`failed`, `storage-full`, `incompatible-*`, `restore-error`, `inaccessible-encryption-credentials`), the status-based S4/S5 takes precedence over configuration warnings (no-backups, publicly-accessible, unencrypted, deletion-protection-off). The row renders red, not yellow, and does not stack a second S4 string.
- **Warning precedence when available**: when `DBInstanceStatus == "available"` but one or more configuration warnings apply, S4 = the first one in this order: `no automated backups` > `publicly accessible` > `unencrypted storage` > `deletion protection off`. Rationale: operators want the highest-severity policy miss surfaced; only one line fits S4.

Rules for filling list and detail text:

- Banned words (internal jargon must never appear here): `Wave 1`, `Wave 2`, `Wave 3`, `finding`, `enrichment`, `probe`, `truncated`, `lower bound`, `bucket`, `severity`.
- A bare state keyword (`DORMANT`, `stopped`, `available`, `failed`) in the List text column is not acceptable. Pair it with the cause, or put the cause in the adjacent description column. Tests will assert the cause is present.
- For signals that legitimately have no operator-actionable cause (e.g. pure `Healthy`), you may omit the row from this table entirely; §3 still describes it.
- List text ≤ 40 chars. The Detail sentence lives on the finding definition and is generated into the Findings table below; it is never written here.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Mostly yes — the failure statuses (`storage-full`, `encryption key unavailable`) are already self-describing in S4 and the configuration warnings (`no automated backups`, `public endpoint`, `unencrypted storage`, `deletion protection off`) name the exact policy miss without jargon. The one gap is the transitional bucket: `<transitional status>` tells the operator the instance is busy but not what is being modified, because the first non-empty key of `PendingModifiedValues` is not part of the phrase.

## 4.2 Detail Page

The detail also shows `PendingModifiedValues` and `DBParameterGroups` from `DescribeDBInstances`: what changes at the next window. No read.

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").
- Per-instance `DescribeDBInstances` as a Wave 2 call — the list API already returns the full shape, so no Wave 2 per-resource fan-out is needed on top of `DescribePendingMaintenanceActions`.
- Read-replica lag and read-replica-specific status surfaced via `StatusInfos[]` — a9s-devops: not worth it as a per-row S4 signal for dbi; replica lag is Wave 3 (CloudWatch `ReplicaLag`) and is consumed in the context of a specific replication topology rather than a list row.
- `ct-events` count badge — a9s-devops: not worth filling from AWS surface; `LookupEvents` paginates over a time window with no documented total, and a truncated number in the panel would mislead the operator.

## 6. Citations

- a9s golden doc — dbi Per-type contract row and AWS API URL — `docs/related-resources.md` § `Per-type contract` (dbi row) and § `dbi`.
- a9s golden doc — dbi reasoning for each related target (`alarm`, `dbc`, `eni`, `kms`, `logs`, `dbi-snap`, `role`, `secrets`, `sg`, `subnet`, `vpc`, `ct-events`) — `docs/related-resources.md` § `dbi`.
- a9s golden doc — the `dbi` signals — `docs/attention-signals.md § Signals § DATABASES & STORAGE` row `dbi`; the deferred CloudWatch metrics — `docs/attention-signals.md § Not yet implemented`.
- AWS API Reference — `DBInstance.DBInstanceStatus`, `.BackupRetentionPeriod`, `.PubliclyAccessible`, `.StorageEncrypted`, `.DeletionProtection`, `.KmsKeyId`, `.VpcSecurityGroups[].VpcSecurityGroupId`, `.DBSubnetGroup.{VpcId,Subnets[].SubnetIdentifier}`, `.DBClusterIdentifier`, `.EnabledCloudwatchLogsExports[]`, `.MonitoringRoleArn`, `.AssociatedRoles[].RoleArn`, `.MasterUserSecret.SecretArn` — `AWS API Reference: API_DBInstance` (<https://docs.aws.amazon.com/AmazonRDS/latest/APIReference/API_DBInstance.html>).
- AWS API Reference — `DescribePendingMaintenanceActions` (account-wide) — (<https://docs.aws.amazon.com/AmazonRDS/latest/APIReference/API_DescribePendingMaintenanceActions.html>).
- AWS API Reference — `DescribeDBSnapshots` with `DBInstanceIdentifier` filter — (<https://docs.aws.amazon.com/AmazonRDS/latest/APIReference/API_DescribeDBSnapshots.html>).
- AWS API Reference — `LookupEvents` with `ResourceName` attribute for ct-events pivot — (<https://docs.aws.amazon.com/awscloudtrail/latest/APIReference/API_LookupEvents.html>).
- Read-only invariant — `docs/architecture.md` § `What is a9s?`.
- S1–S5 surface rules — skill `a9s-resource-spec` § `Allowed visualization surfaces (exactly five)`.
- `alarm` discovery mechanism (sibling-list dimension scan) — a9s-devops (2026-04-20): possible=yes, worth=yes. `DescribeAlarms` is already cached from the alarm top-level list; filtering its `Dimensions[].Name=="DBInstanceIdentifier"` is cheaper and more accurate than calling alarm APIs per DB.
- `eni` discovery mechanism (service-owned requester-id filter) — a9s-devops (2026-04-20): possible=yes, worth=yes. `DescribeNetworkInterfaces` supports `Filters=[{Name=requester-id,Values=amazon-rds}]`; description-prefix matching narrows to the specific DB instance.
- `logs` discovery mechanism (derived log-group name) — a9s-devops (2026-04-20): possible=yes, worth=yes. RDS log-export group names follow the deterministic pattern `/aws/rds/instance/<DBInstanceIdentifier>/<export-type>` driven by `DBInstanceIdentifier` + `EnabledCloudwatchLogsExports[]`.
- `dbi-snap` discovery mechanism (server-side DBInstanceIdentifier filter) — a9s-devops (2026-04-20): possible=yes, worth=yes. `DescribeDBSnapshots` accepts `DBInstanceIdentifier` as a server-side filter.
- `secrets` discovery mechanism (`MasterUserSecret.SecretArn`) — a9s-devops (2026-04-20): possible=yes, worth=yes. Field is populated only when RDS-managed passwords are enabled; absence is meaningful and expected for classic password-auth instances.
- Count-shown values for the related panel — a9s-devops (2026-04-20): possible=yes (most), worth=yes. For cached-sibling lookups (`alarm`, `kms`, `role`, `sg`, `subnet`, `vpc`, `dbc`, `logs`, `secrets`) exact counts are free and valuable; for `dbi-snap` and `eni` counts come from live API responses and are still cheap enough; `ct-events` is windowed and a count would be misleading.
- Cause text for failure statuses — a9s-devops (2026-04-20): possible=partial, worth=yes. `DescribeDBInstances` does not expose a structured reason for primary-instance failures (`StatusInfos[]` is read-replica-scoped); the status keyword itself is operator-meaningful and the S5 sentence names the operator remedy rather than fabricating a reason string.
- Pending maintenance S4 text (`maintenance scheduled`) and S5 sentence shape — a9s-devops (2026-04-20): possible=yes, worth=yes. `PendingMaintenanceAction.Action` + `.Description` + `.ForcedApplyDate`/`.AutoAppliedAfterDate` from `DescribePendingMaintenanceActions` provide the fields needed for a short human-readable summary.
- Transitional-status UX gap (bare `modifying`) and recommended fix — a9s-devops (2026-04-20): possible=yes, worth=yes. `PendingModifiedValues` on `DBInstance` carries the actual pending change set (e.g. `DBInstanceClass`, `AllocatedStorage`, `EngineVersion`); surfacing the first non-empty key gives the operator a readable "what's being changed" without opening detail.
- Wave 3 exclusions — a9s-devops (2026-04-20): possible=yes, worth=no as list-row signals. CloudWatch per-resource metrics scale per-datapoint per-minute; they belong in a metrics view, not on the resource list.
- user decision (2026-04-21): transitional S4 shape is `<status>: <first non-empty PendingModifiedValues key>` when available, else bare status. Pins the §4.1 recommendation into §4 so the coder has no latitude.
- user decision (2026-04-21): each Broken failure status renders its own S5 remedy sentence (per the table in §4), rather than a single generic "in a failed state" sentence.

<!-- BEGIN GENERATED: header -->
dbi — DATABASES & STORAGE. Status key: `status` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Applies to | Detail |
| --- | --- | --- | --- | --- | --- |
| dbi.broken.failed | failed | broken | wave1 | all | The instance is not serving connections and AWS could not bring it back on its own. Check its recent events, and plan a restore from the latest automated backup or snapshot — an instance in this state rarely recovers in place. |
| dbi.broken.storage_full | storage-full | broken | wave1 | all | The instance has run out of disk, so writes are rejected and the database is effectively read-only until space is freed. Raise the allocated storage now, then turn on storage autoscaling so the next growth spurt does not repeat this. |
| dbi.broken.incompatible_network | incompatible-network | broken | wave1 | all | The instance cannot start because its subnet group no longer gives it what it needs, usually free addresses or the Availability Zones it was created in. Fix the subnet group's subnets and free capacity, then reboot the instance. |
| dbi.broken.incompatible_option_group | incompatible-option-group | broken | wave1 | all | The option group attached to this instance does not work with the engine version it is running, so it cannot come up. Move it to an option group built for that version. An engine version cannot be rolled back in place, so returning to the older one means restoring a snapshot taken before the upgrade into a new instance. |
| dbi.broken.incompatible_parameters | incompatible-parameters | broken | wave1 | all | A parameter in this instance's parameter group is rejected by the engine, most often a memory setting larger than the instance class allows, so it will not start. Correct the offending parameter and reboot the instance to apply it. |
| dbi.broken.incompatible_restore | incompatible-restore | broken | wave1 | all | The restore into this instance could not complete, so it holds no usable database. Check that the snapshot's engine version and options match the target, then start the restore again into a fresh instance. |
| dbi.broken.restore_error | restore-error | broken | wave1 | all | The instance failed while restoring from backup, so the recovery you were counting on did not land. Read its events for the failing step and restore again, choosing a different snapshot or point in time if one snapshot is the problem. |
| dbi.broken.encryption_key_unavailable | encryption key unavailable | broken | wave1 | all | The KMS key that encrypts this instance's storage cannot be used, so the database is inaccessible and stays that way until the key is usable again. Check whether the key was disabled, scheduled for deletion, or has a policy that no longer grants the database service access. |
| dbi.broken.stopped | stopped (storage still billed) | broken | wave1 | all | The database accepts no connections, and a stopped instance is restarted automatically after seven days, so this is not a way to keep it switched off. Start it if applications need it, or take a final snapshot and delete it — its storage and any provisioned IOPS are billed while it sits here. |
| dbi.broken.encryption_key_recoverable | encryption key unavailable (recoverable) | broken | wave1 | all | The KMS key that encrypts this instance's storage cannot be used, so the database is inaccessible, but AWS can still recover it. Re-enable the key or restore the database service's access to it, then reboot the instance; its storage is billed while it waits. |
| dbi.broken.incompatible_create | incompatible-create | broken | wave1 | all | AWS cannot finish creating this instance because something it depends on is incompatible with it, for example an instance profile without the permissions the instance needs. Read the instance's recent events for the resource AWS names and correct it. |
| dbi.broken.insufficient_capacity | insufficient capacity | broken | wave1 | all | AWS has no capacity for this instance class in this Availability Zone right now, so the instance was never created. Delete it and create it again in a few hours, or create it with a different instance class or Availability Zone. |
| dbi.broken.upgrade_failed | engine upgrade failed | broken | wave1 | all | AWS could not upgrade this instance to a supported engine version, so it is not serving. AWS took a final snapshot whose name starts with rds-final: restore it into a new instance on a supported version. |
| dbi.warn.unrecognised_status | <status> (unrecognised) | warn | wave1 | all | AWS reports a status a9s does not recognise, so a9s cannot tell whether the database is serving or whether the state clears on its own. Check the database's recent events in the AWS console before relying on it. |
| dbi.warn.deleting | deleting | warn | wave1 | all | The instance is being deleted, and its automated backups go with it unless they were kept. If this was not intended, check now for a final snapshot to restore from. |
| dbi.warn.transitional | <transitional status> | warn | wave1 | all | The instance is mid-change, so it may fail over, drop connections, or run with reduced performance until it settles. Wait for it to return to available before starting another modification or judging its performance. |
| dbi.warn.no_automated_backups | no automated backups | warn | wave1 | standalone, read replica | Backup retention is zero, so there are no automated backups and no point-in-time recovery: a bad deployment or a dropped table can only be undone from a manual snapshot. Set a retention period of at least one day, and longer for anything that matters. |
| dbi.warn.publicly_accessible | public endpoint | warn | wave1 | all | The instance resolves to a routable address from outside the VPC, so only its security groups stand between the database and the internet. Turn public accessibility off and reach it over a private link or a bastion host unless an external system genuinely requires it. |
| dbi.warn.unencrypted_storage | unencrypted storage | warn | wave1 | all | The instance's storage, its snapshots and its automated backups are all written unencrypted, and encryption cannot be turned on in place. Snapshot the instance, copy the snapshot with encryption enabled, and restore into a new encrypted instance when you can take the cutover. |
| dbi.warn.deletion_protection_off | deletion protection off | warn | wave1 | standalone, read replica | One delete call or one console click can delete this database and its automated backups together. Turn deletion protection on so removing it takes a deliberate second step. |
| dbi.pending-maintenance | maintenance scheduled | warn | wave2 | all | AWS has a maintenance action pending for this instance and will apply it in a maintenance window of its choosing once the target date passes; the action, apply method and earliest date are listed below. Apply it yourself in a window that suits you. |
| dbi.single-az | single-AZ | warn | wave1 | standalone | The instance runs in one Availability Zone, so an AZ failure takes the database down until you restore it. Enable Multi-AZ to keep a synchronous standby in a second AZ. |
| dbi.minor-upgrade-off | auto minor version upgrade off | warn | wave1 | all | Minor engine patches — including security fixes — are never applied automatically. Enable auto minor version upgrade, or schedule the patching yourself. |
| dbi.not-in-backup-plan | not covered by a backup plan | warn | wave2 | all | No backup plan backs up this database, so its retention is whatever the instance's own automated backups happen to be. An instance in a cluster (Aurora, DocumentDB, Neptune or a Multi-AZ DB cluster) is backed up only through that cluster: add the cluster to a plan, and for Aurora, DocumentDB or Neptune keep the engine type opted in under this Region's AWS Backup service opt-in. Any other instance: add it by its ARN or by the DB instance resource type; a plan that takes it in only by tag, by service name or by selecting everything backs it up only once its type is opted in there. |
| dbi.iam-auth-off | IAM database authentication off | warn | wave1 | all | Connections authenticate with long-lived database passwords only. Enable IAM database authentication so credentials become short-lived tokens tied to IAM identities. |
| dbi.default-master-user | default master username | warn | wave1 | all | The administrative account uses the vendor default name, so an attacker only has to guess the password. Create a differently-named administrative user and retire this one. |
| dbi.ca-cert-expiring | server certificate expires in <N day(s)> | warn | wave1 | all | The server certificate expires soon; clients that verify the connection will refuse to talk to it once it does. Rotate the instance onto the current certificate authority during a maintenance window. |
| dbi.ca-cert-expiring-urgent | server certificate expires in <N day(s)> — rotate now | broken | wave1 | all | The server certificate expires within a month, and every client that verifies the connection will refuse to talk to the instance the moment it does. Book the maintenance window now and rotate the instance onto the current certificate authority. |
| dbi.engine-deprecated | engine version deprecated | broken | wave2 | all | AWS no longer supports this engine version, so it stops receiving security patches and will be force-upgraded on AWS's schedule. Upgrade to a supported version during a maintenance window of your choosing. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| sg | Security Groups | no |
| kms | KMS Key | no |
| subnet | Subnets | no |
| alarm | CloudWatch Alarms | yes |
| dbi-snap | DB Instance Snapshots | yes |
| logs | Log Groups | yes |
| vpc | VPC | no |
| secrets | Secrets Manager | yes |
| dbc | RDS Clusters | no |
| role | IAM Roles | no |
| eni | Network Interfaces | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
