---
shortName: dbc
name: DB Clusters
awsApiRef: https://docs.aws.amazon.com/documentdb/latest/developerguide/API_DBCluster.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# dbc — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `dbc`
- **Display name**: DB Clusters
- **AWS API reference**: <https://docs.aws.amazon.com/documentdb/latest/developerguide/API_DBCluster.html>
- **List API**: BOTH `c.DocDB.DescribeDBClusters` AND `c.RDS.DescribeDBClusters`, results merged via the `docdb:` / `rds:` continuation-token prefix scheme.
- **Describe API (if any)**: `DescribePendingMaintenanceActions` (one account-wide call, shared with `dbi`)
- **Coverage**: this resource type covers BOTH DocumentDB clusters AND Aurora + Multi-AZ DB clusters.
  Both SDKs must be called to get complete coverage; the a9s fetcher calls both and merges
  results using the `docdb:` / `rds:` continuation-token prefix scheme.
  **The DocDB and RDS SDKs share one regional endpoint** with Neptune, and each
  answers every engine's clusters unless told otherwise. The DocumentDB call carries
  `filterName=engine,Values=docdb`, as the docdb SDK's `DescribeDBClusters` doc comment
  directs, so it returns DocumentDB clusters only. The RDS call skips `docdb` and
  `neptune` rows, so Aurora and Multi-AZ DB clusters are listed in their RDS shape and
  carry the RDS-only posture checks (auto minor version upgrade, IAM database
  authentication) and the RDS subnet-group pivot. Neptune clusters are not listed.
  Results are concatenated DocDB-side first and deduped by `Resource.ID`,
  first-occurrence-wins.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `alarm`, `dbi`, `dbc-snap`, `kms`, `logs`, `secrets`, `sg`, `subnet`, `vpc`, `ct-events`.

### `alarm`

- **Why related**: Cluster CW alarms — CPU, storage, connections — that watch this cluster.
- **How discovered**: call `DescribeAlarms` and filter client-side for `Dimensions` containing `Name=DBClusterIdentifier, Value=<cluster-id>` (AWS/DocDB namespace).
- **Count shown**: yes.

### `dbi`

- **Why related**: Cluster member instances — each writer/replica the cluster contains.
- **How discovered**: read `DBClusterMembers[].DBInstanceIdentifier` on the cluster; cross-reference the already-loaded `dbi` list by instance identifier.
- **Count shown**: yes.

### `dbc-snap`

- **Why related**: Cluster snapshots — point-in-time backups the operator may need to restore or audit.
- **How discovered**: cross-reference the already-loaded `dbc-snap` list with the same parent match as `dbc-snap` §2 `dbc` (`DbClusterResourceId` when the snapshot carries it, otherwise `DBClusterIdentifier` plus `ClusterCreateTime` when both carry it), so a snapshot of an earlier cluster of the same name never counts. A copy whose `SourceDBClusterSnapshotArn` names another Region or account never counts; a same-Region, same-account copy counts like a native snapshot.
- **Count shown**: yes.

### `kms`

- **Why related**: Cluster encryption key — customer-managed CMK that wraps cluster storage.
- **How discovered**: read `KmsKeyId` on the cluster; cross-reference the already-loaded `kms` list by key ARN.
- **Count shown**: yes.

### `logs`

- **Why related**: Cluster log exports — audit, profiler, query-log streams the cluster pushes to CloudWatch.
- **How discovered**: read `EnabledCloudwatchLogsExports[]` on the cluster; the matching log groups follow the convention `/aws/docdb/<cluster-id>/<log-type>`. Cross-reference the already-loaded `logs` list by that name prefix.
- **Count shown**: yes.

### `secrets`

- **Why related**: Master credentials stored in Secrets Manager — the secret AWS manages when the cluster uses `ManageMasterUserPassword`.
- **How discovered**: read `MasterUserSecret.SecretArn` on the cluster; cross-reference the already-loaded `secrets` list by ARN.
- **Count shown**: yes.

### `sg`

- **Why related**: VpcSecurityGroups — network ACL in front of the cluster's instances.
- **How discovered**: read `VpcSecurityGroups[].VpcSecurityGroupId` on the cluster; cross-reference the already-loaded `sg` list by ID.
- **Count shown**: yes.

### `subnet`

- **Why related**: DBSubnetGroup subnets — the AZs where cluster instances can be placed.
- **How discovered**: read `DBSubnetGroup` (subnet-group name) on the cluster, then call `DescribeDBSubnetGroups(DBSubnetGroupName=<name>)` once per unique name and extract `Subnets[].SubnetIdentifier`; cross-reference the already-loaded `subnet` list by ID.
- **Count shown**: yes.

### `vpc`

- **Why related**: DBSubnetGroup VPC — the network the cluster sits inside.
- **How discovered**: same as `subnet` — `DescribeDBSubnetGroups` returns `VpcId`; cross-reference the already-loaded `vpc` list by ID.
- **Count shown**: yes.

### `ct-events`

- **Why related**: Audit trail for cluster changes (CreateDBCluster, ModifyDBCluster, DeleteDBCluster, FailoverDBCluster).
- **How discovered**: universal pivot — applies to every registered type; see docs/related-resources.md §Policy. Filter CloudTrail `LookupEvents` by `ResourceName=<cluster-id>` or `ResourceType=AWS::RDS::DBCluster`.
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeDBClusters](https://docs.aws.amazon.com/documentdb/latest/developerguide/API_DescribeDBClusters.html)

Transcribed from `docs/attention-signals.md § Signals § DATABASES & STORAGE` row `dbc`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

The lifecycle rows map every status in the DB cluster status table of the Amazon Aurora User Guide ("Viewing DB cluster status"); the DocumentDB cluster status table is a subset of it. `dbi` reads its status through the same rule, so `stopped` and a status in neither table render alike on both.

- **Signal**: `Status` is transitional (`backing-up`, `backtracking`, `creating`, `failing-over`, `maintenance`, `migrating`, `modifying`, `promoting`, `preparing-data-migration`, `renaming`, `resetting-master-credentials`, `starting`, `stopping`, `storage-optimization`, `update-iam-db-auth`, `upgrading`) → Warning.
  - **State bucket**: Warning.
  - **How obtained**: `Status` field on the `DescribeDBClusters` response.

- **Signal**: `Status == failed` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `Status` field on the `DescribeDBClusters` response.

- **Signal**: `Status == inaccessible-encryption-credentials` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `Status` field on the `DescribeDBClusters` response.

- **Signal**: `Status == inaccessible-encryption-credentials-recoverable` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `Status` field on the `DescribeDBClusters` response.

- **Signal**: `Status == incompatible-parameters`.
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Status == cloning-failed` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `Status` field on the `DescribeDBClusters` response.

- **Signal**: `Status == migration-failed` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `Status` field on the `DescribeDBClusters` response.

- **Signal**: `Status == upgrade-failed` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `Status` field on the `DescribeDBClusters` response.

- **Signal**: `Status == stopped` → Broken: AWS starts a stopped cluster again after seven days, and storage is billed while it is stopped.
  - **State bucket**: Broken.
  - **How obtained**: `Status` field on the `DescribeDBClusters` response.

- **Signal**: `Status` is in neither AWS table → Warning, `<status> (unrecognised)`, with a detail saying a9s does not recognise it.
  - **State bucket**: Warning.
  - **How obtained**: `Status` field on the `DescribeDBClusters` response.

- **Signal**: No `DBClusterMembers[]` entry with `IsClusterWriter == true` on an `available` cluster that is not a secondary → Broken. A replica of another cluster (`ReplicationSourceIdentifier` set), or a global database member that `DescribeGlobalClusters` lists with `IsWriter == false`, is read-only by design and is not flagged; a global primary without a writer is. The global member list is read once per list fetch, in the RDS and the DocumentDB lane. When that read fails, a cluster that may be a global member (on the RDS side `GlobalClusterIdentifier` set; on the DocumentDB side any cluster, whose record carries no global identifier) gets no verdict, and the list comes back partial. A member list that stopped at the page cap keeps the verdicts of the members it read; a cluster it did not reach gets no verdict.
  - **State bucket**: Broken.
  - **How obtained**: scan `DBClusterMembers[]` on the list response; no entry flagged as writer means the cluster has no primary accepting writes. The cluster's role comes from `ReplicationSourceIdentifier` and the `DescribeGlobalClusters` member list (`GlobalClusterMembers[].DBClusterArn`, `IsWriter`).

- **Signal**: `DeletionProtection == false` → Warning.
  - **State bucket**: Warning.
  - **How obtained**: `DeletionProtection` boolean on the list response.

- **Signal**: `StorageEncrypted == false` → Warning.
  - **State bucket**: Warning.
  - **How obtained**: `StorageEncrypted` boolean on the list response.

- **Signal**: `BackupRetentionPeriod == 0` → Warning.
  - **State bucket**: Warning.
  - **How obtained**: `BackupRetentionPeriod` int on the list response.

- **Signal**: `MultiAZ == false`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `AutoMinorVersionUpgrade == false` (Aurora only).
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `IAMDatabaseAuthenticationEnabled == false` (Aurora only).
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `MasterUsername` is a vendor default.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Status == deleting`.
  - **State bucket**: Warning. The cluster keeps its state finding only: posture findings and Wave 2 reads stop for a cluster that is being removed.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal.

- **Signal**: Cluster has a pending maintenance action with `ForcedApplyDate` or `AutoAppliedAfterDate` in the past → Broken.
  - **State bucket**: Broken.
  - **API call**: `DescribePendingMaintenanceActions` — one account-wide call (shared with `dbi`), bucket results by `ResourceIdentifier` (cluster ARN).
  - **Cost shape**: account-wide.

- **Signal**: no backup plan selection matches this cluster. Aurora, DocumentDB and Neptune share the `arn:aws:rds:*:*:cluster:*` format and each has its own Region opt-in, which AWS Backup requires however a plan names the cluster (Getting started, Service Opt-in): every match, the exact cluster ARN included, counts only when the cluster's engine type is opted in. A MySQL or PostgreSQL Multi-AZ DB cluster is an Amazon RDS resource type: a match on its exact ARN or the cluster type pattern counts regardless, and one on `*`, a service name or tags alone only when RDS is opted in. A row the check cannot decide — a plan whose selections were not all read, tags or the Region opt-in that were not read, a selection tag clause returned without its value — is marked not inspected, naming the check that stopped it.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: CloudWatch `DBInstanceReplicaLag`, `DatabaseConnections`.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `dbc`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `Status` transitional | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<status>: in progress` |
| `Status == failed` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `failed: cluster operation` |
| `Status == inaccessible-encryption-credentials` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `encryption key unreachable` |
| `Status == incompatible-parameters` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `parameter group incompatible` |
| `Status == inaccessible-encryption-credentials-recoverable` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `encryption key unreachable (recoverable)` |
| `Status == cloning-failed` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `clone failed` |
| `Status == migration-failed` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `migration failed` |
| `Status == upgrade-failed` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `engine upgrade failed` |
| `Status == stopped` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `stopped (storage still billed)` |
| `Status` in neither AWS table | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<status> (unrecognised)` |
| No writer in `DBClusterMembers[]` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `no writer: reads only` |
| `DeletionProtection == false` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `delete-protection off` |
| `StorageEncrypted == false` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `not encrypted at rest` |
| `BackupRetentionPeriod == 0` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `no automated backups` |
| `MultiAZ == false` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `single-AZ` |
| `AutoMinorVersionUpgrade == false` (Aurora only) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `auto minor version upgrade off` |
| `IAMDatabaseAuthenticationEnabled == false` (Aurora only) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `IAM database authentication off` |
| `MasterUsername` is a vendor default | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `default master username` |
| Pending maintenance action overdue | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `maintenance overdue` |
| no backup plan selection matches this cluster | 2 | Warning | `~` | S2, S3, S4, S5 | `not covered by a backup plan` |
| `Status == deleting` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `deleting` |

Rules for filling list and detail text:

- Banned words (internal jargon must never appear here): `Wave 1`, `Wave 2`, `Wave 3`, `finding`, `enrichment`, `probe`, `truncated`, `lower bound`, `bucket`, `severity`.
- A bare state keyword (`DORMANT`, `stopped`, `available`, `failed`) in the List text column is not acceptable. Pair it with the cause, or put the cause in the adjacent description column. Tests will assert the cause is present.
- For signals that legitimately have no operator-actionable cause (e.g. pure `Healthy`), you may omit the row from this table entirely; §3 still describes it.
- List text ≤ 40 chars. The Detail sentence lives on the finding definition and is generated into the Findings table below; it is never written here.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes for every §4 row — the Status column always carries the cause (`no writer: reads only`, `encryption key unreachable`, `delete-protection off`, `maintenance overdue`), never a bare state word. All problem rows are self-explanatory in the list — operator can triage without opening detail.

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").

## 6. Citations

- a9s golden doc — per-type contract for `dbc` lists 10 related targets — `docs/related-resources.md` § Per-type contract, row `dbc`.
- a9s golden doc — `alarm` pivot is "Cluster CW alarms" — `docs/related-resources.md` § `dbc`.
- a9s golden doc — `dbi` pivot is "Cluster member instances" — `docs/related-resources.md` § `dbc`.
- a9s golden doc — `dbc-snap` pivot is "Cluster snapshots" — `docs/related-resources.md` § `dbc`.
- a9s golden doc — `kms` pivot is "Cluster encryption key" — `docs/related-resources.md` § `dbc`.
- a9s golden doc — `logs` pivot is "Cluster log exports" — `docs/related-resources.md` § `dbc`.
- a9s golden doc — `secrets` pivot is "Master credentials in Secrets Manager" — `docs/related-resources.md` § `dbc`.
- a9s golden doc — `sg` pivot is "VpcSecurityGroups — cluster SGs" — `docs/related-resources.md` § `dbc`.
- a9s golden doc — `subnet` pivot is "DBSubnetGroup subnets" — `docs/related-resources.md` § `dbc`.
- a9s golden doc — `vpc` pivot is "DBSubnetGroup VPC" — `docs/related-resources.md` § `dbc`.
- a9s golden doc — `ct-events` pivot is "Audit trail for cluster changes" — `docs/related-resources.md` § `dbc` and § Policy (universal pivot).
- a9s golden doc — Wave 1 signals (`Status`, `DBClusterMembers`, `DeletionProtection`, `StorageEncrypted`, `BackupRetentionPeriod`) — `docs/attention-signals.md § Signals § DATABASES & STORAGE` row `dbc`.
- a9s golden doc — Wave 2 signal (`DescribePendingMaintenanceActions`, shared with `dbi`) — `docs/attention-signals.md § Signals § DATABASES & STORAGE` row `dbc`.
- a9s golden doc — read-only invariant — `docs/architecture.md` § "What is a9s?".
- AWS Go SDK v2 — `DBCluster.Status` / `DBClusterMembers[].IsClusterWriter` / `DeletionProtection` / `StorageEncrypted` / `BackupRetentionPeriod` / `KmsKeyId` / `MasterUserSecret.SecretArn` / `EnabledCloudwatchLogsExports` / `VpcSecurityGroups[].VpcSecurityGroupId` / `DBSubnetGroup` all present on the list response shape — `AWS SDK Go v2 — service/docdb/types.DBCluster`.
- AWS Go SDK v2 — `DBClusterMember.IsClusterWriter *bool` — `AWS SDK Go v2 — service/docdb/types.DBClusterMember § IsClusterWriter`.
- AWS Go SDK v2 — DocumentDB `DescribeDBClusters` is the list operation (not RDS's) — `AWS SDK Go v2 — service/docdb § DescribeDBClusters`.
- AWS API Reference (fallback) — DocumentDB `DescribeDBClusters` — <https://docs.aws.amazon.com/documentdb/latest/developerguide/API_DescribeDBClusters.html>.
- AWS API Reference (fallback) — DocumentDB `DescribeDBSubnetGroups` (used to resolve subnets + VPC behind `DBSubnetGroup`) — <https://docs.aws.amazon.com/documentdb/latest/developerguide/API_DescribeDBSubnetGroups.html>.
- amendment — `dbc` was corrected from RDS to DocumentDB: the display name and API reference follow DocumentDB, and the deferred replica-lag metric is `DBInstanceReplicaLag`, not `AuroraReplicaLag` — `docs/attention-signals.md § Not yet implemented`. Rationale: `docs/related-resources.md` § Per-type contract anchors `dbc` at `documentdb/latest/developerguide/API_DBCluster.html` and the user specification is `dbc (DocumentDB Cluster)`. The field names (`Status`, `DBClusterMembers`, `IsClusterWriter`, `DeletionProtection`, `StorageEncrypted`, `BackupRetentionPeriod`) match `service/docdb/types.DBCluster` verbatim, so no field edits were needed.

<!-- BEGIN GENERATED: header -->
dbc — DATABASES & STORAGE. Status key: `status` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| dbc.broken.failed | failed: cluster operation | broken | wave1 | The cluster's last operation failed and it is not serving, so both its writer and its readers are unavailable. Read the cluster events for the failing step, and plan a snapshot restore — a cluster in this state rarely returns on its own. |
| dbc.broken.encryption_key_unreachable | encryption key unreachable | broken | wave1 | The KMS key protecting this cluster's volume cannot be used, so no node can read the data and the cluster will not start. Check whether the key is disabled, pending deletion, or whether its policy still allows the database service to use it. |
| dbc.broken.incompatible_parameters | parameter group incompatible | broken | wave1 | The cluster parameter group holds a setting the engine rejects, so the cluster will not come up with it applied. Correct the parameter the events list names. A dynamic parameter takes effect at once; a static one needs the affected instances rebooted individually, which is the only reboot DocumentDB offers. |
| dbc.broken.no_writer | no writer: reads only | broken | wave1 | The cluster has no writer instance, so every write fails while reads may still succeed and hide the outage from a shallow health check. Check whether a failover is stuck or the writer was deleted, then promote a reader or add an instance. |
| dbc.broken.encryption_key_recoverable | encryption key unreachable (recoverable) | broken | wave1 | The KMS key protecting this cluster's volume cannot be used, so no node can read the data, but AWS can still recover the cluster. Re-enable the key or restore the database service's access to it, then restart the cluster; its storage is billed while it waits. |
| dbc.broken.cloning_failed | clone failed | broken | wave1 | Creating this cluster as a clone of another failed, so it holds no usable database. Read the cluster events for the cause, delete it, and create the clone again. |
| dbc.broken.migration_failed | migration failed | broken | wave1 | Restoring a snapshot or migrating data into this cluster failed, so it holds no usable database. Read the cluster events for the cause, delete it, and run the restore or migration again. |
| dbc.broken.upgrade_failed | engine upgrade failed | broken | wave1 | AWS could not upgrade this cluster to a supported engine version, so it is not serving. AWS took a final snapshot whose name starts with rds-final: restore it into a new cluster on a supported version. |
| dbc.broken.stopped | stopped (storage still billed) | broken | wave1 | The cluster accepts no connections, and a stopped cluster is started again automatically after seven days, so this is not a way to keep it switched off. Start it if applications need it, or take a final snapshot and delete it — its storage is billed while it sits here. |
| dbc.warn.unrecognised_status | <status> (unrecognised) | warn | wave1 | AWS reports a status a9s does not recognise, so a9s cannot tell whether the database is serving or whether the state clears on its own. Check the database's recent events in the AWS console before relying on it. |
| dbc.warn.deleting | deleting | warn | wave1 | The cluster is being deleted, and its automated backups go with it unless they were kept. If this was not intended, check now for a final snapshot to restore from. |
| dbc.warn.transitional | <status>: in progress | warn | wave1 | The cluster is mid-operation, so it may fail over or drop connections before it settles. Wait for it to return to available rather than starting another change on top of this one. |
| dbc.warn.deletion_protection_off | delete-protection off | warn | wave1 | Nothing stands between this cluster and a delete call. Aurora and DocumentDB still make you remove the member instances before the cluster volume goes, so it is not one click, but it is also nothing anybody has to think twice about. Turn deletion protection on so removing it takes a deliberate second step. |
| dbc.warn.not_encrypted_at_rest | not encrypted at rest | warn | wave1 | The cluster's volume, its snapshots and its backups are stored unencrypted, and that cannot be changed in place. Snapshot it, copy the snapshot with a KMS key, and restore into a new encrypted cluster at the next opportunity for a cutover. |
| dbc.warn.no_automated_backups | no automated backups | warn | wave1 | Backup retention is zero, so there is no point-in-time recovery for this cluster and a bad migration can only be undone from a manual snapshot. Set a retention period that matches how much data loss you could actually accept. |
| dbc.maintenance-overdue | maintenance overdue | broken | wave2 | A pending maintenance action on this cluster is past the date AWS will apply it by, so AWS takes the outage at a time of its choosing rather than yours. Apply it in your own maintenance window now. |
| dbc.single-az | single-AZ | warn | wave1 | The cluster has no instance in a second Availability Zone, so an AZ failure takes it down until you restore it. Add a replica in another AZ. |
| dbc.minor-upgrade-off | auto minor version upgrade off | warn | wave1 | Minor engine patches — including security fixes — are never applied automatically. Enable auto minor version upgrade, or schedule the patching yourself. |
| dbc.iam-auth-off | IAM database authentication off | warn | wave1 | Connections authenticate with long-lived database passwords only. Enable IAM database authentication so credentials become short-lived tokens tied to IAM identities. |
| dbc.default-master-user | default master username | warn | wave1 | The administrative account uses the vendor default name, so an attacker only has to guess the password. Create a differently-named administrative user and retire this one. |
| dbc.not-in-backup-plan | not covered by a backup plan | warn | wave2 | No backup plan backs up this cluster, so its retention is whatever the cluster's own automated backups happen to be. An Aurora, DocumentDB or Neptune cluster is backed up only while its engine type is opted in under this Region's AWS Backup service opt-in, however a plan names it: add it to a plan and keep that type opted in. A Multi-AZ DB cluster: add it by its ARN or by the cluster resource type; a plan that takes it in only by tag, by service name or by selecting everything backs it up only once its type is opted in there. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| sg | Security Groups | yes |
| alarm | CloudWatch Alarms | yes |
| logs | Log Groups | yes |
| kms | KMS Key | no |
| secrets | Secrets Manager | yes |
| dbi | RDS Instances | yes |
| dbc-snap | DB Cluster Snapshots | yes |
| subnet | Subnets | yes |
| vpc | VPC | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
