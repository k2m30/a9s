---
shortName: dbc-snap
name: DB Cluster Snapshots
awsApiRef: https://docs.aws.amazon.com/documentdb/latest/developerguide/API_DBClusterSnapshot.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# dbc-snap — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `dbc-snap`
- **Display name**: DB Cluster Snapshots
- **AWS API reference**: <https://docs.aws.amazon.com/documentdb/latest/developerguide/API_DBClusterSnapshot.html>
- **List API**: `DescribeDBClusterSnapshots`
- **Describe API (if any)**: not used — all Wave 1 signals are carried on the list response.
- **Coverage**: this resource type covers BOTH DocumentDB cluster snapshots
  AND Aurora + Multi-AZ DB cluster snapshots. Both SDKs must be called to get
  complete coverage; the a9s fetcher calls both `c.DocDB.DescribeDBClusterSnapshots`
  and `c.RDS.DescribeDBClusterSnapshots` and merges results. Real AWS rejects
  `CreateDBSnapshot` on Aurora cluster members; Aurora cluster-level snapshots
  only exist as `DBClusterSnapshot`s on the RDS side, which is why they live
  here and not in `dbi-snap`.
  **The DocDB and RDS SDKs share one regional endpoint** with Neptune, and each
  answers every engine's snapshots. The docdb SDK documents the `Filters` parameter of
  `DescribeDBClusterSnapshots` as not supported, so the DocumentDB lane skips a
  snapshot whose `Engine` names another engine, and the RDS lane skips `docdb` and
  `neptune` snapshots: DocumentDB snapshots are listed in their DocumentDB shape, Aurora
  and Multi-AZ snapshots in their RDS shape, and Neptune snapshots are not listed.
  Results are concatenated DocDB-side first and deduped by `Resource.ID`,
  first-occurrence-wins.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `backup`, `dbc`, `kms`, `vpc`, `ct-events`.

### `dbc`

- **Why related**: the source cluster this snapshot was taken from — the operator's first question ("where did this come from, is it still alive?") is always about the parent cluster. Citation: `docs/related-resources.md § dbc-snap` ("Source cluster").
- **How discovered**: cross-reference the already-loaded `dbc` list for the cluster the snapshot was taken from. An Aurora or Multi-AZ snapshot (RDS shape) carrying `DbClusterResourceId` matches the cluster with the same `DbClusterResourceId`, which survives a rename and changes when a cluster is deleted and created again under its name. A DocumentDB snapshot, or one without that ID, matches by `DBClusterIdentifier`, and also by `ClusterCreateTime` when both the snapshot and the cluster carry it. AWS sets `SourceDBClusterSnapshotArn` on every copy; a copy whose source ARN names another Region or account than the snapshot's own ARN (this session's) has its cluster outside the local list, while a same-Region, same-account copy resolves its cluster like a native snapshot. A foreign copy resolves a known 0 here and on its `backup` pivot. No extra API call. Citation: `AWS SDK Go v2 — rds/types.DBClusterSnapshot § DbClusterResourceId, ClusterCreateTime, SourceDBClusterSnapshotArn`.
- **Count shown**: yes (0 or 1 — a snapshot has exactly one source cluster; 0 when the parent has been deleted, which is itself the orphan signal in §3.1).

### `kms`

- **Why related**: the encryption key protecting the snapshot. If the key is disabled or pending deletion, the snapshot cannot be restored — a silent restore-blocker the operator needs to catch early. Citation: `docs/related-resources.md § dbc-snap` ("Encryption key").
- **How discovered**: read `DBClusterSnapshot.KmsKeyId` from the list response, then cross-reference the already-loaded `kms` list by KeyId/KeyArn. No extra API call. Citation: `AWS SDK Go v2 — docdb/types.DBClusterSnapshot § KmsKeyId`.
- **Count shown**: yes (0 or 1 — one key per encrypted snapshot; 0 when `StorageEncrypted==false`).

### `vpc`

- **Why related**: the VPC the source cluster lived in when the snapshot was taken — orients the operator when planning a restore into the same or a sibling network. Citation: `docs/related-resources.md § dbc-snap` ("Mentioned by 1/6 independent DevOps audits as an AWS-API or operational pivot").
- **How discovered**: read `DBClusterSnapshot.VpcId` from the list response, then cross-reference the already-loaded `vpc` list by VPC ID. No extra API call. Citation: `AWS SDK Go v2 — docdb/types.DBClusterSnapshot § VpcId`.
- **Count shown**: yes (0 or 1) — a9s-devops persona: the snapshot records the VPC of the source cluster at snapshot time; on restore, operator can choose a different VPC, so this is orienting context rather than a hard binding. possible=yes, worth=yes (weak). Marginal pivot but the field is free on the list response.

### `backup`

- **Why related**: AWS Backup can produce DocDB cluster snapshots on behalf of a backup plan; knowing whether a snapshot was created by Backup (vs manual/automated by the cluster) tells the operator which retention policy governs its lifecycle. Citation: `docs/related-resources.md § dbc-snap` ("Snapshots covered by Backup vaults").
- **How discovered**: Backup plans whose selections name the snapshot's source cluster by ARN or select it by its tags ([working-with-supported-services](https://docs.aws.amazon.com/aws-backup/latest/devguide/working-with-supported-services.html)).
- **Count shown**: yes (the number of plans that select the parent cluster).

### `ct-events`

- **Why related**: universal pivot — every registered type carries a CloudTrail pivot for audit ("who deleted this snapshot", "why was it created"). See `docs/related-resources.md §Policy`.
- **How discovered**: `LookupEvents` with `ResourceName = DBClusterSnapshotIdentifier` and `ResourceType = AWS::RDS::DBClusterSnapshot` (DocDB shares the RDS CloudTrail resource type). Called on demand when the operator opens the pivot, not on list load.
- **Count shown**: unknown (lazy — the pivot is opened, not counted pre-emptively).

## 3. Attention / Issues Algorithm

**Source API**: [DescribeDBClusterSnapshots](https://docs.aws.amazon.com/documentdb/latest/developerguide/API_DescribeDBClusterSnapshots.html)

Transcribed from `docs/attention-signals.md § Signals § DATABASES & STORAGE` row `dbc-snap`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

An `available` snapshot with nothing else wrong raises no signal and renders
green and blank.

- **Signal**: `Status == "creating"`.
  - **State bucket**: Warning.
  - **How obtained**: `DBClusterSnapshot.Status` on the list response.

- **Signal**: `Status` is `copying`, `modifying`, `rebooting` or `resetting-master-credentials` → Warning. The snapshot cannot be restored from yet.
  - **State bucket**: Warning.
  - **How obtained**: `DBClusterSnapshot.Status` on the list response.

- **Signal**: `Status == "deleting"` → Warning. The snapshot is going and can no longer be restored.
  - **State bucket**: Warning.
  - **How obtained**: `DBClusterSnapshot.Status` on the list response.

- **Signal**: `Status == "deleted"` → Dim. The snapshot is gone and holds no recovery point.
  - **State bucket**: Dim.
  - **How obtained**: `DBClusterSnapshot.Status` on the list response.

- **Signal**: `Status` is a value the state table does not declare → Warning, `<status> (unrecognised)`. The keyword stays visible, so a state AWS adds later does not read as ready.
  - **State bucket**: Warning.
  - **How obtained**: `DBClusterSnapshot.Status` on the list response.

- **Signal**: `Status == "failed"`.
  - **State bucket**: Broken.
  - **How obtained**: `DBClusterSnapshot.Status` on the list response.

- **Signal**: `Status` is `incompatible-restore` or `incompatible-parameters` — the snapshot exists but cannot be restored without manual intervention.
  - **State bucket**: Broken.
  - **How obtained**: `DBClusterSnapshot.Status` on the list response. AWS does not officially enumerate this status family for `DBClusterSnapshot` in the public API reference, but it surfaces in practice (mirrors the `DBSnapshot.Status` family) and `dbi-snap` handles it identically. Keep the keyword verbatim per the §4 table rules.

- **Signal**: manual snapshot age > 365d (cost drift — forgotten long-lived manual snapshot).
  - **State bucket**: Warning.
  - **How obtained**: compute `now() - DBClusterSnapshot.SnapshotCreateTime` on the list response; gate on `SnapshotType == "manual"`.

- **Signal**: `StorageEncrypted == false` — the snapshot holds cluster data at rest with no key of its own.
  - **State bucket**: Warning.
  - **How obtained**: `DBClusterSnapshot.StorageEncrypted` on the list response.

### 3.2 Wave 2 — bounded extra API calls

The two cross-reference signals below make no AWS call of their own — they read
the already-loaded `dbc` list — but they run in the enrichment pass, after the
list is on screen, so they are Wave 2 like the attribute read.

- **Signal**: cross-ref `dbc` — source cluster no longer present in the already-loaded `dbc` list (orphan snapshot whose parent was deleted).
  - **State bucket**: Broken.
  - **How obtained**: resolve the parent as in §2 `dbc`; treat as orphan when no loaded `dbc` row matches, including when a cluster of the same name was created after the snapshot's cluster was deleted. Skip the rule when the `dbc` list has not been loaded in this session (avoids false-positive orphan flags), and for a copy whose source ARN names another Region or account.

- **Signal**: cross-ref `dbc` — when the parent cluster is present in the already-loaded `dbc` list, `SnapshotCreateTime` older than `DBCluster.BackupRetentionPeriod` AND `SnapshotType == "automated"` (automated snapshot kept past its retention window — retention-policy drift or a stuck automated cycle).
  - **State bucket**: Broken.
  - **How obtained**: compute age from `DBClusterSnapshot.SnapshotCreateTime` on the list response, cross-referenced against the already-loaded `dbc` list by `DBClusterIdentifier`. Skip the rule when the parent cluster is not in the loaded sibling list.
  - **Threshold**: fires on `age > retention` (1.0× — no multiplier). `BackupRetentionPeriod` IS the operator's declared retention policy; any snapshot kept past it is policy drift regardless of engine. Same threshold applies to `dbi-snap`.

- **Signal**: the snapshot's `restore` attribute lists the `all` group → **Broken** (`shared with all AWS accounts`).
  - **State bucket**: Broken.
  - **API call**: `DescribeDBClusterSnapshotAttributes` — one call per snapshot.
  - **Cost shape**: per-resource.
  - **How obtained**: `core/aws/dbc_snap_issue_enrichment.go` reads the `restore` attribute and flags the snapshot when the shared list holds `all`.

### 3.3 On-Demand Detail Enrichment

Opening the detail, YAML, or JSON view reads who may restore the snapshot. List views are never affected.

- AWS API: `DescribeDBClusterSnapshotAttributes`, from the DocumentDB or the RDS API by the row's kind, for a snapshot that is not automated
- Payload: the values of the `restore` attribute: account IDs, or `all`
- Cache: none — the grant can be changed at any time
- Failure: a flash message; the row shows `not read: <cause>`

### 3.4 Wave 3 — OUT OF SCOPE

Nothing is recorded out of scope for `dbc-snap`.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `dbc-snap`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `Status == creating` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `creating` |
| `Status == copying`, `modifying`, `rebooting` or `resetting-master-credentials` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<status>` |
| `Status` not in the state table | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<status> (unrecognised)` |
| `Status == deleting` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `deleting` |
| `Status == deleted` | 1 | Dim | n/a | S2, S4 | `deleted` |
| `Status == failed` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `failed` |
| `Status == incompatible-restore` or `incompatible-parameters` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `<incompatible-* status>` |
| manual age > 365d | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `manual, unused <N>d` |
| `StorageEncrypted == false` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `unencrypted` |
| orphan: source cluster deleted | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `orphan: source cluster deleted` |
| automated age > parent `BackupRetentionPeriod` | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `automated, <N>d past retention` |
| `restore` attribute lists the `all` group | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `shared with all AWS accounts` |

Rules for filling list and detail text:

- Banned words (internal jargon must never appear here): `Wave 1`, `Wave 2`, `Wave 3`, `finding`, `enrichment`, `probe`, `truncated`, `lower bound`, `bucket`, `severity`.
- A bare state keyword (`DORMANT`, `stopped`, `available`, `failed`) in the List text column is not acceptable. Pair it with the cause, or put the cause in the adjacent description column. Tests will assert the cause is present.
- For signals that legitimately have no operator-actionable cause (e.g. pure `Healthy`), you may omit the row from this table entirely; §3 still describes it.
- List text ≤ 40 chars. The Detail sentence lives on the finding definition and is generated into the Findings table below; it is never written here.

Notes on the table above:

- `Status == creating` is transient; the row text gives the state verbatim because there is no deeper cause field on the list response (`DBClusterSnapshot` has no `StatusReason`-style field — a9s-devops persona: possible=no on the SDK shape, so no cause text is available at list time).
- `Status == failed` likewise has no per-row cause field on the SDK shape. The bare keyword is the most informative thing the list response carries; the operator presses detail for the full record and typically pivots to `ct-events` for the `ModifyDBClusterSnapshot`/`CreateDBClusterSnapshot` failure event.
- The two age-based rows show concrete numeric causes so the operator can triage without opening detail.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? `creating` and `failed` rows carry only the state keyword because the DocDB SDK `DBClusterSnapshot` shape exposes no per-snapshot failure-reason field — the implementation should still surface these yellow/red rows, but for `failed` the operator must open detail and pivot to `ct-events` to get the cause, which is an acceptable design limit given AWS's own surface is thin here; the two age rows are self-explanatory.

## 5. Out of Scope

- Shared-account detail beyond "shared with all AWS accounts" — the `restore` attribute also names individual account IDs a snapshot is shared with; a9s reports only the public case.
- `vpc` as anything more than orienting context — the snapshot records the source-cluster VPC, but restore-time VPC selection is independent. a9s-devops persona: possible=yes (field is on the SDK shape), worth=weak (marginal pivot). Kept because the field is free on the list response.
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").

## 6. Citations

One bullet per claim in §§2–4.1. Citation sources, in order of authority:

- a9s golden doc — related-panel contract for `dbc-snap` — `docs/related-resources.md § dbc-snap` (targets `backup`, `ct-events`, `dbc`, `kms`, `vpc`; per-type contract table row).
- a9s golden doc — Wave 1 signals (`Status` buckets, manual-age cost rule, automated cross-ref with `dbc` retention) — `docs/attention-signals.md § Signals § DATABASES & STORAGE` row `dbc-snap`.
- The public-snapshot finding and its `DescribeDBClusterSnapshotAttributes` read — `docs/attention-signals.md § Signals § DATABASES & STORAGE` row `dbc-snap`; `core/aws/dbc_snap_issue_enrichment.go`.
- a9s golden doc — read-only invariant — `docs/architecture.md § What is a9s?`.
- a9s golden doc — `ct-events` universal-pivot policy — `docs/related-resources.md § Policy`.
- AWS Go SDK v2 — `DBClusterIdentifier`, `KmsKeyId`, `VpcId`, `Status`, `SnapshotType`, `SnapshotCreateTime`, `StorageEncrypted` fields — `AWS SDK Go v2 — docdb/types.DBClusterSnapshot`.
- AWS Go SDK v2 — no `StatusReason`-style cause field exists on `DBClusterSnapshot` — `AWS SDK Go v2 — docdb/types.DBClusterSnapshot` (field enumeration).
- AWS API Reference (authoritative list-API page) — `DescribeDBClusterSnapshots` — `https://docs.aws.amazon.com/documentdb/latest/developerguide/API_DescribeDBClusterSnapshots.html`.
- a9s-devops persona (2026-04-20) — `backup` discovery via snapshot-identifier prefix `awsbackup:job-<uuid>` on `DBClusterSnapshotIdentifier` — possible=yes, worth=yes (narrow). Rationale: DocDB operators treat AWS Backup-created recovery points as a separate workflow from DocDB-native snapshots; the identifier prefix is free on the list response, so no per-row API cost.
- a9s-devops persona (2026-04-20) — `vpc` pivot worth-assessment — possible=yes (field on SDK shape), worth=weak. Rationale: kept because the field is free on the list response and orients the operator at a glance; restore-time VPC selection is independent.
- a9s-devops persona (2026-04-20) — no per-row cause text for `creating`/`failed` Status values — possible=no on the DocDB SDK shape. Rationale: the operator must pivot to `ct-events` to get the failure cause; this is an acceptable design limit given AWS's own surface is thin here.

<!-- BEGIN GENERATED: header -->
dbc-snap — DATABASES & STORAGE. Status key: `status` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Applies to | Detail |
| --- | --- | --- | --- | --- | --- |
| dbc-snap.broken.failed | failed | broken | wave1 | all | The cluster snapshot did not complete, so it cannot be restored and the recovery point you think you have for that time does not exist. Take a new snapshot and delete this one. |
| dbc-snap.broken.incompatible | <incompatible-\* status> | broken | wave1 | all | This snapshot cannot be restored in its current form, usually because its engine version or options are no longer offered. Copy it and upgrade the copy, or restore into a configuration matching the cluster it came from. |
| dbc-snap.warn.creating | creating | warn | wave1 | all | The snapshot is still being written and is not restorable yet. Wait for it to complete before treating it as a recovery point. |
| dbc-snap.warn.transitional | <status> | warn | wave1 | all | The snapshot is being copied or modified and cannot be restored from while that runs. Wait for it to become available. |
| dbc-snap.warn.deleting | deleting | warn | wave1 | all | The snapshot is being deleted, so it can no longer be restored or copied and the recovery point it held is going away. If the deletion was not intended, take a new snapshot of the source while it still exists. |
| dbc-snap.dim.deleted | deleted | dim | wave1 | all | — |
| dbc-snap.unrecognised | <status> (unrecognised) | warn | wave1 | all | Amazon RDS reports a cluster snapshot status a9s does not recognise, so a9s cannot tell whether the snapshot can be restored from. Check it in the RDS console before counting it as a recovery point. |
| dbc-snap.warn.manual_unused | manual, unused <N>d | warn | wave1 | manual | This manual snapshot has sat unused for a long time, and manual snapshots are never removed automatically, so it is billed indefinitely until somebody deletes it. Confirm whether it is a deliberate archive, and delete it if it is not. |
| dbc-snap.warn.unencrypted | unencrypted | warn | wave1 | all | The snapshot is stored unencrypted, and any cluster restored from it inherits that. Copy it with a KMS key and restore from the copy. Delete the original only if it is a manual snapshot; an automated one goes when its retention period expires. |
| dbc-snap.orphan | orphan: source cluster deleted | broken | wave2 | all | The cluster this snapshot came from is gone, so nothing is producing newer recovery points from it. Check the other snapshots and backups of that cluster before deciding whether this is the last copy. Give it a retention decision and an owner, or delete it. |
| dbc-snap.past-retention | automated, <N>d past retention | broken | wave2 | automated | This automated cluster snapshot is older than the retention period that should have removed it, so it is outliving the policy meant to manage it. Copy it to a manual snapshot if the data is worth keeping deliberately; otherwise adjust the retention setting or remove the retained automated backup that holds it. |
| dbc-snap.public | shared with all AWS accounts | broken | wave2 | manual | The snapshot is shared with every AWS account, so anyone can restore it and read the cluster it came from. Remove `all` from the snapshot's restore attribute. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| dbc | DB Cluster | yes |
| kms | KMS Key | no |
| vpc | VPC | no |
| backup | Backup Plans | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
