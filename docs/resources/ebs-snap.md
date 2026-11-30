---
shortName: ebs-snap
name: EBS Snapshots
awsApiRef: https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_Snapshot.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# ebs-snap — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `ebs-snap`
- **Display name**: EBS Snapshots
- **AWS API reference**: <https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_Snapshot.html>
- **List API**: `DescribeSnapshots`
- **Describe API (if any)**: not used (Wave 2 is `None` for this resource; `DescribeSnapshotAttribute` is Wave 3 / out of scope).

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `ami`, `backup`, `ct-events`, `ebs`, `ec2`, `kms`.

### `ami`

- **Why related**: AMIs derived from this snapshot. An AMI's `BlockDeviceMappings[].Ebs.SnapshotId` points at one or more `ebs-snap` rows; the operator wants to know which AMIs would break if this snapshot were deleted.
- **How discovered**: reverse cross-reference — scan the already-loaded `ami` list for any image whose `BlockDeviceMappings[].Ebs.SnapshotId` equals this `Snapshot.SnapshotId`. No extra API call.
- **Count shown**: unknown — `docs/related-resources.md` § `ebs-snap` does not specify.

### `backup`

- **Why related**: Snapshots covered by AWS Backup. The operator wants to see whether retention and lifecycle for this snapshot are governed by a Backup plan (so "delete this orphan snapshot to save cost" is not safe when Backup still owns it).
- **How discovered**: no direct field on `Snapshot` points at a Backup plan. AWS Backup-created snapshots carry a `Description` beginning `"Created by AWS Backup ..."` and the auto-tag `aws:backup:source-resource`, whose value is the source volume's ARN. That ARN is evaluated against the already-loaded `backup` list: a plan counts iff any one of its selections does, each applied as AWS does: `(Resources match OR ListOfTags match) AND every Conditions clause AND NOT NotResources match`, with AWS wildcard semantics. A match on `*`, a service name (`arn:aws:<service>:*`) or tags alone counts only when the Region has the resource's type opted in to AWS Backup (`DescribeRegionSettings`, read with the backup list); a pattern naming the resource type or the exact ARN counts regardless. When the opt-in could not be read and a match rests on it, the count is unknown. A snapshot with the Description alone and no source tag shows the count as unknown.
- **Count shown**: unknown — `docs/related-resources.md` § `ebs-snap` does not specify.

### `ebs`

- **Why related**: source volume. Every snapshot is born from an EBS volume; the operator jumps here to see whether the source still exists (orphan-snapshot workflow) or inspect the live volume's current state.
- **How discovered**: forward reference on `Snapshot.VolumeId` (AWS SDK Go v2 — `ec2/types.Snapshot § VolumeId`). Cross-reference the already-loaded `ebs` list by `VolumeId`; no extra API call. A snapshot made by `CopySnapshot` carries the placeholder `vol-ffffffff` and resolves a known 0. Otherwise, if the list lacks it, the source volume is deleted — this is exactly the orphan signal in §3.1.
- **Count shown**: unknown — `docs/related-resources.md` § `ebs-snap` does not specify.

### `ec2`

- **Why related**: instances that could be restored from this snapshot. Rollback / forensic workflow — "which running instance did this snapshot belong to, and could I restore it?"
- **How discovered**: `Snapshot` has no direct EC2 field. A snapshot made by `CreateImage` carries `Created by CreateImage(<instance-id>) for <ami-id>` in its `Description`; that instance ID is resolved against the already-loaded `ec2` list, because the instance is often terminated since. The count is 1 when the list holds it, a known 0 when a complete list does not, a lower bound `(0+)` when the list was cut short, and unknown when no `ec2` list is loaded. No extra API call.
- **Count shown**: unknown — `docs/related-resources.md` § `ebs-snap` does not specify.

### `kms`

- **Why related**: snapshot encryption key. When the snapshot is encrypted, operator must confirm the KMS key is Enabled and not `PendingDeletion` before restore will succeed.
- **How discovered**: forward reference on `Snapshot.KmsKeyId` (AWS SDK Go v2 — `ec2/types.Snapshot § KmsKeyId`); cross-reference the already-loaded `kms` list. No extra API call.
- **Count shown**: unknown — `docs/related-resources.md` § `ebs-snap` does not specify.

### `ct-events`

- **Why related**: audit trail for snapshot events — who created it, who tried to delete it, what copy operations ran against it.
- **How discovered**: universal pivot — applies to every registered type; see `docs/related-resources.md` §Policy.
- **Count shown**: unknown — universal pivot.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeSnapshots](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_DescribeSnapshots.html)

Transcribed from `docs/attention-signals.md § Signals § COMPUTE` row `ebs-snap`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

- **Signal**: `State == pending`.
  - **State bucket**: Warning.
  - **How obtained**: `Snapshot.State` on the `DescribeSnapshots` list response. `Progress` (`"0%"`..`"100%"`) is available on the same shape for detail.

- **Signal**: `State == error`.
  - **State bucket**: Broken.
  - **How obtained**: `Snapshot.State` on the `DescribeSnapshots` list response. `StateMessage` carries AWS's human-readable cause (e.g. KMS permission failure on an encrypted copy) and is used for S4/S5 text.

- **Signal**: `State == recoverable` or `State == recovering` — the Recycle Bin.
  - **State bucket**: Warning.
  - **How obtained**: `Snapshot.State` on the `DescribeSnapshots` list response. The
    snapshot was deleted into a Recycle Bin retention rule: it still holds the
    volume's data, nothing can be restored from it until it is recovered, and the
    rule deletes it for good when the period ends. It is not a failed snapshot and
    must not carry the failed one's advice to take a fresh copy and delete it.

- **Signal**: `Encrypted == false` (CIS EC2.1 — EBS snapshots should be encrypted at rest).
  - **State bucket**: Warning.
  - **How obtained**: `Snapshot.Encrypted` on the `DescribeSnapshots` list response.

- **Signal**: `State` is a value the SDK enum `SnapshotState` does not list
  - **State bucket**: Warning. The row is not shown clean; the value AWS sent is in the phrase
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal. Each runs on the type's bounded second pass, after the rows are on screen.

- **Signal**: source volume deleted — orphan snapshot. Cross-reference `ebs` and `ami`.
  - **State bucket**: Warning.
  - **How obtained**: `Snapshot.VolumeId` not present in the already-loaded `ebs` list, and no AMI of the already-loaded `ami` list created from the snapshot (`Image.BlockDeviceMappings[].Ebs.SnapshotId`, the relation the `ami` pivot reads). AWS (`DeleteSnapshot`): "You cannot delete a snapshot of the root device of an EBS volume used by a registered AMI. You must first deregister the AMI before you can delete the snapshot." An `ebs` or `ami` list not loaded in full leaves the snapshot not inspected; a snapshot made by `CopySnapshot`, whose `VolumeId` is the placeholder `vol-ffffffff`, is never judged.

- **Signal**: a lifecycle-policy snapshot older than 365 days — cost concern.
  - **State bucket**: Warning.
  - **How obtained**: the snapshot carries the `aws:dlm:lifecycle-policy-id` tag Amazon Data Lifecycle Manager puts on every snapshot it creates, `now() - Snapshot.StartTime > 365d`, and no AMI of the already-loaded `ami` list is created from it; an `ami` list not loaded in full leaves the snapshot not inspected. A snapshot with no lifecycle-policy tag is manual and never carries the signal; the description is free text and is not read. Encryption is judged on its own, so an unencrypted aged snapshot carries both findings.

- **Signal**: restorable by every AWS account (`DescribeSnapshots(RestorableByUserIds=[all])`), while the Region's block public access for snapshots (`GetSnapshotBlockPublicAccessState`) is not `block-all-sharing`. AWS (`AWS::EC2::SnapshotBlockPublicAccess`): under `block-all-sharing` "snapshots that are already publicly shared are treated as private and they are no longer publicly available", while their attributes still name the `all` group; `block-new-sharing` refuses new public shares and leaves existing ones public.
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type. The Region state is read once per Region and session, only when a listed snapshot is shared with everyone; a refused read leaves those snapshots not inspected.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: `DescribeSnapshotAttribute(createVolumePermission)` per snapshot (public-snapshot detection).

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `ebs-snap`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

Note: the Wave 1 signal `Encrypted == false` is a background-check-style concern but is Wave 1 (zero extra calls). They apply to rows that would otherwise be Healthy (`State == completed`). They turn a green row yellow (Warning) via S2, S4 carries the cause, and the Attention section carries `~` and the sentence.

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `State == pending` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `pending` |
| `State == error` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `error` |
| `State == recoverable` or `recovering` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `in recycle bin` |
| `Encrypted == false` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `unencrypted` |
| orphan: source volume deleted, no registered AMI created from it | 2 | Warning | `~` | S2, S3, S4, S5 | `orphan: source volume deleted` |
| lifecycle-policy snapshot > 365d, no registered AMI created from it | 2 | Warning | `~` | S2, S3, S4, S5 | `automated, <N>d old` |
| restorable by every AWS account (`DescribeSnapshots(RestorableByUserIds=[all])`), Region not `block-all-sharing` | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `shared with all AWS accounts` |
| `State` is a value the SDK enum `SnapshotState` does not list | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<state> (unrecognised)` |

(Summary-row figures like `420d` and `<StateMessage>` are placeholders the view fills from the SDK fields `StartTime` and `StateMessage` respectively; List text ≤ 40 chars. The Detail cell quotes the finding's Detail constant verbatim, however long it is.)

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes — every problem row carries a named cause in S4 (`error`, `orphan: source volume deleted`, `automated, <N>d old`, `unencrypted`, `shared with all AWS accounts`), so a red or yellow row never needs a keypress to triage; only the full `StateMessage` text and exact `StartTime` / `VolumeId` require opening detail.

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above):
  - `DescribeSnapshotAttribute(createVolumePermission)` per snapshot (public-snapshot detection).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings. No row-dot, no banner ornament, no `⚠ Background Check` header.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").

## 6. Citations

- a9s golden doc — `ebs-snap` appears in Per-type contract with related targets `ami, backup, ct-events, ebs, ec2, kms` — `docs/related-resources.md` § Per-type contract (row `ebs-snap`).
- a9s golden doc — Per-target reasoning lines for `ami`, `backup`, `ct-events`, `ebs`, `ec2`, `kms` — `docs/related-resources.md` § `ebs-snap`.
- a9s golden doc — `ct-events` is the universal pivot — `docs/related-resources.md` § Policy item 4.
- a9s golden doc — Wave 1 signals: `State` bucketing, `Encrypted==false` CIS EC2.1; Wave 2: orphan via `ebs` and `ami` cross-ref, lifecycle-policy snapshot over a year old — `docs/attention-signals.md § Signals § COMPUTE` row `ebs-snap`.
- a9s golden doc — the `ebs-snap` signals — `docs/attention-signals.md § Signals § COMPUTE` row `ebs-snap`; the deferred snapshot-lineage cost attribution — `docs/attention-signals.md § Not yet implemented`.
- a9s golden doc — read-only invariant — `docs/architecture.md` § "What is a9s?".
- AWS Go SDK v2 — `Snapshot.State` carries the `SnapshotState` enum with values `pending`, `completed`, `error`, `recoverable`, `recovering` — `AWS SDK Go v2 — ec2/types.Snapshot § State` and `ec2/types.SnapshotState`.
- AWS Go SDK v2 — `Snapshot.StateMessage` carries the AWS-generated error-diagnostic string for failed snapshot copies — `AWS SDK Go v2 — ec2/types.Snapshot § StateMessage`.
- AWS Go SDK v2 — `Snapshot.VolumeId` is the source-volume reference used for the `ebs` pivot and orphan check — `AWS SDK Go v2 — ec2/types.Snapshot § VolumeId`.
- AWS Go SDK v2 — `Snapshot.KmsKeyId` is the encryption-key reference used for the `kms` pivot — `AWS SDK Go v2 — ec2/types.Snapshot § KmsKeyId`.
- AWS Go SDK v2 — `Snapshot.StartTime` is the age anchor for the >365d cost signal — `AWS SDK Go v2 — ec2/types.Snapshot § StartTime`.
- AWS Go SDK v2 — `Snapshot.Encrypted` is a bool on the list response — `AWS SDK Go v2 — ec2/types.Snapshot § Encrypted`.
- AWS Go SDK v2 — `Snapshot.Tags` carries `aws:dlm:lifecycle-policy-id` on a snapshot Data Lifecycle Manager created — `AWS SDK Go v2 — ec2/types.Snapshot § Tags`.
- AWS Go SDK v2 — `Image.BlockDeviceMappings[].Ebs.SnapshotId` names the snapshots a registered AMI is created from — `AWS SDK Go v2 — ec2/types.EbsBlockDevice § SnapshotId`.
- AWS Go SDK v2 — `Snapshot.Progress` is available on the list response for S4 detail during `pending` — `AWS SDK Go v2 — ec2/types.Snapshot § Progress`.
- a9s-devops consultation — discovery mechanism for `backup` target — `a9s-devops (2026-04-20): possible=yes, worth=yes. Golden doc is silent on which path a9s uses; AWS Backup-created snapshots carry a Description beginning "Created by AWS Backup ..." and an aws:backup:source-resource tag, and backup:ListRecoveryPointsByResource(ResourceArn=<snapshot-arn>) is the authoritative API. Tag-scan on already-loaded data is preferred (zero extra calls).`
- a9s-devops consultation — discovery mechanism for `ec2` target — `a9s-devops (2026-04-20): possible=yes, worth=yes. Golden doc is silent; Snapshot has no direct EC2 field. Reverse path via ebs (Volume.SnapshotId → Volume.Attachments[].InstanceId) is preferred over ami → ec2 for the restore workflow — it is cheaper and more accurate.`
- a9s-devops consultation — count-shown policy — `a9s-devops (2026-04-20): possible=yes, worth=no as a per-resource override. docs/related-resources.md § ebs-snap does not specify per-target count semantics; leaving as "unknown" until the WHAT doc adds a count column or a9s sets a project-wide rule. No value in guessing per-resource.`
- UX rewrite — S4 `error: <StateMessage>` vs bare `error` — `user default (2026-04-20): pair the state keyword with StateMessage so a red row is triageable without opening detail; matches the skill's "state keywords are not explanations" rule.`

<!-- BEGIN GENERATED: header -->
ebs-snap — COMPUTE. Status key: `state` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| ebs-snap.state.pending | pending | warn | wave1 | The snapshot is still being written and cannot be used to restore a volume or copied to another region yet. Wait for it to complete before relying on it as the recovery point for anything. |
| ebs-snap.state.error | error | broken | wave1 | This snapshot failed and holds no usable copy of the volume, so any recovery plan naming it has a hole in it. Take a fresh snapshot of the source volume and delete this one. |
| ebs-snap.state.unrecognised | <state> (unrecognised) | warn | wave1 | EC2 reports a snapshot state a9s does not recognise, so a9s cannot tell whether a volume can be restored from it. Check the snapshot in the AWS console before relying on it. |
| ebs-snap.state.recycle-bin | in recycle bin | warn | wave1 | This snapshot was deleted and is being held in the Recycle Bin, so nothing can be restored from it until it is recovered, and a retention rule will remove it for good when the period ends. Recover it from the Recycle Bin if the recovery point is still wanted. |
| ebs-snap.encryption.disabled | unencrypted | warn | wave1 | The snapshot's contents are stored unencrypted, and any volume restored from it starts unencrypted too. Copy it with a KMS key, restore from the copy, then delete this one. |
| ebs-snap.aged-automated | automated, <N>d old | warn | wave2 | A Data Lifecycle Manager policy took this snapshot more than a year ago and it is still kept, so its data is billed every month; the age is in the status. Shorten that policy's retention, or delete the snapshot if no restore needs it. |
| ebs-snap.orphan | orphan: source volume deleted | warn | wave2 | The volume this snapshot came from no longer exists and no registered AMI is created from it, so nothing is refreshing it and it will never get any newer. Keep it deliberately as an archive with an owner, or delete it — either way its stored data is billed every month. |
| ebs-snap.public | shared with all AWS accounts | broken | wave2 | This snapshot is shared with every AWS account, so anyone can restore a volume from it and read whatever the source disk held. Stop sharing the snapshot with the `all` group. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| ami | AMIs | yes |
| ebs | EBS Volume | yes |
| ec2 | EC2 Instance | yes |
| kms | KMS Key | no |
| backup | Backup | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
