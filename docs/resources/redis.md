---
shortName: redis
name: ElastiCache Redis
awsApiRef: https://docs.aws.amazon.com/AmazonElastiCache/latest/APIReference/API_ReplicationGroup.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# redis — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `redis`
- **Display name**: ElastiCache Redis
- **AWS API reference**: <https://docs.aws.amazon.com/AmazonElastiCache/latest/APIReference/API_ReplicationGroup.html>
- **List API**: `DescribeReplicationGroups`
- **Describe API (if any)**: not used (Wave 2 is `None` for `redis`)

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `alarm`, `cfn`, `ct-events`, `kms`, `logs`, `secrets`, `sg`, `sns`, `subnet`, `vpc`.

### `alarm`

- **Why related**: CloudWatch alarms fire on a failing Redis replication group during incidents — operator wants to see which thresholds tripped (cache hit rate, eviction, replication lag) before deciding whether this is a capacity issue or a data-plane issue.
- **How discovered**: cross-reference the already-loaded `alarm` list by `Dimensions.CacheClusterId` matching any member in `ReplicationGroup.MemberClusters[]`, or by a `ReplicationGroupId` dimension where the alarm is scoped to the group directly — a9s-devops: attached alarms are not a field on the replication group; the reverse lookup on the loaded alarm list is how operators find them in the Console.
- **Count shown**: yes.

### `cfn`

- **Why related**: when Redis is provisioned by IaC, the operator's first question after a degraded row is "whose stack owns this?" so the ownership pivot lands them on the change-control surface.
- **How discovered**: look up the `aws:cloudformation:stack-name` tag on the replication group via `ListTagsForResource` — a9s-devops: `ReplicationGroup` has no stack field; the AWS-managed tag is the only reliable IaC-ownership pivot, and `ListTagsForResource` is a single bounded extra call per resource of interest (or skipped if tags are already in the loaded sweep).
- **Count shown**: yes.

### `ct-events`

- **Why related**: universal pivot — applies to every registered type; see docs/related-resources.md §Policy. Audit trail for group changes (MODIFY, FAILOVER, DELETE).
- **How discovered**: `LookupEvents` filtered by `ResourceName=ReplicationGroupId` or by `EventSource=elasticache.amazonaws.com`.
- **Count shown**: yes.

### `kms`

- **Why related**: at-rest encryption key — if KMS key is pending deletion or disabled, the replication group can't read its data; this pivot lets the operator confirm key state on a Broken row.
- **How discovered**: read field `ReplicationGroup.KmsKeyId` (AWS SDK Go v2 — `elasticache/types.ReplicationGroup` § `KmsKeyId`), then cross-reference the already-loaded `kms` list by `KeyId`/`KeyArn`.
- **Count shown**: yes.

### `logs`

- **Why related**: ElastiCache can ship slow-log and engine-log streams to CloudWatch Logs; when latency misbehaves, the operator wants direct link to the log group.
- **How discovered**: read field `ReplicationGroup.LogDeliveryConfigurations[].DestinationDetails.CloudWatchLogsDetails.LogGroup` (AWS SDK Go v2 — `elasticache/types.LogDeliveryConfiguration` § `DestinationDetails`), then cross-reference the loaded `logs` list.
- **Count shown**: yes.

### `secrets`

- **Why related**: when AUTH is enabled, the operator's AUTH token is stored in Secrets Manager (rotation pivot). Finding the backing secret lets them copy/rotate without leaving a9s.
- **How discovered**: no AWS field on `ReplicationGroup` links a secret directly; `ReplicationGroup.AuthTokenEnabled` is a boolean. Discovery relies on tag or naming convention — e.g. a secret tagged `elasticache:replication-group-id=<id>` or named `<id>/auth-token`. Operators who follow a rotation convention find the secret via Secrets Manager tag search — a9s-devops: possible=yes via tag-based cross-reference of the loaded `secrets` list, worth=yes because AUTH rotation is a real workflow; the count is best-effort and may be zero when no convention is followed.
- **Count shown**: yes (best-effort; zero when no tag/naming match).

### `sg`

- **Why related**: "why can't my app reach Redis?" always ends at a security-group rule. This pivot is the first stop during a connectivity incident.
- **How discovered**: `SecurityGroups[]` is **not** a field on `ReplicationGroup`; it lives on each member `CacheCluster` (AWS SDK Go v2 — `elasticache/types.CacheCluster` § `SecurityGroups`). Resolve by calling `DescribeCacheClusters(CacheClusterId=<MemberClusters[0]>)` and reading `SecurityGroups[].SecurityGroupId`, then cross-reference the loaded `sg` list — a9s-devops: one Describe call on any one member is sufficient because all members of a replication group share the same SG set.
- **Count shown**: yes.

### `sns`

- **Why related**: ElastiCache publishes lifecycle events (failover, node-replacement) to an SNS topic; that topic is where the on-call pager listens.
- **How discovered**: `NotificationConfiguration.TopicArn` is **not** on `ReplicationGroup`; it is on `CacheCluster` (AWS SDK Go v2 — `elasticache/types.CacheCluster` § `NotificationConfiguration`). Resolve by the same `DescribeCacheClusters` call used for `sg`; count the topic when `TopicStatus` is `active` — notifications are sent only then ([API_ModifyCacheCluster](https://docs.aws.amazon.com/AmazonElastiCache/latest/APIReference/API_ModifyCacheCluster.html)) — and cross-reference the loaded `sns` list by topic ARN — a9s-devops: possible=yes via the member-cluster Describe.
- **Count shown**: yes.

### `subnet`

- **Why related**: the subnet group controls which AZs Redis can live in; a disappearing subnet breaks replacement-node placement.
- **How discovered**: `CacheSubnetGroupName` is on `CacheCluster`, not `ReplicationGroup` — call `DescribeCacheClusters` on one member, then `DescribeCacheSubnetGroups(CacheSubnetGroupName=<name>)` to read `CacheSubnetGroup.Subnets[].SubnetIdentifier` (AWS SDK Go v2 — `elasticache/types.CacheSubnetGroup` § `Subnets`). Cross-reference the loaded `subnet` list — a9s-devops: two bounded extra calls (one `DescribeCacheClusters`, one `DescribeCacheSubnetGroups`) resolve the full subnet set for the group.
- **Count shown**: yes.

### `vpc`

- **Why related**: identifies the VPC the group lives in — the root of every connectivity diagnostic.
- **How discovered**: same call chain as `subnet`; read `CacheSubnetGroup.VpcId` (AWS SDK Go v2 — `elasticache/types.CacheSubnetGroup` § `VpcId`) and cross-reference the loaded `vpc` list.
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeReplicationGroups](https://docs.aws.amazon.com/AmazonElastiCache/latest/APIReference/API_DescribeReplicationGroups.html)

Transcribed from `docs/attention-signals.md § Signals § DATABASES & STORAGE` row `redis`.

### 3.1 Wave 1 — zero extra API calls

- **Not a signal — engines listed**: the `redis` list holds the replication groups whose `ReplicationGroup.Engine` is `"redis"` or `"valkey"`. A Valkey replication group carries the same encryption, authentication and backup fields as a Redis OSS one, and every signal below judges both the same way; a group of any other engine is not listed. The detail view shows `Engine`, so the operator can tell a Valkey group from a Redis OSS one.
  - **How obtained**: list-response field `Engine` on `DescribeReplicationGroups` (`elasticache/types.ReplicationGroup.Engine`), compared without case.

- **Detail-only visibility (no state bucket, no phrase — renders in the detail view only)**: per-node AZ + role breakdown.
  - **How obtained**: list-response field `NodeGroups[].NodeGroupMembers[]` on `DescribeReplicationGroups`, exposing `CacheClusterId`, `CurrentRole` (`"primary"` / `"replica"` — docs note `CurrentRole` is populated for cluster-mode-DISABLED only; may be nil on cluster-mode-enabled), `PreferredAvailabilityZone`. a9s-devops (2026-04-23): operator needs to see "which AZ is the primary, which AZ(s) host replicas" during failover triage; this data is free on the list response and belongs in the detail view's Attention section or an adjacent detail row. It is NOT surfaced as a list-level phrase because "primary AZ = <x>" is not actionable by itself — it's context for the shard-transition signal above.

- **Signal**: `ReplicationGroup.Status in ("creating", "deleting")`.
  - **State bucket**: Warning.
  - **How obtained**: list-response field `Status` on `DescribeReplicationGroups`. Applies when the RG itself is being created or torn down. A `deleting` group keeps this state finding only: no shard, posture or failover signal stands beside it.

- **Signal**: `Status == modifying` (single-shard).
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Status == snapshotting` (single-shard).
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Status == deleting`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `ReplicationGroup.Status == "create-failed"`.
  - **State bucket**: Broken.
  - **How obtained**: list-response field `Status` on `DescribeReplicationGroups`.

- **Signal**: `any NodeGroup.Status != "available"` AND `len(NodeGroups) > 1` (cluster-mode-enabled, per-shard transition).
  - **State bucket**: Warning.
  - **How obtained**: list-response field `NodeGroups[].Status` on `DescribeReplicationGroups` (SDK Go v2 `elasticache/types.NodeGroup.Status *string`; enum matches RG `Status` — `available`, `creating`, `modifying`, `deleting`). One distinct §4 phrase per transitioning shard keyed on `NodeGroupId` + its status, beside the group's own state finding. Rule 7 `(+N-1)` suffix applies when multiple shards are non-available — N = total count of non-available NodeGroups in this RG; the rendered suffix is literally `(+N-1)` (e.g. three transitioning shards → `shard <top-id>: <state> (+2)`).

- **Signal**: `ReplicationGroup.Status in ("modifying", "snapshotting")` AND `len(NodeGroups) <= 1`.
  - **State bucket**: Warning.
  - **How obtained**: list-response field `Status`. For cluster-mode-DISABLED Redis (0-1 node groups), the RG-level phrase is the operator's primary reading — no shard suffix is added on the common path.

- **Signal**: `any NodeGroup.Status == creating` (multi-shard).
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `any NodeGroup.Status == deleting` (multi-shard).
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `AutomaticFailover != "enabled"` on a multi-AZ replication group.
  - **State bucket**: Warning.
  - **How obtained**: list-response fields `AutomaticFailover` and `MultiAZ` on `DescribeReplicationGroups` (multi-AZ detected via `MultiAZ == "enabled"` per `elasticache/types.MultiAZStatus`).

- **Signal**: `StorageEncryptionType == none`, or, when ElastiCache reports no
  type, `AtRestEncryptionEnabled` not true. The flag reads false on some
  encrypted groups; the type carries the effective state.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `TransitEncryptionEnabled` not true.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `AuthTokenEnabled` not true while in-transit encryption is on and
  no user group is attached. ElastiCache refuses an AUTH token alongside a user
  group, so an RBAC group authenticates by having no token.
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `SnapshotRetentionLimit` 0 or absent.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Status` outside the documented list.
  - **State bucket**: Warning. The row shows the value AWS reported.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

No Wave 2 signals.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: CloudWatch `DatabaseMemoryUsagePercentage`.
- OUT OF SCOPE: CloudWatch `Evictions`.
- OUT OF SCOPE: CloudWatch `ReplicationLag`.
- OUT OF SCOPE: CloudWatch `EngineCPUUtilization`.
- **OUT OF SCOPE: CloudTrail-sourced failover event correlation** (e.g. `ReplicationGroup-FailingOver`, `ReplicationGroupFailoverComplete`, `ForcedFailover`) as a list-time attention signal.
  - **Rationale**: the operator intent ("show which AZ is failing over right now") is real and legitimate, but CloudTrail `LookupEvents` is account-wide rate-limited to 2 TPS. Per-row Wave-2 lookup on a 50-RG account would take 25+ seconds to populate the list. A single bulk-lookup call per list fetch (`LookupEvents(EventName ∈ {ReplicationGroupFailingOver, FailoverCompleted, ForcedFailover})` with short lookback) is technically possible but adds a second "time budget" to every redis list, and the same data is already reachable via the existing `ct-events` related-panel pivot when the operator opens the detail view of a suspicious row — that is the right place for historical-event correlation, not the list.
  - a9s-devops (2026-04-23): possible=yes (Option B bulk-lookup), worth=no at list level. The Wave-1 `shard <ng-id>: modifying` phrase plus the per-node AZ visibility in the detail view already tells the operator "a shard is transitioning and here's where it lives" — which is what they need to decide the next action. Adding CloudTrail on top without solving rate-limit discipline invites regressions on medium+ accounts. Operators wanting exact event timestamps drill into `ct-events` from detail.
- OUT OF SCOPE: per-shard replication lag (`NodeGroup` does not expose it; only CloudWatch does — already listed above).

### 3.4 On-Demand Detail Enrichment

Opening the detail, YAML, or JSON view reads the group's first member cluster. List views are never affected.

- AWS API: `DescribeCacheClusters` of `MemberClusters[0]`
- Payload: `EngineVersion`, `CacheParameterGroup`, `PreferredMaintenanceWindow`, `CacheSubnetGroupName` and `SecurityGroups`, as AWS returns them
- Cache: none
- Failure: a flash message; the rows show `not read: <cause>`. A group with no member shows `-`

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `redis`: Wave 1 issue-colored rows only — this type registers no Wave 2 enricher, so nothing else bumps the count.
<!-- END GENERATED: badge -->

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `Status == creating` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `creating — new group` |
| `Status == modifying` (single-shard) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `modifying — config change` |
| `Status == snapshotting` (single-shard) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `snapshotting — backup running` |
| `Status == deleting` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `deleting — teardown` |
| `Status == create-failed` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `create failed — see events` |
| `any NodeGroup.Status == modifying` (multi-shard) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `shard <shard id>: <status>` |
| `any NodeGroup.Status == snapshotting` (multi-shard) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `shard <shard id>: <status>` |
| `any NodeGroup.Status == creating` (multi-shard) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `shard <shard id>: <status>` |
| `any NodeGroup.Status == deleting` (multi-shard) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `shard <shard id>: <status>` |
| `AutomaticFailover != enabled` on multi-AZ | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `multi-AZ without auto-failover` |
| `StorageEncryptionType == none`, else `AtRestEncryptionEnabled` not true | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `encryption at rest off` |
| `TransitEncryptionEnabled` not true, or `TransitEncryptionMode == preferred` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `encryption in transit not enforced` |
| `AuthTokenEnabled` not true while in-transit encryption is on and no user group is attached | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `no authentication token` |
| `SnapshotRetentionLimit` 0 or absent | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `automatic backups off` |
| `Status` outside the documented list | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<status> (unrecognised)` |

Notes for fillers:

- No `bare state keyword` appears in S4 alone; every row pairs the state with a short reason the operator cares about.
- The `create-failed` S4 text explicitly points to events because `ReplicationGroup` carries no `FailureMessage` or `FailureCode` field — a9s-devops confirmed the cause text is only available via CloudTrail for Redis create failures.
- The `AutomaticFailover != enabled` row only applies when `MultiAZ == "enabled"` — single-AZ groups are not expected to have automatic failover and do not produce this finding.
- **Shard-level vs RG-level precedence**: for cluster-mode-DISABLED Redis (0-1 node groups), the RG-level phrases (`modifying — config change`, `snapshotting — backup running`) are used as today. For cluster-mode-ENABLED Redis (N ≥ 2 node groups), the RG-level transient phrase is DROPPED in favour of one distinct §4 phrase per transitioning shard (`shard <ng-id>: modifying`, etc.). This preserves the UX for 95% of deployments (single-shard Redis is the common case) while giving cluster-mode-enabled operators the precise shard ID they need during incident triage.
- **Rule 7 and shard phrases**: when multiple shards are transitioning at once, each shard is a distinct §4 phrase, so rule 7's `(+N-1)` suffix applies across shards (e.g. `shard 0001: modifying (+1)` when both `0001` and `0002` are modifying). Precedence among shard phrases is alphabetical by `<ng-id>: <state>` (e.g. `0001` before `0002`). `create-failed` (Broken) still beats any shard-level Warning.
- **Per-node AZ / role visibility**: the detail view's Attention section renders one row per non-available shard with primary AZ + replica AZs alongside the shard ID. `NodeGroupMember.CurrentRole` may be nil for cluster-mode-enabled (AWS SDK docs) — render role as `primary` / `replica` when the field is populated, fall back to endpoint-match (`PrimaryEndpoint` vs `ReadEndpoint`) or omit the role label otherwise. When `CurrentRole` is populated on cluster-mode-disabled groups, the same shard-ID-aware detail block applies — but since single-shard RGs don't hit the shard phrase path, the AZ breakdown only renders when the Attention section is already shown for another reason (e.g. `modifying — config change` on single-shard). Implementation SHOULD render the per-node AZ row for every non-Healthy detail view where NodeGroups is populated, regardless of shard count — the extra 1-3 lines of context are cheap and match the operator ask.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? All Warning rows carry an explicit cause in the Status column and are self-explanatory; the only partial exception is `create failed — see events`, which directs the operator to CloudTrail because AWS does not expose a cause field on `ReplicationGroup`. The operator knows the row is broken and knows where to look next without opening detail — acceptable as designed.

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").
- Per-node-group (shard) status. `NodeGroup.Status` exists (`elasticache/types.NodeGroup` § `Status`) but a9s lists replication groups, not individual shards — a9s-devops: shard-level detail belongs in the detail view's shard panel, not in list-level attention, because it would force shard-aware fan-out the Wave 1 budget does not allow.
- In-transit / at-rest encryption posture (`TransitEncryptionEnabled`, `AtRestEncryptionEnabled`) — a9s-devops: possible=yes, worth=no at list level; encryption posture is audit-scope rather than incident-scope, and surfacing it as a Warning would noisy-up every legacy group without driving action. Best left to a future audit view.
- AUTH / user-group posture (`AuthTokenEnabled`, `UserGroupIds`) — a9s-devops: possible=yes, worth=no at list level; same reasoning as encryption posture.

## 6. Citations

- Contract URL and expected related targets — `docs/related-resources.md` § Per-type contract row `redis`.
- `ReplicationGroup.Engine` — AWS SDK Go v2 `elasticache/types.ReplicationGroup` § `Engine *string`. `DescribeReplicationGroups` answers Redis OSS and Valkey groups through the one call, and the `redis` list holds both.
- `ReplicationGroup.NodeGroups[]` — AWS SDK Go v2 `elasticache/types.ReplicationGroup` § `NodeGroups []NodeGroup`.
- `NodeGroup.Status` / `NodeGroupId` / `NodeGroupMembers` — AWS SDK Go v2 `elasticache/types.NodeGroup` § `Status *string`, `NodeGroupId *string`, `NodeGroupMembers []NodeGroupMember`.
- `NodeGroupMember.CurrentRole` / `PreferredAvailabilityZone` / `CacheClusterId` — AWS SDK Go v2 `elasticache/types.NodeGroupMember` § respective fields. Docs note `CurrentRole` is only populated for cluster-mode-DISABLED Redis.
- Valkey replication groups in the `redis` list — no other type lists them, and the posture fields the signals read (`AtRestEncryptionEnabled`, `TransitEncryptionEnabled`, `AuthTokenEnabled`, `SnapshotRetentionLimit`) are the replication group's own for both engines.
- Wave-1 shard-level signals — a9s-devops (2026-04-23): cluster-mode-enabled Redis operators need shard ID + per-node AZ when a shard transitions. Data is free on the list response. Implemented as a shard-aware §4 phrase on multi-shard RGs; single-shard RGs preserve the existing phrase for UX stability.
- Wave-3 CloudTrail-failover rationale — a9s-devops (2026-04-23): `LookupEvents` 2 TPS rate limit makes per-row Wave-2 lookup too slow on medium+ accounts; bulk-lookup per list fetch is technically possible but adds a second time budget and duplicates functionality already reachable via the `ct-events` related-panel pivot.
- Tightened CT-events checker match — review finding P2-2 (2026-04-23): the `ResourceName` match must be exact equality (not substring) to avoid overmatching similarly named groups (`prod-redis` vs `prod-redis-sessions`); the `EventSource == "elasticache.amazonaws.com"` fallback must be removed because it matches ElastiCache activity for every RG on the account.
- KMS and VPC checkers: `checkRedisKMS` reads `KmsKeyId` from the list response and counts the key when a by-ID read or the session's list has it. `checkRedisVPC` takes `VpcId` from the subnet-group chain and counts the VPC when it is in the VPC list, whose first page is read when no list is held.
- Per-target reasoning (alarm, cfn, ct-events, kms, logs, secrets, sg, sns, subnet, vpc) — `docs/related-resources.md` § `redis`.
- Wave 1 signals and state buckets — `docs/attention-signals.md § Signals § DATABASES & STORAGE` row `redis`.
- Wave 3 out-of-scope metrics — `docs/attention-signals.md § Not yet implemented`.
- List API `DescribeReplicationGroups` — `core/aws/redis.go`.
- `ReplicationGroup.Status` enum values (`available`, `creating`, `modifying`, `deleting`, `snapshotting`, `create-failed`) — AWS SDK Go v2 — `elasticache/types.ReplicationGroup` § `Status`.
- `ReplicationGroup.KmsKeyId` — AWS SDK Go v2 — `elasticache/types.ReplicationGroup` § `KmsKeyId`.
- `ReplicationGroup.LogDeliveryConfigurations[]` — AWS SDK Go v2 — `elasticache/types.ReplicationGroup` § `LogDeliveryConfigurations`; `LogDeliveryConfiguration.DestinationDetails` — AWS SDK Go v2 — `elasticache/types.LogDeliveryConfiguration` § `DestinationDetails`.
- `ReplicationGroup.MemberClusters` — AWS SDK Go v2 — `elasticache/types.ReplicationGroup` § `MemberClusters`.
- `ReplicationGroup.AutomaticFailover` enum (`enabled`, `enabling`, `disabled`, `disabling`) — AWS SDK Go v2 — `elasticache/types.AutomaticFailoverStatus`.
- `ReplicationGroup.MultiAZ` enum (`enabled`, `disabled`) — AWS SDK Go v2 — `elasticache/types.MultiAZStatus`.
- `CacheCluster.SecurityGroups[]` — AWS SDK Go v2 — `elasticache/types.CacheCluster` § `SecurityGroups`.
- `CacheCluster.NotificationConfiguration` — AWS SDK Go v2 — `elasticache/types.CacheCluster` § `NotificationConfiguration`.
- `CacheCluster.CacheSubnetGroupName` — AWS SDK Go v2 — `elasticache/types.CacheCluster` § `CacheSubnetGroupName`.
- `CacheSubnetGroup.Subnets[].SubnetIdentifier` — AWS SDK Go v2 — `elasticache/types.CacheSubnetGroup` § `Subnets`.
- `CacheSubnetGroup.VpcId` — AWS SDK Go v2 — `elasticache/types.CacheSubnetGroup` § `VpcId`.
- Read-only invariant — `docs/architecture.md` § "What is a9s?" ("a9s is a read-only terminal UI for AWS … Every AWS API call is a List, Describe, or Get operation").
- `alarm` discovery — a9s-devops (2026-04-20): possible=yes, worth=yes. No field on `ReplicationGroup` lists attached alarms; discovery is a reverse lookup on the loaded `alarm` list by `Dimensions.CacheClusterId` matching `ReplicationGroup.MemberClusters[]`, same pivot the Console uses on the replication-group detail page.
- `cfn` discovery — a9s-devops (2026-04-20): possible=yes, worth=yes. `ReplicationGroup` has no stack field; the `aws:cloudformation:stack-name` tag is the only reliable IaC-ownership pivot, resolved via `ListTagsForResource`.
- `secrets` discovery — a9s-devops (2026-04-20): possible=partial, worth=yes. No AWS field links a replication group to a Secrets Manager ARN; tag-based or naming-convention cross-reference on the loaded `secrets` list is the operator's real-world pivot during AUTH rotation; best-effort, may return zero.
- `sg` / `sns` discovery via member Describe — a9s-devops (2026-04-20): possible=yes, worth=yes. Both fields live on `CacheCluster`, not `ReplicationGroup`; one `DescribeCacheClusters` call on any member resolves both because all members share the SG set and notification topic.
- `subnet` / `vpc` discovery via subnet-group chain — a9s-devops (2026-04-20): possible=yes, worth=yes. Two bounded Describe calls (one `DescribeCacheClusters`, one `DescribeCacheSubnetGroups`) resolve the full subnet set and parent VPC.
- `create-failed` cause text unavailable on `ReplicationGroup` — a9s-devops (2026-04-20): possible=no, worth=yes. AWS does not expose a `FailureMessage`/`FailureCode` field on the replication-group response; the cause is only in CloudTrail events; S4 directs the operator there.
- Encryption / AUTH posture out of scope at list level — a9s-devops (2026-04-20): possible=yes, worth=no. Audit-scope not incident-scope; surfacing as Warning would noisy-up legacy groups without driving action.
- Shard-level status out of scope at list level — a9s-devops (2026-04-20): possible=yes, worth=no at list level. `NodeGroup.Status` exists but belongs in a per-replication-group shard panel, not on the list row.

<!-- BEGIN GENERATED: header -->
redis — DATABASES & STORAGE. Status key: `status` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| redis.broken.create_failed | create failed — see events | broken | wave1 | The replication group never came up, so nothing can connect to it. Read the group's events for the failing step — subnet capacity, the parameter group, or the node type in that Availability Zone — then delete it and create it again once fixed. |
| redis.warn.creating | creating — new group | warn | wave1 | Nodes are still being provisioned, so the endpoint is not ready to take connections. Wait for the group to become available before pointing an application at it. |
| redis.warn.deleting | deleting — teardown | warn | wave1 | The group's nodes are being removed and its endpoint stops answering shortly. Confirm nothing still connects to it — a cache that disappears usually shows up as latency on the database behind it. |
| redis.warn.modifying | modifying — config change | warn | wave1 | A configuration change is being applied, and depending on the change the group may fail over or restart nodes while it runs. Expect brief connection resets, and hold off on further changes until it settles. |
| redis.warn.snapshotting | snapshotting — backup running | warn | wave1 | A backup is being taken, which uses memory and I/O on the node doing it and can slow responses on a busy group. Nothing to fix; move the backup window outside peak hours if this keeps appearing during traffic. |
| redis.warn.unrecognised_status | <status> (unrecognised) | warn | wave1 | ElastiCache reports a replication group status a9s does not recognise, so a9s cannot tell whether the group serves connections. Check the group's events before relying on it. |
| redis.warn.shard_issue | shard <shard id>: <status> | warn | wave1 | One shard of this group is not in a normal state, so the keys that hash to it may be unavailable or served without a replica. Check that shard's nodes and its failover history before treating the whole group as healthy. |
| redis.warn.multiaz_without_auto_failover | multi-AZ without auto-failover | warn | wave1 | The group has replicas in more than one Availability Zone but will not promote them by itself, so losing the primary means downtime until somebody fails it over by hand. Turn automatic failover on — the replicas are already being paid for. |
| redis.encryption-at-rest-off | encryption at rest off | warn | wave1 | Cached data is written to disk and to backups unencrypted. Encryption at rest can only be turned on at creation time — recreate the replication group with it enabled and migrate. |
| redis.encryption-in-transit-off | encryption in transit not enforced | warn | wave1 | Clients can reach this group in cleartext — in-transit encryption is off, or its mode is preferred, which accepts unencrypted connections — so anyone with VPC access can read the cached data. Enable in-transit encryption on the replication group and set its mode to required. |
| redis.no-auth | no authentication token | broken | wave1 | The group accepts any client that can reach it — encryption in transit is on but no authentication token is required. Set one, so a network-level reachability mistake is not immediately a data breach. |
| redis.no-backup | automatic backups off | warn | wave1 | Automatic backups are off, so a failed replication group takes its data with it. Set a snapshot retention limit of at least one day. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| alarm | CW Alarms | yes |
| cfn | CloudFormation | yes |
| ct-events | CloudTrail Events | no |
| kms | KMS Key | no |
| logs | Log Groups | yes |
| secrets | Secrets Manager | yes |
| sg | Security Groups | yes |
| sns | SNS Topics | yes |
| subnet | Subnets | yes |
| vpc | VPC | no |
<!-- END GENERATED: related -->
