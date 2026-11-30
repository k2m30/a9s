---
shortName: iam-user
name: IAM Users
awsApiRef: https://docs.aws.amazon.com/IAM/latest/APIReference/API_User.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# iam-user — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `iam-user`
- **Display name**: IAM Users
- **AWS API reference**: <https://docs.aws.amazon.com/IAM/latest/APIReference/API_User.html>
- **List API**: `ListUsers` (global; IAM is region-less — one call covers the account). `ListUsers` does not return `PermissionsBoundary` or `Tags` (`ListOmits`); the detail takes those two members from `GetUser`, read once per session.
- **Describe API (if any)**: `ListAccessKeys` + `GetAccessKeyLastUsed` (per key) + `ListMFADevices` + `GetLoginProfile`, all per user. Wave 3 alternative is the account-wide `GenerateCredentialReport` + `GetCredentialReport`, which is OUT OF SCOPE (§3.3).

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `iam-group`, `policy`, `ct-events`.

### `iam-group`

- **Why related**: "Groups the user belongs to." Permissions for a user are typically inherited from group memberships — operator triaging "what can this user do?" needs the group list first.
- **How discovered**: call `ListGroupsForUser(UserName)` — returns `Groups[]`, each with `GroupName` that resolves into the `iam-group` list. SDK field: `ListGroupsForUserInput.UserName` → `ListGroupsForUserOutput.Groups[].GroupName`.
- **Count shown**: yes.

### `policy`

- **Why related**: "Attached managed policies." Direct user-attached managed policies are a second source of permissions (and an anti-pattern worth surfacing — best practice is to attach via group).
- **How discovered**: call `ListAttachedUserPolicies(UserName)` — returns `AttachedPolicies[]` with `PolicyArn` / `PolicyName` that resolves into the `policy` list. SDK field: `ListAttachedUserPoliciesInput.UserName` → `ListAttachedUserPoliciesOutput.AttachedPolicies[]`.
- **Count shown**: yes.

### `ct-events`

- **Why related**: Universal pivot — "Audit trail for user actions and credential changes." Answers "what has this user been doing?" — the single most common question when a user looks dormant, has an old key, or is suspected of credential compromise.
- **How discovered**: `LookupEvents` with attribute `Username == <user.UserName>` (the iam-user short-name is the bare user name, not the ARN — see `docs/testing-detail-view-coverage.md` §35 and `docs/design/resource-to-cloudtrail.md` §98), kept to the events whose `userIdentity.type` is `IAMUser`: the lookup also returns the calls of an assumed-role session named like the user ([userIdentity](https://docs.aws.amazon.com/awscloudtrail/latest/userguide/cloudtrail-event-reference-user-identity.html)).
- **Count shown**: yes.
- Universal pivot — applies to every registered type; see `docs/related-resources.md` §Policy.

## 3. Attention / Issues Algorithm

**Source API**: [ListUsers](https://docs.aws.amazon.com/IAM/latest/APIReference/API_ListUsers.html)

Transcribed from `docs/attention-signals.md § Signals § SECURITY & IAM` row `iam-user`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal.

- **Signal**: `PasswordLastUsed` absent AND `CreateDate` >90d → dormant console user.
  - **State bucket**: Warning.
  - **How obtained**: `ListUsers` response — `User.PasswordLastUsed` (nullable `*time.Time`) and `User.CreateDate` (`*time.Time`). Both are on the `ListUsers` output shape, but whether the user has a console password at all is only knowable from `GetLoginProfile`, so the finding itself is emitted in Wave 2 alongside the other console signals.

- **Signal**: Access key with `Status==Active` AND `AccessKeyLastUsed.LastUsedDate` >90d → stale active key.
  - **State bucket**: Warning.
  - **API call**: `ListAccessKeys(UserName)` — one per user; then `GetAccessKeyLastUsed(AccessKeyId)` — one per discovered key (AWS users are capped at 2 access keys, so this is ≤2 calls per user).
  - **Cost shape**: per-resource.

- **Signal**: Access key with `Status==Active` AND `AccessKeyLastUsed.LastUsedDate` is null (never used) AND `AccessKeyMetadata.CreateDate` >90d → never-used old key.
  - **State bucket**: Warning.
  - **API call**: same pair as above — `ListAccessKeys(UserName)` + `GetAccessKeyLastUsed(AccessKeyId)`.
  - **Cost shape**: per-resource.

- **Signal**: Two Active access keys.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: the policies that apply to the user, read together as IAM reads them, allow every action on every resource, and its permissions boundary, when it has one, does too. The policies are its own attached (AWS-managed or customer-managed) and inline policies and the attached and inline policies of every group it is in; their statements are joined into one document, so an unconditional Deny in any of them leaves less than every action. The document decides, not the policy's name: `AdministratorAccess` counts because its document is `Allow * on *`; `PowerUserAccess` does not, because its document withholds IAM, Organizations and Account.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type: `GetUser` (whose answer carries the permissions boundary), `ListAttachedUserPolicies`, `ListUserPolicies`, `ListGroupsForUser`, and per group `ListAttachedGroupPolicies` and `ListGroupPolicies`, read once per session for the group and all its members; then each document and the boundary's through the session's policy document cache (`GetPolicy` + `GetPolicyVersion` once per managed policy, `GetUserPolicy` / `GetGroupPolicy` once per inline policy). A list, a document or a boundary that cannot be read marks the user not inspected with the refused call, and raises neither this signal nor the one below. MFA, console use, access keys and policy posture are separate signals over shared reads (one `GetLoginProfile` for MFA and console use), so a refused read leaves only the verdicts it decides open: a refused policy read does not hold a resolved no-MFA or old-key finding. The Risk column names the first verdict in its order (MFA, console use, access keys, policies) once every verdict before it is decided, and reads blank while one before it is open; it marks nothing, and the detail check of a user past the inspection cap reads it again. The Group row names the group a policy is held through.

- **Signal**: the policies that apply to the user, read together as above, grant a known privilege-escalation action combination, the boundary allows every action of it too, and the user is not an administrator. A combination split across the user's own policy and a group's counts.
  - **Resource scope**: an action is granted on the resources its Allow statements name (every resource but its `NotResource` ones), less what the unconditional Denies cover together, so a Deny on some resources leaves the action on the others; a permissions boundary allows it only where its own resources meet the grant's, and the Denies are taken from what both allow. A grant whose reach depends on a policy variable (`${aws:username}`) and meets a Deny or a boundary it may or may not fall inside is not inspected, never reported escalating or clean. A conditioned Deny removes nothing; an Allow's conditions are not read.
  - **State bucket**: Broken.
  - **How obtained**: the same Wave 2 reads as the administrator signal.

- **Signal**: `GetLoginProfile(UserName)` returns a profile (console login enabled) AND `ListMFADevices(UserName)` returns `MFADevices==[]` → console login without MFA.
  - **State bucket**: Broken.
  - **API call**: `GetLoginProfile(UserName)` — one per user; `ListMFADevices(UserName)` — one per user. Two calls per user total (short-circuit: skip `ListMFADevices` if `GetLoginProfile` throws `NoSuchEntity`). A `GetLoginProfile` that fails marks the user not inspected; its MFA devices, access keys and policies are still read, and their findings still raised.
  - **Cost shape**: per-resource.

- **Signal**: an access key created more than 90 days ago.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: Credential report (`GenerateCredentialReport` + `GetCredentialReport`) — async/polling, provides all of the above in one account-wide pull when cached. Excluded because the async polling flow does not fit the synchronous per-resource enrichment model; the per-user Wave 2 calls above deliver equivalent signal within a9s's request model.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `iam-user`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| Console password present, `PasswordLastUsed` null AND `CreateDate` >90d | 2 | Warning | `~` | S2, S3, S4, S5 | `console password never used` |
| Console password present AND `PasswordLastUsed` >90d ago | 2 | Warning | `~` | S2, S3, S4, S5 | `console sign-in unused for <N day(s)>` |
| Active key unused >90d, or never used and itself >90d old | 2 | Warning | `~` | S2, S3, S4, S5 | `access key unused` |
| Two Active access keys | 2 | Warning | `~` | S2, S3, S4, S5 | `two active access keys` |
| the user's policies together, its own and its groups', within its boundary, allow every action on every resource (`PowerUserAccess` excluded — it withholds IAM, Organizations and Account) | 2 | Warning | `~` | S2, S3, S4, S5 | `has an administrator policy` |
| the user's policies together, its own and its groups', within its boundary, grant a known privilege-escalation action combination | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `policy allows privilege escalation` |
| Console login without MFA | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `console user without MFA` |
| an access key created more than 90 days ago | 2 | Warning | `~` | S2, S3, S4, S5 | `access key past rotation` |

Rules applied:

- All cause text avoids banned jargon (`Wave 1`, `Wave 2`, `finding`, `enrichment`, etc.).
- No bare state keyword stands alone — every S4 value pairs the state with an operator-readable cause and (where relevant) an age.
- Wave 1 Healthy users (active console user OR user created <90d ago) produce no §4 row — green, blank Status, no glyph. Silence is the UX.
- The "console login without MFA" finding is classed Broken even though the user's row raises nothing in Wave 1 — the security risk is critical enough to bump S1. It colours the row red and carries `!` in the Attention section.
- Stale/never-used key findings are `~` informational — they're hygiene prompts, not incidents, and shouldn't inflate the menu issues count.

## 4.1 UX review

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes — every row carries a cause in the Status column: never-signed-in rows say `console password never used`, console-without-MFA rows go red reading `console user without MFA`, and stale-key rows say `access key unused`. The operator can triage the whole list (delete dormant users, fix MFA on the flagged users, rotate the aging keys) without opening a single detail view.

## 5. Out of Scope

- All §3.3 Wave 3 signals (credential report polling flow).
- `iam-user` → `kms` related panel — `docs/related-resources.md` § Explicitly excluded.
- `iam-user` → `role` related panel — `docs/related-resources.md` § Explicitly excluded.
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").

## 6. Citations

- Related targets `iam-group`, `policy`, `ct-events` — `docs/related-resources.md` § Per-type contract, row `iam-user`, and `docs/related-resources.md` § `iam-user`.
- `iam-group` discovery via `ListGroupsForUser(UserName)` — `AWS SDK Go v2 — iam.ListGroupsForUserInput § UserName` (required field); output `Groups[].GroupName` keys into `iam-group` list.
- `policy` discovery via `ListAttachedUserPolicies(UserName)` — `AWS SDK Go v2 — iam.ListAttachedUserPoliciesInput § UserName` (required field); output `AttachedPolicies[].PolicyArn`.
- `ct-events` discovery by `Username` attribute — `docs/related-resources.md` §`ct-events` ("`userIdentity.userName` (Type=IAMUser)"); `docs/testing-detail-view-coverage.md` §§35, 93 (short-name is the bare user name).
- Wave 1 `PasswordLastUsed` / `CreateDate` signal — `docs/attention-signals.md § Signals § SECURITY & IAM` row `iam-user`; `AWS SDK Go v2 — iam/types.User § PasswordLastUsed` and `§ CreateDate` (both on `ListUsers` response).
- Wave 2 access-key age signals — `docs/attention-signals.md § Signals § SECURITY & IAM` row `iam-user`; `AWS SDK Go v2 — iam/types.AccessKeyMetadata § Status, CreateDate` and `iam/types.AccessKeyLastUsed § LastUsedDate`.
- Wave 2 console-without-MFA signal — `docs/attention-signals.md § Signals § SECURITY & IAM` row `iam-user`; `AWS SDK Go v2 — iam/types.MFADevice § SerialNumber, EnableDate` (per `ListMFADevices`); `GetLoginProfile` presence indicates console access.
- Wave 3 credential report — `docs/attention-signals.md § Not yet implemented`; OUT OF SCOPE per template rule.
- Severity assignment `!` vs `~` for Wave 2 findings — persona decision: MFA-missing is a security incident (Broken + `!` drives S1 count); stale/never-used keys are hygiene (`~` annotation, no S1 bump). Grounded in skill surface rules (§S1, §S3) and CIS IAM benchmarks' treatment of MFA as mandatory.
- Read-only invariant — `docs/architecture.md` § "What is a9s?".
- `iam-user` NOT-related pairs (`kms`, `role`) — `docs/related-resources.md` § Explicitly excluded.

<!-- BEGIN GENERATED: header -->
iam-user — SECURITY & IAM. Status key: `risk` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| iam-user.no-mfa | console user without MFA | broken | wave2 | This user signs in to the console with a password alone, so a leaked or guessed password is a full takeover. Register an MFA device for the user, or remove the console password if the user only needs programmatic access. |
| iam-user.old-key | access key past rotation | warn | wave2 | This access key has been valid for more than 90 days, so a copy taken at any point since it was created still works. Create a replacement key, move callers onto it, then deactivate and delete the old one. |
| iam-user.admin-attached | has an administrator policy | warn | wave2 | A policy that applies to this principal allows every action on every resource, so anything it can be used for it can be used for everything. Replace that policy with a scoped policy covering only the actions this principal needs. |
| iam-user.privilege-escalation | policy allows privilege escalation | broken | wave2 | The policies that apply to this user, its own and its groups', read together within its permissions boundary, grant a combination of actions that lets the user grant itself full administrator. Replace an AWS-managed policy among them with a narrower one, and remove the escalation actions from the policies the account owns, or scope them to resources that cannot be used to escalate. |
| iam-user.console-never-used | console password never used | warn | wave2 | This user has a console password that has never been used since the account was created, so it is an unguarded sign-in path nobody is watching. Delete the login profile and leave the user with programmatic access only. |
| iam-user.console-dormant | console sign-in unused for <N day(s)> | warn | wave2 | Nobody has signed in to this console login for over 90 days. Confirm the person still needs it and delete the login profile if they do not. |
| iam-user.access-key-unused | access key unused | warn | wave2 | This access key is active but has not signed a request in over 90 days, so it is a live credential with no owner watching it. Deactivate the key, confirm nothing breaks, then delete it. |
| iam-user.two-active-keys | two active access keys | warn | wave2 | This user has both of its access-key slots active at once, which doubles the exposure and means a rotation cannot be completed. Deactivate and delete the key that is no longer in use. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| iam-group | IAM Groups | yes |
| policy | IAM Policies | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
