---
shortName: ses
name: SES Identities
awsApiRef: https://docs.aws.amazon.com/ses/latest/APIReference-V2/API_IdentityInfo.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# ses — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `ses`
- **Display name**: SES Identities
- **AWS API reference**: <https://docs.aws.amazon.com/ses/latest/APIReference-V2/API_IdentityInfo.html>
- **List API**: `ListEmailIdentities` (SESv2) — returns `IdentityInfo[]` with `IdentityName`, `IdentityType`, `SendingEnabled`, `VerificationStatus`.
- **Describe API (if any)**: `GetAccount` (SESv2, account-wide, one call — used for Wave 2 enforcement/quota signals). Per-identity enrichment (DKIM drift, etc.) is Wave 3 and not used.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `ct-events`, `eb-rule`, `lambda`, `r53`, `s3`, `sns`.

### `eb-rule`

- **Why related**: EventBridge rules that receive SES event-destination deliveries (bounce/complaint/delivery streams routed through EventBridge).
- **How discovered**: call `sesv2:GetEmailIdentity` for the selected identity → read `ConfigurationSetName` → call `sesv2:GetConfigurationSetEventDestinations` → for each destination with `EventBridgeDestination`, extract the bus name from `EventBusArn` (last path segment after `/`). Scan the `eb-rule` cache for rules whose `EventBusName` matches — those are the rules that can fire on SES events delivered to that bus. Returns rule IDs (not bus ARNs) to match the `eb-rule` resource type's ID format.
- **Count shown**: yes.

### `lambda`

- **Why related**: Lambda functions invoked by SES **inbound** receipt rules (`LambdaAction`) — the receiver-side workflow for inbound mail. SES v1 feature; a9s wires a dedicated SES v1 SDK client to surface this pivot.
- **How discovered**: ses:DescribeActiveReceiptRuleSet → LambdaAction.FunctionArn of the enabled rules; a rule with `Enabled` false or unset processes no mail ([API_ReceiptRule](https://docs.aws.amazon.com/ses/latest/APIReference/API_ReceiptRule.html)). Function names extracted from ARNs to match the lambda cache's IDs.
- **Count shown**: yes.

### `r53`

- **Why related**: the DNS hosted zone that owns this identity's domain — operator needs it to fix a `FAILED` verification (MX/TXT/DKIM records live in the zone).
- **How discovered**: cross-reference the already-loaded `r53` list for the public hosted zone the identity's domain is written in — the innermost public zone whose name is the domain or a parent of it at a label boundary. For `IdentityType==EMAIL_ADDRESS`, the domain is the part after `@`. A parent zone that delegates the subdomain to a zone of its own is not where its records live, and a private zone is not the DNS the identity is verified in.
- **Count shown**: yes.

### `s3`

- **Why related**: S3 buckets where SES **inbound** receipt rules deposit received mail (`S3Action`). SES v1 feature; a9s wires the SES v1 SDK client to surface this pivot.
- **How discovered**: ses:DescribeActiveReceiptRuleSet → S3Action.BucketName of the enabled rules ([API_ReceiptRule](https://docs.aws.amazon.com/ses/latest/APIReference/API_ReceiptRule.html)).
- **Count shown**: yes.

### `sns`

- **Why related**: SNS topics that receive SES event-destination notifications (bounce/complaint/delivery feedback).
- **How discovered**: sesv2:GetEmailIdentity → ConfigurationSetName → sesv2:GetConfigurationSetEventDestinations → SnsDestination.TopicArn of the enabled destinations ([API_EventDestination](https://docs.aws.amazon.com/ses/latest/APIReference-V2/API_EventDestination.html)).
- **Count shown**: yes.

### `ct-events`

- **Why related**: universal pivot — applies to every registered type; see docs/related-resources.md §Policy. Lets the operator audit "who changed this identity and when" during an incident.
- **How discovered**: `cloudtrail:LookupEvents` filtered by the identity's resource ARN / name.
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [GetAccount (SESv2)](https://docs.aws.amazon.com/ses/latest/APIReference-V2/API_GetAccount.html)

Transcribed from `docs/attention-signals.md § Signals § MESSAGING` row `ses`.

### 3.1 Wave 1 — zero extra API calls

- **Signal**: `VerificationStatus==PENDING`.
  - **State bucket**: Warning.
  - **How obtained**: `IdentityInfo.VerificationStatus` on the list response.

- **Signal**: `VerificationStatus==FAILED`.
  - **State bucket**: Broken.
  - **How obtained**: `IdentityInfo.VerificationStatus` on the list response.

- **Signal**: `VerificationStatus==TEMPORARY_FAILURE`.
  - **State bucket**: Broken.
  - **How obtained**: `IdentityInfo.VerificationStatus` on the list response.

- **Signal**: `VerificationStatus==NOT_STARTED`.
  - **State bucket**: Broken.
  - **How obtained**: `IdentityInfo.VerificationStatus` on the list response.

- **Signal**: `SendingEnabled==false`.
  - **State bucket**: Warning.
  - **How obtained**: `IdentityInfo.SendingEnabled` on the list response. If combined with a non-`SUCCESS` verification status, the more severe bucket (Broken) wins.

- **Signal**: `VerificationStatus` outside `VerificationStatus.Values()`.
  - **State bucket**: Warning. The row shows the value AWS reported.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

- **Signal**: `EnforcementStatus==PROBATION`.
  - **State bucket**: Broken.
  - **API call**: `sesv2:GetAccount` — one account-wide call.
  - **Cost shape**: account-wide.

- **Signal**: `EnforcementStatus==SHUTDOWN`.
  - **State bucket**: Broken.
  - **API call**: `sesv2:GetAccount` — one account-wide call.
  - **Cost shape**: account-wide.

- **Signal**: `SendQuota.SentLast24Hours > 0.8 × SendQuota.Max24HourSend`.
  - **State bucket**: Warning.
  - **API call**: `sesv2:GetAccount` — one account-wide call (same call as above; no extra cost).
  - **Cost shape**: account-wide.

- **Signal**: a domain identity not signing its outbound mail.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: Per-identity DKIM drift.
- OUT OF SCOPE: Reputation dashboard (`BounceRate`/`ComplaintRate`) via CloudWatch.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `ses`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `VerificationStatus==PENDING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `pending verification` |
| `VerificationStatus==FAILED` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `verification failed` |
| `VerificationStatus==TEMPORARY_FAILURE` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `verify: temp failure` |
| `VerificationStatus==NOT_STARTED` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `verification not started` |
| `SendingEnabled==false` (on verified identity) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `sending disabled` |
| `EnforcementStatus==PROBATION` | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `account under review (probation)` |
| `EnforcementStatus==SHUTDOWN` | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `sending paused by AWS (shutdown)` |
| `SentLast24Hours > 0.8 × Max24HourSend` | 2 | Warning | `~` | S2, S3, S4, S5 | `quota 80%+ used` |
| a domain identity not signing its outbound mail | 2 | Warning | `~` | S2, S3, S4, S5 | `DKIM not enabled` |
| `VerificationStatus` outside `VerificationStatus.Values()` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `verification <status> (unrecognised)` |

Account-wide Wave 2 findings (`PROBATION`, `SHUTDOWN`, quota) apply to the account, not any single identity — a9s-devops: surface the finding on **every** identity row's S4 with the compact `account ...:` prefix so a glance at the list correctly attributes the problem to the account, not the identity; S1 counts the account-level finding once, not N times.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes: verification-failure rows go red with a short cause (`verification failed`, `verify: temp failure`, `verification not started`), a paused identity goes yellow reading `sending disabled`, and an account-level incident reads `account under review (probation)` or `sending paused by AWS (shutdown)` on every row — so the operator immediately distinguishes "this identity is broken" from "the whole SES account is in trouble" without navigating.

### 4.2 On-Demand Detail Enrichment

Opening the detail, YAML, or JSON view reads the identity. List views are never affected.

- AWS API: `GetEmailIdentity`
- Payload: `DkimAttributes` (status and tokens), `MailFromAttributes`, `VerificationInfo`, as AWS returns them
- Cache: none — an operator watches a published DNS record take effect
- Failure: a flash message; the rows of a refused read show `not read: <cause>`, and everything else that was read is shown

## 5. Out of Scope

- All §3.3 Wave 3 signals (per-identity DKIM drift; reputation dashboard via CloudWatch).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").
- Related targets **deliberately not registered** for `ses` (`acm`, `alarm`, `cfn`, `kms`, `logs`, `role`, `trail`) — `docs/related-resources.md` § Explicitly excluded.
- `kinesis`: SES event destinations use Kinesis Firehose, which is not currently modeled as an a9s resource type. Follow-up: tracked separately.

## 6. Citations

- `ses` appears in the per-type table with targets `ct-events`, `eb-rule`, `lambda`, `r53`, `s3`, `sns` — `docs/related-resources.md` § Per-type contract, row `ses`.
- Per-target discovery mechanics for `eb-rule`, `lambda`, `r53`, `s3`, `sns` — `docs/related-resources.md` § `ses`.
- `kinesis` removed: SES event destinations use Kinesis Firehose; `kinesis` in a9s models Kinesis Data Streams — a different service. The pivot was producing dead drill-through results (Firehose ARN format does not match Data Streams IDs). Tracked separately for a potential `firehose` resource type.
- Out-of-scope related targets (`acm`, `alarm`, `cfn`, `kms`, `logs`, `role`, `trail`) — `docs/related-resources.md` § Explicitly excluded.
- `ct-events` is a universal pivot — `docs/related-resources.md` § Policy.
- Wave 1 and Wave 2 signal list — `docs/attention-signals.md § Signals § MESSAGING` row `ses`.
- `VerificationStatus` enum values (`PENDING`, `SUCCESS`, `FAILED`, `TEMPORARY_FAILURE`, `NOT_STARTED`) — AWS SDK Go v2 — `sesv2/types.VerificationStatus` (enum constants) and `sesv2/types.IdentityInfo` § `VerificationStatus` (field docstring). They match `docs/attention-signals.md § Signals § MESSAGING` row `ses`.
- `IdentityInfo.SendingEnabled` field — AWS SDK Go v2 — `sesv2/types.IdentityInfo` § `SendingEnabled`.
- `IdentityType` values `EMAIL_ADDRESS` / `DOMAIN` used to decide r53 matching — AWS SDK Go v2 — `sesv2/types.IdentityType`.
- `GetAccount.EnforcementStatus` values (`HEALTHY`, `PROBATION`, `SHUTDOWN`) — AWS SDK Go v2 — `sesv2.GetAccountOutput` § `EnforcementStatus` (field docstring).
- `SendQuota.Max24HourSend` and `SendQuota.SentLast24Hours` — AWS SDK Go v2 — `sesv2/types.SendQuota` § `Max24HourSend`, `SentLast24Hours`.
- Account-wide findings should decorate every identity row's S4 with the `account ...` prefix, and S1 counts once — `a9s-devops (2026-04-20): possible=yes, worth=yes. EnforcementStatus=SHUTDOWN stops all SES sending account-wide; every identity on the list is affected. Honest attribution requires the per-row prefix "account PROBATION:" / "account SHUTDOWN:" so the operator does not misread a single identity as the culprit; counting the finding once in S1 avoids double-counting the same root cause across N rows.`
- `SendingEnabled==false` on a verified identity is a yellow (Warning) row reading `sending disabled` — `a9s-devops (2026-04-20): possible=yes, worth=yes. A paused identity cannot send, so it fails the "fully healthy right now" test; bucketing Warning/yellow matches operator intuition that something is operationally off.`
- Read-only invariant (no write operations) — `docs/architecture.md` § "What is a9s?".
- `user decision (2026-04-23)`: wire a dedicated SES v1 SDK client (`github.com/aws/aws-sdk-go-v2/service/ses`) to back the `lambda` and `s3` pivots via `ses:DescribeActiveReceiptRuleSet`. SES v1 receipt rules are a minority workflow (inbound email) but when present the pivot is genuinely load-bearing (3am debugging of `support@`/`invoices@`-style routers). Returning a silent 0 when the relationship does exist is worse than the one-call cost.

<!-- BEGIN GENERATED: header -->
ses — MESSAGING. Status key: `status` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Applies to | Detail |
| --- | --- | --- | --- | --- | --- |
| ses.verification.failed | verification failed | broken | wave1 | all | Verification of this identity did not succeed, so mail sent from it is rejected outright. Check the DNS records the console asked you to publish — a missing or mistyped record is the usual cause — then start verification again. |
| ses.verification.temp_failure | verify: temp failure | broken | wave1 | all | Verification failed for a reason the service treats as temporary, and until it succeeds this identity cannot send. Confirm the records are published and resolvable from outside your own network, then retry. |
| ses.verification.not_started | verification not started | broken | wave1 | all | Nothing has been verified for this identity, so no mail is accepted from it at all. Publish the verification records the console issues for the domain or address and complete the process. |
| ses.verification.pending | pending verification | warn | wave1 | all | Verification is still waiting to see the published records, so this identity cannot send yet. Check the records resolve publicly — propagation is usually minutes, and hours means something is wrong in the zone. |
| ses.verification.unrecognised | verification <status> (unrecognised) | warn | wave1 | all | Amazon SES reports a verification status a9s does not recognise, so a9s cannot tell whether mail from this identity is accepted. Check the identity in the SES console before relying on it. |
| ses.sending.disabled | sending disabled | warn | wave1 | all | The service reports that this identity cannot send, most often because its verification or authorisation is incomplete rather than because a switch was thrown. Resolve the identity's own status first, then check the account-level sending status and any configuration set the sender uses, which are the two places sending is actually turned off. |
| ses.account-shutdown | sending paused by AWS (shutdown) | broken | wave2 | all | AWS has paused sending for this account, usually after sustained bounces or complaints, so no mail leaves until it is lifted. Read the account's reputation metrics, fix the list hygiene or content that caused it, and open a case to request reinstatement. |
| ses.account-probation | account under review (probation) | broken | wave2 | all | The account is under review because its bounce or complaint rate crossed a threshold, and sending will be paused if it does not improve. Find the campaigns or senders driving the rate, suppress the bad addresses, and fix the acquisition path that produced them. |
| ses.quota-high | quota 80%+ used | warn | wave2 | all | The account has used most of its 24-hour sending quota, and once it is exhausted further sends are rejected until the window rolls. Spread the load out, or request a quota increase before the next campaign. |
| ses.dkim-off | DKIM not enabled | warn | wave2 | DOMAIN | Outbound mail from this domain is not signed, so receivers cannot tell genuine mail from a forgery and are more likely to reject it or file it as spam. Enable DKIM signing for the identity and publish the records AWS gives you. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| r53 | Route 53 (DNS) | yes |
| eb-rule | EventBridge Rules | yes |
| lambda | Lambda Functions | yes |
| s3 | S3 Buckets | yes |
| sns | SNS Topics | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
