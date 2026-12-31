---
shortName: efs
name: EFS File Systems
awsApiRef: https://docs.aws.amazon.com/efs/latest/ug/API_FileSystemDescription.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# efs — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `efs`
- **Display name**: EFS File Systems
- **AWS API reference**: <https://docs.aws.amazon.com/efs/latest/ug/API_FileSystemDescription.html>
- **List API**: `DescribeFileSystems` — returns `FileSystemDescription[]`. The SDK confirms `LifeCycleState`, `NumberOfMountTargets`, `FileSystemId`, `FileSystemArn`, `Name`, `KmsKeyId`, `Encrypted`, `SizeInBytes`, `PerformanceMode`, `ThroughputMode` are all on the description shape, so both Wave 1 signals are reachable with zero extra calls.
- **Describe API (if any)**: `DescribeMountTargets` per file system — used in Wave 2 to read each mount target's `LifeCycleState`, `SubnetId`, `VpcId`, `NetworkInterfaceId`. These fields do not exist on the file-system summary.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `alarm`, `backup`, `cfn`, `ct-events`, `ecs-task`, `eni`, `kms`, `lambda`, `sg`, `subnet`, `vpc`.

### `alarm`

- **Why related**: CloudWatch alarms watching FS metrics — typically `BurstCreditBalance`, `PercentIOLimit`, `PermittedThroughput` — are the first place an operator looks when an EFS-backed workload slows down.
- **How discovered**: cross-reference the already-loaded `alarm` list for alarms with `Namespace=AWS/EFS` and `Dimensions[].Name=FileSystemId, Value=<fs-id>` — a9s-devops: `DescribeAlarms` returns dimensions on each alarm; no extra call needed when the sibling list is already in the sweep.
- **Count shown**: yes.

### `backup`

- **Why related**: AWS Backup recovery points for this file system — the only place operators recover from accidental deletion or corruption, since EFS itself has no snapshot surface.
- **How discovered**: Reverse-scan the already-loaded `backup` list with `FileSystemDescription.FileSystemArn` and the file system's own `Tags`. A plan covers the file system iff any one of its selections does, each applied as AWS does: `(Resources match OR ListOfTags match) AND every Conditions clause AND NOT NotResources match`, with AWS wildcard semantics. A match on `*`, a service name (`arn:aws:<service>:*`) or tags alone counts only when the Region has the resource's type opted in to AWS Backup (`DescribeRegionSettings`, read with the backup list); a pattern naming the resource type or the exact ARN counts regardless. When the opt-in could not be read and a match rests on it, the count is unknown. A plan whose selections were not all read makes the count a lower bound, or unknown when no plan is known to cover the file system.
- **Count shown**: yes.

### `cfn`

- **Why related**: CloudFormation stack that created the FS — provenance and blast-radius when planning changes.
- **How discovered**: read the `aws:cloudformation:stack-name` tag on `FileSystemDescription.Tags[]`; cross-reference the loaded `cfn` list by stack name — a9s-devops: EFS tags are returned on the description directly (no extra `ListTagsForResource`); CloudFormation-managed resources always carry this tag. Fall back to "none" if the tag is absent.
- **Count shown**: yes (typically 1).

### `ecs-task`

- **Why related**: ECS tasks mounting this file system via EFS volume configuration.
- **How discovered**: cross-reference the already-loaded `ecs-task` list for tasks whose task definition has `volumes[].efsVolumeConfiguration.FileSystemId == <fs-id>`. The ecs-task fetcher joins task-definitions upstream — once per unique `TaskDefinitionArn` in the sweep via `DescribeTaskDefinition` — and attaches the resolved `Volumes` onto the task Resource so the EFS checker reads `FileSystemId` values without any per-detail-view call. See §6 citation `user decision (2026-04-24)`.
- **Count shown**: yes.

### `eni`

- **Why related**: Mount-target ENIs — the exact network-interface objects AWS provisions per mount target, one per AZ the FS is mounted in.
- **How discovered**: zero-call ENI scan — a mount-target ENI names its file system in `NetworkInterface.Description`, in the documented form (`Mount target fsmt-… for file system fs-…`) or the console's (`EFS mount target for fs-… (fsmt-…)`); the id is read as a whole token, so one file system's id never matches another's longer one.
- **Count shown**: yes (equals `NumberOfMountTargets` on a healthy FS).

### `kms`

- **Why related**: Customer-managed KMS key encrypting the FS at rest — when the key is scheduled for deletion or disabled, every read/write against the FS starts failing.
- **How discovered**: read `FileSystemDescription.KmsKeyId` directly; cross-reference the loaded `kms` list by key ARN/alias.
- **Count shown**: yes (0 or 1).

### `lambda`

- **Why related**: Lambda functions mounting this file system via `FileSystemConfigs` — directly affected when the FS becomes unreachable.
- **How discovered**: cross-reference the already-loaded `lambda` list for functions whose `FunctionConfiguration.FileSystemConfigs[].Arn` matches `FileSystemArn` — a9s-devops: `FileSystemConfigs[].Arn` is an access-point ARN, not the FS ARN directly; match by prefix (access-point ARN embeds the FS id) so both forms resolve.
- **Count shown**: yes.

### `sg`

- **Why related**: Security groups attached to each mount target ENI — the first thing to check when clients get `connection refused` on port 2049.
- **How discovered**: zero-call ENI scan — union `NetworkInterface.Groups[].GroupId` across the already-loaded ENIs whose description names this file system, and cross-reference the loaded `sg` list. `DescribeMountTargetSecurityGroups` per mount target gives the same set at the cost of one call each.
- **Count shown**: yes.

### `subnet`

- **Why related**: Subnets hosting the mount-target ENIs — an AZ's worth of connectivity for this FS dies when its subnet loses routing.
- **How discovered**: zero-call ENI scan — take the `NetworkInterface.SubnetId` of every already-loaded ENI whose description names this file system, and cross-reference the loaded `subnet` list.
- **Count shown**: yes (equals `NumberOfMountTargets`).

### `vpc`

- **Why related**: The VPC the file system is mounted into — EFS mount targets are VPC-scoped, and a FS in a VPC that's being retired is a FS being retired.
- **How discovered**: zero-call ENI scan — take the `NetworkInterface.VpcId` of every already-loaded ENI whose description names this file system (all mount targets of one file system share a VPC); cross-reference the loaded `vpc` list.
- **Count shown**: yes (typically 1).

### `ct-events`

- **Why related**: Universal pivot — who created, modified, tagged, or deleted this file system; who changed lifecycle / throughput mode.
- **How discovered**: pre-built CloudTrail query scoped to `FileSystemId` as the resource identifier (EFS `elasticfilesystem.amazonaws.com` event source).
- **Count shown**: unknown (CloudTrail queries are windowed; a reliable total isn't available without a separate count call).
- Universal pivot — applies to every registered type; see `docs/related-resources.md` §Policy.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeMountTargets](https://docs.aws.amazon.com/efs/latest/ug/API_DescribeMountTargets.html)

Transcribed from `docs/attention-signals.md § Signals § DATABASES & STORAGE` row `efs`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

- **Signal**: `LifeCycleState == creating`.
  - **State bucket**: Warning.
  - **How obtained**: `FileSystemDescription.LifeCycleState` from `DescribeFileSystems`.

- **Signal**: `LifeCycleState == updating`.
  - **State bucket**: Warning.
  - **How obtained**: `FileSystemDescription.LifeCycleState` from `DescribeFileSystems`.

- **Signal**: `LifeCycleState == deleting`.
  - **State bucket**: Warning.
  - **How obtained**: `FileSystemDescription.LifeCycleState` from `DescribeFileSystems`.

- **Signal**: `LifeCycleState == error`.
  - **State bucket**: Broken.
  - **How obtained**: `FileSystemDescription.LifeCycleState` from `DescribeFileSystems`.

- **Signal**: `NumberOfMountTargets == 0`.
  - **State bucket**: Broken.
  - **How obtained**: `FileSystemDescription.NumberOfMountTargets` from `DescribeFileSystems`. A FS with no mount targets is unreachable from any client — no NFS endpoint exists in any subnet.

- **Signal**: `Encrypted` not true.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `LifeCycleState == deleted`.
  - **State bucket**: Dim. Ended: no posture finding and no Wave 2 read.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `LifeCycleState` outside `LifeCycleState.Values()`.
  - **State bucket**: Warning. The row shows the value AWS reported.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal.

- **Signal**: any mount target `LifeCycleState != available`.
  - **State bucket**: Broken.
  - **API call**: `DescribeMountTargets(FileSystemId=<fs-id>)` — one call per FS.
  - **Cost shape**: per-resource.

- **Signal**: File system policy allows any principal.
  - **Explicit Deny**: a Deny statement that takes the grant from every caller on every granted resource clears the signal, and so do Deny statements that together fence both AWS service principals and every other caller to an account, organisation, VPC endpoint, address range or the principals a NotPrincipal block names. A conditional Deny that spares AWS service principals, or that names only part of the granted resources, does not clear it and is shown in the `Deny when` row. A condition that holds for a request without the key (a `ForAllValues:` operator), or that names the resource being called (`aws:ResourceAccount`, `aws:ResourceOrgID`, `aws:ResourceOrgPaths`, `s3:ResourceAccount`), scopes nobody. A policy that does not parse leaves the row not inspected, never flagged.
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: File system policy admits another account — names a principal in it, or a condition on a `*` or service-principal grant names it.
  - **Own account**: principals of the owning account are not foreign, and AWS service principals are never counted. When STS cannot name the session's account, the owning account is the one the file system's ARN names; only when neither does is the row marked not inspected.
  - **Explicit Deny**: an account an unconditional Deny takes every granted action from is not counted.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: AWS Backup policy status not `ENABLED`.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: CloudWatch `PercentIOLimit` — per-FS metric query, exceeds Wave 2 cost envelope.
- OUT OF SCOPE: CloudWatch `BurstCreditBalance` — per-FS metric query, exceeds Wave 2 cost envelope.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `efs`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `LifeCycleState == creating` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `creating` |
| `LifeCycleState == updating` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `updating` |
| `LifeCycleState == deleting` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `deleting` |
| `LifeCycleState == error` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `error` |
| `NumberOfMountTargets == 0` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `no mount targets` |
| `Encrypted` not true | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `not encrypted` |
| any mount target `LifeCycleState != available` | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `mount target down` |
| File system policy allows any principal | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `file system policy open to anyone` |
| File system policy admits another account — names a principal in it, or a condition on a `*` or service-principal grant names it | 2 | Warning | `~` | S2, S3, S4, S5 | `file system policy grants another account` |
| AWS Backup policy status not `ENABLED` | 2 | Warning | `~` | S2, S3, S4, S5 | `automatic backups off` |
| `LifeCycleState == deleted` | 1 | Dim | n/a | S2, S4 | `deleted` |
| `LifeCycleState` outside `LifeCycleState.Values()` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<state> (unrecognised)` |

Rules for filling list and detail text:

- Banned words (internal jargon must never appear here): `Wave 1`, `Wave 2`, `Wave 3`, `finding`, `enrichment`, `probe`, `truncated`, `lower bound`, `bucket`, `severity`.
- A bare state keyword in the List text column is unacceptable unless it is itself readable AWS status language (`creating`, `updating`, `deleting`, `error`) — in EFS those words are the cause the operator would read on the list.
- Keep the List text short enough to fit: ≤ 40 chars. The Detail cell quotes the finding's Detail constant verbatim, however long it is.

A policy document that does not parse, or a policy read that answers without a document, says nothing about who may call: the row reads `not inspected` instead of a verdict, and its detail names the reason, `policy does not parse` or `no policy document returned`.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes — every Wave 1/2 Broken or Warning row shows either the plain AWS lifecycle word (`error`, `deleting`) or a short cause phrase (`no mount targets`, `mount target down`) in the Status column; the operator can triage without pressing detail, and the S5 sentence in detail adds "how many / which AZ" context when they do.

### 4.2 On-Demand Detail Enrichment

Opening the detail, YAML, or JSON view reads the mount targets and the policy. List views are never affected.

- AWS API: `DescribeMountTargets` (every page up to the page cap; a list that stopped early shows what was read, and Attention reads `not inspected: <cause>`), `DescribeFileSystemPolicy`
- Payload: mount targets (zone, subnet, address, state) and the policy (JSON rendered as structured YAML), as AWS returns them
- `PolicyNotFound` is AWS's answer for a file system with no policy; the row reads `-`
- Cache: none — an operator watches a new mount target come up
- Failure: a flash message; the rows of a refused read show `not read: <cause>`, and everything else that was read is shown

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").
- `ec2` related-panel pivot — a9s-devops (2026-04-20) verdict: possible=weak, worth=no. No direct EFS→EC2 field exists; inferring mounters from "instances in mount-target subnets" is noisy, so a9s should not surface a consumer list. Operators reach EC2 via the `eni` or `subnet` pivots instead.

## 6. Citations

- a9s golden doc — EFS per-type related contract — `docs/related-resources.md` § Per-type contract row `efs`.
- a9s golden doc — EFS related-target discovery notes (KmsKeyId, mount-target ENIs/SGs/subnets, lambda mounts, ecs-task mounts, backup recovery points, cfn stack, alarm metrics) — `docs/related-resources.md` § `efs`.
- a9s golden doc — Universal-pivot policy for `ct-events` — `docs/related-resources.md` § Policy.
- a9s golden doc — the `efs` signals — `docs/attention-signals.md § Signals § DATABASES & STORAGE` row `efs`; the deferred CloudWatch metrics — `docs/attention-signals.md § Not yet implemented`.
- a9s golden doc — Read-only invariant — `docs/architecture.md` § "What is a9s?".
- AWS Go SDK v2 — `FileSystemDescription` shape and field names (`LifeCycleState`, `NumberOfMountTargets`, `FileSystemId`, `FileSystemArn`, `KmsKeyId`, `Encrypted`, `Tags`) — `AWS SDK Go v2 — service/efs/types.FileSystemDescription`.
- AWS Go SDK v2 — `LifeCycleState` enum values (`creating`, `available`, `updating`, `deleting`, `deleted`, `error`) — `AWS SDK Go v2 — service/efs/types.LifeCycleState`.
- AWS Go SDK v2 — `MountTargetDescription` fields (`LifeCycleState`, `SubnetId`, `VpcId`, `NetworkInterfaceId`, `MountTargetId`) — `AWS SDK Go v2 — service/efs/types.MountTargetDescription`.
- AWS Go SDK v2 — `DescribeFileSystems` is the list operation — `AWS SDK Go v2 — service/efs.Client.DescribeFileSystems`.
- a9s-devops consultation — `alarm` discovery via `Namespace=AWS/EFS` dimension `FileSystemId` — `a9s-devops (2026-04-20): possible=yes, worth=yes. DescribeAlarms returns dimensions; no extra call needed when sibling list is loaded.`
- a9s-devops consultation — `backup` discovery via `backup:ListRecoveryPointsByResource(ResourceArn=FileSystemArn)` — `a9s-devops (2026-04-20): possible=yes, worth=yes. FS ARN is the resource key AWS Backup indexes by.`
- a9s-devops consultation — `cfn` discovery via `aws:cloudformation:stack-name` tag on FS — `a9s-devops (2026-04-20): possible=yes, worth=yes. EFS returns tags on the description; CFN-managed resources always carry this tag.`
- a9s-devops consultation — `ec2` discovery is weak and noisy; deferred — `a9s-devops (2026-04-20): possible=weak, worth=no. No direct EFS→EC2 field; subnet-based inference is noisy. Recorded in §5 Out of Scope.`
- a9s-devops consultation — `ecs-task` discovery via task-def `volumes[].efsVolumeConfiguration.FileSystemId` — `a9s-devops (2026-04-20): possible=yes, worth=yes. Requires task-def join onto loaded ecs-task list; degrade to TBD if not joined.`
- user decision (2026-04-24) — Upgrade the ecs-task fetcher to join task-definitions (one `DescribeTaskDefinition` per unique `TaskDefinitionArn` per sweep, result cached on each task's Resource) so the EFS `ecs-task` pivot renders a non-zero count without per-detail-view probing. Ties this skill's scope to a second resource's fetcher; that change is approved in-scope for this PR.
- a9s-devops consultation — `lambda` discovery via `FunctionConfiguration.FileSystemConfigs[].Arn` — `a9s-devops (2026-04-20): possible=yes, worth=yes. FileSystemConfigs[].Arn is an access-point ARN that embeds the FS id; prefix-match so both forms resolve.`
- a9s-devops consultation — `sg` discovery via `DescribeMountTargetSecurityGroups` or ENI `Groups` join — `a9s-devops (2026-04-20): possible=yes, worth=yes. Both paths return the same SG set; prefer ENI join when eni list is already loaded.`
- a9s-devops consultation — `eni`/`subnet`/`vpc` discovery via `DescribeMountTargets` fields `NetworkInterfaceId`/`SubnetId`/`VpcId` — `a9s-devops (2026-04-20): possible=yes, worth=yes. All three are direct SDK fields on MountTargetDescription; one DescribeMountTargets call covers all three pivots.`

<!-- BEGIN GENERATED: header -->
efs — DATABASES & STORAGE. Status key: `status` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| efs.broken.error | error | broken | wave1 | The filesystem is in an error state, so mounts fail and anything depending on it is stalled. Check its events and its KMS key, and restore from a backup if it does not recover. |
| efs.broken.no_mount_targets | no mount targets | broken | wave1 | The filesystem has no mount target in any subnet, so nothing in the VPC can mount it however correct the client configuration is. Create a mount target in each Availability Zone that runs clients. |
| efs.warn.creating | creating | warn | wave1 | The filesystem is still being created and cannot be mounted yet. Wait for it to become available, then add its mount targets. |
| efs.warn.updating | updating | warn | wave1 | A change to the filesystem is being applied, such as its throughput mode or lifecycle policy. Existing mounts keep working; expect throughput to change once it lands. |
| efs.warn.deleting | deleting | warn | wave1 | The filesystem is being removed and its data goes with it; mounts still open start failing. If this was not intended, check whether an AWS Backup recovery point exists before it completes. |
| efs.mount-target-down | mount target down | broken | wave2 | A mount target for this filesystem is unavailable, so clients in that Availability Zone cannot mount it while clients elsewhere still can — which presents as a partial, confusing outage. Check the mount target's subnet and security groups, and whether the subnet still has free addresses. |
| efs.deleted | deleted | dim | wave1 | — |
| efs.warn.unrecognised_state | <state> (unrecognised) | warn | wave1 | EFS reports a file system state a9s does not recognise, so a9s cannot tell whether it can be mounted. Check the file system in the AWS console before relying on it. |
| efs.unencrypted | not encrypted | warn | wave1 | File data is stored unencrypted at rest. Encryption can only be set when the file system is created — create an encrypted file system and copy the data across. |
| efs.no-backup-policy | automatic backups off | warn | wave2 | AWS Backup is not taking daily backups of this file system, so a deletion or corruption is unrecoverable. Turn the automatic backup policy on. |
| efs.public-policy | file system policy open to anyone | broken | wave2 | The file system policy allows any principal, so anyone can use this file system, depending on the actions allowed. Replace the wildcard principal with the accounts or roles that need it, or add a condition that requires the caller's account or ARN to equal one you expect; a condition that only says whether a key is set scopes nothing. |
| efs.cross-account-policy | file system policy grants another account | warn | wave2 | The file system policy admits a caller from another AWS account, so that account can use this file system, depending on the actions allowed. Confirm each account belongs to a partner you meant to share with, and remove the rest from the file system policy. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| kms | KMS Keys | no |
| cfn | CloudFormation Stacks | yes |
| sg | Security Groups | yes |
| subnet | Subnets | yes |
| lambda | Lambda Functions | yes |
| alarm | CloudWatch Alarms | yes |
| backup | Backup Plans | yes |
| ecs-task | ECS Tasks | yes |
| eni | Network Interfaces | yes |
| vpc | VPC | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
