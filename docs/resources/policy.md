---
shortName: policy
name: IAM Policies
awsApiRef: https://docs.aws.amazon.com/IAM/latest/APIReference/API_Policy.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# policy — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `policy`
- **Display name**: IAM Policies
- **AWS API reference**: <https://docs.aws.amazon.com/IAM/latest/APIReference/API_Policy.html>
- **List API**: `ListPolicies` (returns `Policy[]` with `Arn`, `PolicyName`, `AttachmentCount`, `DefaultVersionId`, `IsAttachable`, `Path`, `PermissionsBoundaryUsageCount`, `PolicyId`, `CreateDate`, `UpdateDate` — note: `Document` is NOT on the list response; it requires `GetPolicyVersion`).
- **Describe API (if any)**: `GetPolicyVersion` (Wave 2; fetches the policy `Document` for the `DefaultVersionId` so the JSON can be scanned for wildcard-admin statements). `ListPolicies` does not return `Description` or `Tags` (`ListOmits`); the detail takes those two members from `GetPolicy`, read on every open, and shows the document of the default version that answer names, labelled with it: the row's `DefaultVersionId` is the one current when the list was read. A version's document never changes, so it is read once per session, keyed by policy and version, and the role, user and group verdicts read the same entry for the version `GetPolicy` last named.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `ct-events`, `iam-group`, `iam-user`, `role`.

### `iam-group`

- **Why related**: Groups with this policy attached. Daily blast-radius question — when a policy is suspicious or being retired, the operator needs the list of groups carrying it. (docs/related-resources.md §`policy`: "Groups with this policy attached.")
- **How discovered**: Call `ListEntitiesForPolicy(PolicyArn, EntityFilter=Group)` — AWS returns `PolicyGroups[].GroupName/GroupId` directly. — a9s-devops: the `Policy` shape on the list response has no attached-entity list (only `AttachmentCount`, a count, not a list), so either we call `ListEntitiesForPolicy` per policy detail-open (one call, bounded, clearly worth it for the blast-radius pivot) or we fan out through every group's `AttachedPolicies` from the other direction (N calls across the group list). `ListEntitiesForPolicy` is the canonical answer.
- **Count shown**: yes.

### `iam-user`

- **Why related**: Users with this policy attached directly (not via group). Direct user-attachments are a common cleanup target during least-privilege reviews. (docs/related-resources.md §`policy`: "Users with this policy attached.")
- **How discovered**: Call `ListEntitiesForPolicy(PolicyArn, EntityFilter=User)` — AWS returns `PolicyUsers[].UserName/UserId`. Shares a single `ListEntitiesForPolicy` call with `iam-group` and `role` when `EntityFilter` is omitted (all three entity types returned together). — a9s-devops: one API call answers all three pivots at once; call shape is account-wide per-policy, not N+1 across entities.
- **Count shown**: yes.

### `role`

- **Why related**: Roles with this policy attached. For an incident where a policy grants too much, the operator needs every role trusting it. (docs/related-resources.md §`policy`: "Roles with this policy attached.")
- **How discovered**: Call `ListEntitiesForPolicy(PolicyArn, EntityFilter=Role)` — AWS returns `PolicyRoles[].RoleName/RoleId`. Shares the single `ListEntitiesForPolicy` call noted above.
- **Count shown**: yes.

### `ct-events`

- **Why related**: Audit trail for policy version / attach events — `CreatePolicyVersion`, `SetDefaultPolicyVersion`, `AttachUserPolicy`, `AttachRolePolicy`, `AttachGroupPolicy`, `DeletePolicy`. Universal audit pivot, especially sharp on IAM where every change is a security event. (docs/related-resources.md §`policy`: "Audit trail for policy version / attach events.")
- **How discovered**: CloudTrail `LookupEvents` filtered by `ResourceName == <policy ARN>` or `ResourceType == AWS::IAM::Policy`. Same pattern as every other type — universal pivot.
- **Count shown**: unknown — universal pivot; count semantics vary by time window, not surfaced here.

> `ct-events` is the **universal pivot — applies to every registered type**; see docs/related-resources.md §Policy.

## 3. Attention / Issues Algorithm

**Source API**: [GetPolicyVersion](https://docs.aws.amazon.com/IAM/latest/APIReference/API_GetPolicyVersion.html)

Transcribed from `docs/attention-signals.md § Signals § SECURITY & IAM` row `policy`.

### 3.1 Wave 1 — zero extra API calls

- **Signal**: `AttachmentCount==0` AND `PermissionsBoundaryUsageCount==0` AND not AWS-managed → Warning (orphan — customer-managed policy attached to nothing and bounding nobody, dead weight during IAM cleanup). A policy used only as a permissions boundary is in use: `AttachmentCount` counts attachments, `PermissionsBoundaryUsageCount` the principals it bounds.
  - **State bucket**: Warning.
  - **How obtained**: the `AttachmentCount` and `PermissionsBoundaryUsageCount` fields on the `ListPolicies` response. "Not AWS-managed" is derived from the `Arn` — AWS-managed policies live under `arn:aws:iam::aws:policy/...` (the literal account id `aws`); customer-managed policies live under `arn:aws:iam::<account-id>:policy/...`. Orphan detection runs only on the customer-managed subset.

### 3.2 Wave 2 — bounded extra API calls

- **Signal**: Policy document (default version) contains an `"Effect":"Allow","Action":"*","Resource":"*"` statement → Broken (wildcard admin — the policy is effectively administrator access, regardless of name).
  - **Explicit Deny**: an unconditional Deny that takes any action away (a Deny `Action`, or a Deny `NotAction` that does not except `*`) leaves less than every action, so the policy is not admin; its escalation combos are then read as below.
  - **State bucket**: Broken.
  - **API call**: `GetPolicyVersion(PolicyArn, VersionId=<DefaultVersionId>)` — one call per policy. The `Document` field is URL-encoded JSON per SDK docs — decode, parse, then scan the `Statement[]` array for any entry with `Effect==Allow`, `Action` containing `*`, and `Resource` containing `*` (accounting for the field being either a string or a list). An answer without the default version id or the document marks the row not inspected, naming the call and the missing field. The document is read through the session's policy document cache, the same read the role, user and group lists judge it from, so the policy row and the principals that hold it cannot disagree.
  - **Cost shape**: per-resource.

- **Signal**: Document grants a known privilege-escalation action combination (and is not already reported as admin).
  - **Explicit Deny**: an action an unconditional Deny covers is not granted on the resources it covers; a Deny with `NotAction` covers every action no listed entry overlaps.
  - **Resource scope**: an action is granted on the resources its Allow statements name (every resource but its `NotResource` ones), less what the unconditional Denies cover together, so a Deny on some resources leaves the action on the others. A grant whose reach depends on a policy variable (`${aws:username}`) and meets a Deny it may or may not fall inside is not inspected, never reported escalating or clean. A conditioned Deny removes nothing; an Allow's conditions are not read.
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: IAM Access Advisor unused-permission analysis.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `policy`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `AttachmentCount == 0` and `PermissionsBoundaryUsageCount == 0` on a customer-managed policy | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `unattached, no roles/users/groups use it` |
| Document has `Allow *:* on *` | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `admin star (allows * on *)` |
| Document grants a known privilege-escalation action combination (and is not already reported as admin) | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `allows privilege escalation` |

Rules for filling list and detail text:

- Banned words (internal jargon must never appear here): `Wave 1`, `Wave 2`, `Wave 3`, `finding`, `enrichment`, `probe`, `truncated`, `lower bound`, `bucket`, `severity`.
- A bare state keyword in the List text column is not acceptable. Pair it with the cause, or put the cause in the adjacent description column. Tests will assert the cause is present.
- For signals that legitimately have no operator-actionable cause, you may omit the row from this table entirely; §3 still describes it.
- Keep the List text short enough to fit: ≤ 40 chars. The Detail cell quotes the finding's Detail constant verbatim, however long it is.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes — an orphan policy shows a yellow row reading `unattached, no roles/users/groups use it`, and a wildcard-admin policy shows a red row reading `admin star (allows * on *)`, which the menu count takes; both problems are legible without opening detail, so triage happens on the list page. Operators drill into detail only to see the actual affected users/groups/roles in the related panel.

## 5. Out of Scope

- All §3.3 Wave 3 signals (IAM Access Advisor unused-permission analysis).
- Inline policies on users/groups/roles — this resource type is **managed policies only**. Inline policies are attributes of their parent entity, not standalone `policy` rows; they surface (if at all) on the parent entity's detail view. — a9s-devops: not worth it as a top-level row because inline policies have no standalone ARN, can't be listed account-wide in one call, and their blast radius is already constrained to the single parent entity.
- Public-accessibility / cross-account-usable-policy checks (e.g. policies granting access to `"Principal":"*"` in trust docs) — those live on `role` trust policies, not on managed-policy documents. — a9s-devops: managed policies do not have trust policies; only roles do.
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").

## 6. Citations

- `policy` is a registered a9s resource type — `docs/related-resources.md` § Per-type contract row `policy`.
- Expected related targets `ct-events`, `iam-group`, `iam-user`, `role` — `docs/related-resources.md` § `policy` (line "`policy` | [API_Policy] | `ct-events`, `iam-group`, `iam-user`, `role`").
- Reasoning for each target pivot — `docs/related-resources.md` § `policy`.
- Wave 1 signal `AttachmentCount==0 AND PermissionsBoundaryUsageCount==0 AND not AWS-managed → Warning (orphan)` — `docs/attention-signals.md § Signals § SECURITY & IAM` row `policy`.
- Wave 2 signal `GetPolicyVersion` document contains `"Effect":"Allow","Action":"*","Resource":"*" → Broken (wildcard admin)` — `docs/attention-signals.md § Signals § SECURITY & IAM` row `policy`.
- Wave 3 IAM Access Advisor unused-permission analysis — `docs/attention-signals.md § Not yet implemented`.
- Read-only invariant (§5) — `docs/architecture.md` § "What is a9s?".
- AWS SDK Go v2 — `Policy` shape fields `Arn`, `AttachmentCount`, `DefaultVersionId`, `IsAttachable`, `PolicyName`, `PolicyId`, `PermissionsBoundaryUsageCount`, `CreateDate`, `UpdateDate` — `AWS SDK Go v2 — service/iam/types.Policy`.
- AWS SDK Go v2 — `PolicyVersion.Document` is URL-encoded JSON (must be decoded before parsing) — `AWS SDK Go v2 — service/iam/types.PolicyVersion § Document`.
- AWS-managed ARN prefix `arn:aws:iam::aws:policy/` distinguishes AWS-managed from customer-managed — `AWS SDK Go v2 — service/iam/types.Policy § Arn` (value shape documented on the linked [ARNs] reference); also matches `ListPolicies` `Scope` parameter semantics (`AWS` vs `Local`).
- Discovery of attached entities via `ListEntitiesForPolicy` (single call returns `PolicyGroups`, `PolicyUsers`, `PolicyRoles`) — `a9s-devops (2026-04-20): possible=yes, worth=yes. The Policy list response only carries AttachmentCount (a count, not a list); blast-radius is the canonical IAM-review question when opening a policy, so one bounded call per detail-open is clearly worth it.`
- Counts shown for `iam-group`, `iam-user`, `role` pivots — `a9s-devops (2026-04-20): possible=yes, worth=yes. "How many users/groups/roles does this policy touch?" is the first question during a least-privilege review; the ListEntitiesForPolicy response already contains the lists so deriving counts is free.`
- Inline policies excluded from `policy` resource type (§5) — `a9s-devops (2026-04-20): possible=no as a standalone row (no standalone ARN, no account-wide list), worth=no at top level (blast radius already constrained to single parent entity). Surface on parent entity detail only.`
- Managed policies have no trust-policy wildcard check (§5) — `a9s-devops (2026-04-20): possible=no — managed policies do not have trust policies; AssumeRole-wildcard checks live on role resource type, not here.`

<!-- BEGIN GENERATED: header -->
policy — SECURITY & IAM. Status key: `risk` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| iam-policy.orphan-unattached | unattached, no roles/users/groups use it | warn | wave1 | The policy is attached to nothing, so it grants nobody anything today — but it stays available to attach, and a permissive orphan is an easy mistake to make later. Delete it, or record why it is kept. |
| iam-policy.admin-star | admin star (allows \* on \*) | broken | wave2 | This policy allows every action on every resource, so anyone holding it is an account administrator. Replace the "*" action and resource with the specific ones its holders need. |
| policy.privilege-escalation | allows privilege escalation | broken | wave2 | This policy grants a combination of actions that lets its holder grant itself full administrator, even though no single action looks privileged. Remove the escalation actions, or scope them to resources that cannot be used to escalate. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| role | IAM Roles | yes |
| iam-user | IAM Users | yes |
| iam-group | IAM Groups | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
