---
shortName: sqs
name: SQS Queues
awsApiRef: https://docs.aws.amazon.com/AWSSimpleQueueService/latest/APIReference/API_GetQueueAttributes.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# sqs — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `sqs`
- **Display name**: SQS Queues
- **AWS API reference**: <https://docs.aws.amazon.com/AWSSimpleQueueService/latest/APIReference/API_GetQueueAttributes.html>
- **List API**: `ListQueues` (returns `QueueUrls []string` only — no attributes, no state field; SDK `sqs.ListQueuesOutput § QueueUrls`)
- **Describe API (if any)**: `GetQueueAttributes(AttributeNames=[All])` (per queue, Wave 2 — returns `Attributes map[string]string`)

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `alarm`, `ct-events`, `eb-rule`, `kms`, `lambda`, `sns`, `sns-sub`, `sqs`.

### `alarm`

- **Why related**: CloudWatch alarms watching queue-depth / consumer-lag — SQS alarms carry `Namespace="AWS/SQS"` and `Dimensions[{Name: "QueueName", Value: <queue-name>}]`. Primary incident pivot: "why is my queue alerting on backlog?" (docs/related-resources.md §`sqs` — "ApproximateAgeOfOldestMessage / MessagesVisible alarms").
- **How discovered**: cross-reference the already-loaded `alarm` list by matching the queue's name (last path segment of the `QueueUrl`, or `Attributes["QueueArn"]`) against `Dimensions[].Value` where `Dimensions[].Name=="QueueName"` — a9s-devops (2026-04-21): standard list-scan, zero extra API calls because alarms are loaded in the same sweep.
- **Count shown**: yes — a9s-devops (2026-04-21): number of alarms on a queue is operationally meaningful (a noisy queue usually has multiple alarms on depth, age, DLQ receive count).

### `ct-events`

- **Why related**: audit trail for queue attribute changes (CreateQueue, SetQueueAttributes, TagQueue, DeleteQueue). Universal pivot — applies to every registered type; see docs/related-resources.md §Policy §4 and §`sqs`.
- **How discovered**: universal — framework-level pivot, no per-type discovery logic (`ct-events` looks up events whose `Resources[].ResourceName` matches the queue ARN/name).
- **Count shown**: unknown — `docs/related-resources.md` § `sqs` does not specify.

### `eb-rule`

- **Why related**: EventBridge rules whose targets deliver events into this queue — an EB-rule target's `Arn` is the queue's ARN (docs/related-resources.md § `sqs`; `docs/related-resources.md` § Per-type contract, row `eb-rule`, lists `sqs` as an expected target).
- **How discovered**: Rules with a target that is this queue, or whose target's `DeadLetterConfig.Arn` is this queue ([API_DeadLetterConfig](https://docs.aws.amazon.com/eventbridge/latest/APIReference/API_DeadLetterConfig.html)).
- **Count shown**: yes — a9s-devops (2026-04-21): number of rules feeding a queue is meaningful (e.g. fan-in from multiple scheduled rules vs a single event-driven rule).

### `kms`

- **Why related**: SSE-KMS customer-managed key — `GetQueueAttributes` returns `Attributes["KmsMasterKeyId"]` when SSE-KMS is enabled (docs/related-resources.md §`sqs`; SDK `sqs/types.QueueAttributeName § KmsMasterKeyId`).
- **How discovered**: read `Attributes["KmsMasterKeyId"]` on the `GetQueueAttributes` response already fetched in Wave 2; cross-reference the returned key ID/ARN against the loaded `kms` list.
- **Count shown**: unknown — a queue references at most one KMS key, so the count is degenerate (0 or 1).

### `lambda`

- **Why related**: Lambda functions that either (a) consume this queue via event-source mapping, or (b) route failures to this queue via DLQ. Both are core "who owns this queue?" pivots (docs/related-resources.md §`sqs` — "Lambda event-source mappings consuming this queue").
- **How discovered**: Lambda event-source mappings consuming this queue, and functions whose `DeadLetterConfig.TargetArn` is this queue ([API_DeadLetterConfig](https://docs.aws.amazon.com/lambda/latest/api/API_DeadLetterConfig.html)).
- **Count shown**: yes for the combined set — a9s-devops (2026-04-21): the operator cares about the total number of Lambda associations (consumers + DLQ users), so a single count is decision-useful at a glance.

### `sns`

- **Why related**: SNS topics that fan out into this queue via an SNS→SQS subscription — the producer side of pub/sub (docs/related-resources.md §`sqs` — "SQS subscribed to SNS topic"; mirrored in `docs/related-resources.md` § `sns-sub`, which lists `sqs` as the endpoint).
- **How discovered**: a9s-devops (2026-04-21): possible=yes, worth=yes. Cross-reference the already-loaded `sns-sub` list, filtering by `Protocol=="sqs" && Endpoint==<queue-arn>` over confirmed subscriptions (one pending confirmation delivers nothing, [API_Subscribe](https://docs.aws.amazon.com/sns/latest/api/API_Subscribe.html)), then group by `TopicArn` — the resulting set of topic ARNs is the list to cross-match against the loaded `sns` list. Alternative: parse `Attributes["Policy"]` JSON (SQS queue policy) for statements whose `Principal.Service=="sns.amazonaws.com"` and extract `Condition.ArnLike."aws:SourceArn"` topic ARNs; this is a fallback when the subscription list wasn't loaded in this sweep. Operator workflow: "who is publishing into this queue?" during fan-out debugging.
- **Count shown**: yes — a9s-devops (2026-04-21): number of SNS topics feeding a queue is a primary pub/sub topology signal.

### `sns-sub`

- **Why related**: the individual SNS subscription records that bind a topic to this queue — the granular per-subscription attributes (RawMessageDelivery, FilterPolicy, DeadLetterConfig) live on the subscription, not the topic (docs/related-resources.md §`sqs` — "SNS subscriptions delivering to this queue"; §`sns-sub` — "SQS endpoint subscriber").
- **How discovered**: cross-reference the already-loaded `sns-sub` list filtered by `Protocol=="sqs" && Endpoint==<queue-arn>` — a9s-devops (2026-04-21): standard list-scan, same filter as §`sns` above but surfacing the subscription records directly rather than grouping.
- **Count shown**: yes — a9s-devops (2026-04-21): the subscription count tells the operator how many independent SNS→SQS bindings exist (same topic can have multiple subscriptions with different filter policies).

### `sqs`

- **Why related**: this queue's DLQ (outbound RedrivePolicy) and/or the queues for which this queue is the DLQ (inbound RedriveAllowPolicy / ListDeadLetterSourceQueues). Self-referential pivot for DLQ inspection — a messaging operator's first move on a failing queue (docs/related-resources.md §`sqs` — "DLQ reference / RedriveTarget"; SDK `sqs/types.QueueAttributeName § RedrivePolicy § RedriveAllowPolicy`).
- **How discovered**: a9s-devops (2026-04-21): possible=yes, worth=yes. Two directions: (1) outbound — parse `Attributes["RedrivePolicy"]` JSON (already on Wave 2 response), extract `deadLetterTargetArn`, cross-reference against the loaded `sqs` list by ARN; (2) inbound — scan the loaded `sqs` list for any queue whose parsed `RedrivePolicy.deadLetterTargetArn` equals this queue's ARN. Both directions are zero extra API calls — the attribute map is already fetched. The dedicated `ListDeadLetterSourceQueues` API is an alternative for (2) but is redundant when the sibling list is in memory.
- **Count shown**: yes — a9s-devops (2026-04-21): the combined count (own DLQ + queues I am DLQ for) is decision-useful; a "DLQ for 12 queues" cell is an immediate signal about centralized failure routing.

## 3. Attention / Issues Algorithm

**Source API**: [GetQueueAttributes](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/APIReference/API_GetQueueAttributes.html)

Transcribed from `docs/attention-signals.md § Signals § MESSAGING` row `sqs`.

### 3.1 Wave 1 — zero extra API calls

The list API returns no field usable for attention: `ListQueues` returns only `QueueUrls []string` (SDK `sqs.ListQueuesOutput § QueueUrls`), with no state field and no attribute map. The only Wave 1 signals are the two degraded rows below.

A queue whose `GetQueueAttributes` fails is KEPT name-only: `details denied` (Warning) for an authorization refusal, `details unavailable` (Warning) otherwise. A queue the call reports gone was deleted after the list call and is dropped without a failure.

- **Signal**: `GetQueueAttributes` was denied for this queue.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `GetQueueAttributes` did not answer for this queue.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

- **Signal**: `RedrivePolicy` unset on main queue → Warning.
  - **State bucket**: Warning.
  - **API call**: `GetQueueAttributes` — same per-queue call.
  - **Cost shape**: per-resource.
  - **Note**: a queue that is itself a dead-letter queue needs none of its own and never carries the signal: one whose `RedriveAllowPolicy` names its source queues (`redrivePermission` `byQueue` with `sourceQueueArns`), one another queue's `RedrivePolicy.deadLetterTargetArn` names — the relation the `sqs` pivot reads — one a Lambda function's `DeadLetterConfig.TargetArn` names (the `lambda` list), one an SNS subscription's `RedrivePolicy` names (`GetSubscriptionAttributes` per confirmed subscription on the `sns-sub` list), or one an EventBridge target's `DeadLetterConfig.Arn` names (`ListTargetsByRule` per rule on the `eb-rule` list). That no source names it is known only from every whole source list: with the `sqs`, `lambda`, `sns-sub` or `eb-rule` list not loaded in full, or a list holding a row whose details could not be read, the queue is not inspected under `<list> list incomplete`; a refused subscription or target read marks it under that call, and more than 50 subscriptions or rules under the fan-out limit (`stopped at the fan-out limit`), which opening the queue's detail does not read past.

- **Signal**: `KmsMasterKeyId` unset AND `SqsManagedSseEnabled` not `true` — SSE-SQS is server-side encryption with an AWS-owned key, so a queue with it on is encrypted even without a customer key.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: access `Policy` allows a wildcard principal.
  - **Explicit Deny**: a Deny statement that takes the grant from every caller on every granted resource clears the signal, and so do Deny statements that together fence both AWS service principals and every other caller to an account, organisation, VPC endpoint, address range or the principals a NotPrincipal block names. A conditional Deny that spares AWS service principals, or that names only part of the granted resources, does not clear it and is shown in the `Deny when` row. A condition that holds for a request without the key (a `ForAllValues:` operator), or that names the resource being called (`aws:ResourceAccount`, `aws:ResourceOrgID`, `aws:ResourceOrgPaths`, `s3:ResourceAccount`), scopes nobody. A policy that does not parse leaves the row not inspected, never flagged.
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: access `Policy` admits another account — names a principal in it, or a condition on a `*` or service-principal grant names it.
  - **Own account**: principals of the owning account are not foreign, and AWS service principals are never counted. When STS cannot name the session's account, the owning account is the one the queue's ARN names; only when neither does is the row marked not inspected.
  - **Explicit Deny**: an account an unconditional Deny takes every granted action from is not counted.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: `ApproximateNumberOfMessages` > threshold → Warning (queue backlog). — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06)
  - **State bucket**: Warning.
  - **API call**: `GetQueueAttributes(AttributeNames=[All])` — one call per queue.
  - **Cost shape**: per-resource.
  - **Note**: the threshold is unspecified — see §5 Out of Scope for the deferral rationale.

- **Signal**: `ApproximateNumberOfMessages` rising unbounded → Broken (consumer stopped). — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06)
  - **State bucket**: Broken.
  - **API call**: `GetQueueAttributes` — same per-queue call (no added cost).
  - **Cost shape**: per-resource.
  - **Note**: "rising unbounded" requires two-sample trending across sweeps — the sampling cadence and delta-required are unspecified; see §5.

- **Signal**: `ApproximateAgeOfOldestMessage > VisibilityTimeout × 5` → Warning (consumer lag). — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06)
  - **State bucket**: Warning.
  - **API call**: `GetQueueAttributes` — same per-queue call.
  - **Cost shape**: per-resource.
  - **Rationale**: oldest-message age exceeding 5× the visibility timeout indicates consumers are failing to process messages within normal re-delivery windows.

- **Signal**: is-DLQ with messages → Warning. — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06)
  - **State bucket**: Warning.
  - **API call**: `GetQueueAttributes` — same per-queue call; DLQ-role detection uses either `Attributes["RedriveAllowPolicy"]` being present on this queue or cross-reference against sibling queues' `RedrivePolicy.deadLetterTargetArn`.
  - **Cost shape**: per-resource (plus sibling list-scan, zero extra calls).

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: CloudWatch `NumberOfMessagesSent`/`NumberOfMessagesReceived` trend — per-queue metric time series, exceeds Wave 2 budget.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `sqs`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `GetQueueAttributes` was denied for this queue | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `details denied` |
| `GetQueueAttributes` did not answer for this queue | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `details unavailable` |
| `RedrivePolicy unset on main queue` | 2 | Warning | `~` | S2, S3, S4, S5 | `no DLQ configured` |
| `KmsMasterKeyId` unset and `SqsManagedSseEnabled` off | 2 | Warning | `~` | S2, S3, S4, S5 | `not encrypted with KMS` |
| access `Policy` allows a wildcard principal | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `queue policy open to anyone` |
| access `Policy` admits another account — names a principal in it, or a condition on a `*` or service-principal grant names it | 2 | Warning | `~` | S2, S3, S4, S5 | `queue policy grants another account` |
| `ApproximateNumberOfMessages > threshold` — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06) | 2 | Warning | `~` | S2, S4, S5 | `backlog: <N> msgs` |
| `ApproximateNumberOfMessages rising unbounded` — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06) | 2 | Broken | `!` | S1, S2, S4, S5 | `backlog growing: <N> msgs` |
| `ApproximateAgeOfOldestMessage > VisibilityTimeout × 5` — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06) | 2 | Warning | `~` | S2, S4, S5 | `oldest msg age: <D>` |
| `is-DLQ with messages` — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06) | 2 | Warning | `~` | S2, S4, S5 | `DLQ has <N> msgs` |

A policy document that does not parse says nothing about who may call: the row reads `not inspected` instead of a verdict, and its detail names the reason, `policy does not parse`. An answer with no policy is no policy, and raises nothing.

## 4.1 UX review

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes for every §4 row — a yellow row reads `no DLQ configured` or `not encrypted with KMS`, and a red row reads `queue policy open to anyone`; each names the configuration gap outright and lets the operator prioritise which queue to fix first. Depth and message age are not findings: they are CloudWatch metrics rather than queue attributes, so the list says nothing about backlog and the `alarm` pivot is the designed route to it.

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above).
- **Backlog threshold definition** — the queue-depth condition is deferred without a threshold, `docs/attention-signals.md § Not yet implemented`. a9s-devops (2026-04-21): possible=yes-via-heuristic, worth=yes-but-decision-deferred. No universal absolute number is correct — a 50k message queue is normal for a batch pipeline, broken for an interactive service. Viable approaches: (a) fixed default (e.g. 1 000 or 10 000), (b) per-queue tag override (`a9s:backlog_threshold=N`), (c) relative-to-VisibilityTimeout heuristic. Shipping without a default silently means the signal never fires.
- **Rising-unbounded trend detection** — a9s-devops (2026-04-21): possible=yes, worth=yes-but-needs-sampling-contract. Requires two samples across sweeps with a defined minimum delta and time window; cache format change may be needed to store the previous sample. Deferred until that sampling contract exists — `docs/attention-signals.md § Not yet implemented`.
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` § "What is a9s?").

## 6. Citations

- Identity — List API `ListQueues` returns URLs only — `AWS SDK Go v2 — sqs.ListQueuesOutput § QueueUrls`.
- Identity — Describe API `GetQueueAttributes` returns attribute map — `AWS SDK Go v2 — sqs.GetQueueAttributesOutput § Attributes`.
- Identity — attribute-name enum (Policy, VisibilityTimeout, ApproximateNumberOfMessages, ApproximateAgeOfOldestMessage, RedrivePolicy, RedriveAllowPolicy, KmsMasterKeyId, QueueArn, …) — `AWS SDK Go v2 — sqs/types.QueueAttributeName`.
- §2 related targets — contract row — `docs/related-resources.md` § Per-type contract, row `sqs`, and `docs/related-resources.md` § `sqs`.
- §2 `alarm` why related — `docs/related-resources.md` § `sqs` ("ApproximateAgeOfOldestMessage / MessagesVisible alarms").
- §2 `alarm` how discovered — a9s-devops (2026-04-21): possible=yes, worth=yes. Alarms loaded in the same sweep carry `Dimensions[QueueName]`; list-scan by queue-name/ARN gives a zero-extra-call cross-reference.
- §2 `alarm` count shown — a9s-devops (2026-04-21): possible=yes, worth=yes. Alarm count per queue is operationally meaningful during backlog triage.
- §2 `ct-events` universal pivot — `docs/related-resources.md` § Policy §4 and §`sqs`.
- §2 `ct-events` count shown — golden docs silent, marked unknown.
- §2 `eb-rule` why related — `docs/related-resources.md` § `sqs` and `docs/related-resources.md` § Per-type contract, row `eb-rule`.
- §2 `eb-rule` how discovered — a9s-devops (2026-04-21): possible=yes, worth=yes. `eb-rule` Wave 2 already calls `ListTargetsByRule` per rule; piggy-back on its cached targets and filter by `Target.Arn == queue-arn`. No additional API calls.
- §2 `eb-rule` count shown — a9s-devops (2026-04-21): possible=yes, worth=yes. Number of EB rules feeding a queue is a fan-in topology signal.
- §2 `kms` why related — `docs/related-resources.md` § `sqs` and `AWS SDK Go v2 — sqs/types.QueueAttributeName § KmsMasterKeyId`.
- §2 `kms` how discovered — a9s-devops (2026-04-21): possible=yes, worth=yes. `KmsMasterKeyId` is a standard key on the Wave 2 attribute map; cross-reference against loaded `kms` list. No extra API call.
- §2 `lambda` why related — `docs/related-resources.md` § `sqs` ("Lambda event-source mappings consuming this queue").
- §2 `lambda` how discovered — a9s-devops (2026-04-21): possible=yes, worth=yes. DLQ path = scan `FunctionConfiguration.DeadLetterConfig.TargetArn` on loaded `lambda` list (zero cost). Consumer path = `ListEventSourceMappings(EventSourceArn=<queue-arn>)` (one per queue, Wave 2). Both are core "who owns this queue?" pivots.
- §2 `lambda` count shown — a9s-devops (2026-04-21): possible=yes, worth=yes. Combined count (consumers + DLQ users) gives the operator the breadth of Lambda coupling at a glance.
- §2 `sns` why related — `docs/related-resources.md` § `sqs` and § `sns-sub`.
- §2 `sns` how discovered — a9s-devops (2026-04-21): possible=yes, worth=yes. Cross-reference `sns-sub` list by `Protocol=="sqs" && Endpoint==queue-arn`, group by `TopicArn`, then match against loaded `sns` list. Fallback: parse SQS `Attributes["Policy"]` for `Principal.Service=="sns.amazonaws.com"` statements when the subscription list is absent.
- §2 `sns` count shown — a9s-devops (2026-04-21): possible=yes, worth=yes. Count of producing topics is a primary fan-in topology signal.
- §2 `sns-sub` why related — `docs/related-resources.md` § `sqs` and § `sns-sub`.
- §2 `sns-sub` how discovered — a9s-devops (2026-04-21): possible=yes, worth=yes. Same cross-reference as `sns` but without the grouping step — returns subscription records directly.
- §2 `sns-sub` count shown — a9s-devops (2026-04-21): possible=yes, worth=yes. Independent subscription count (multiple filter policies on one topic produce multiple subscriptions) is decision-useful.
- §2 `sqs` (self) why related — `docs/related-resources.md` § `sqs` ("DLQ reference / RedriveTarget") and `AWS SDK Go v2 — sqs/types.QueueAttributeName § RedrivePolicy § RedriveAllowPolicy`.
- §2 `sqs` (self) how discovered — a9s-devops (2026-04-21): possible=yes, worth=yes. Outbound: parse `RedrivePolicy.deadLetterTargetArn` from Wave 2 attributes. Inbound: scan sibling queues' `RedrivePolicy` for this queue's ARN. Zero extra API calls; dedicated `ListDeadLetterSourceQueues` is redundant when sibling list is cached.
- §2 `sqs` (self) count shown — a9s-devops (2026-04-21): possible=yes, worth=yes. Combined DLQ count (own DLQ + queues I am DLQ for) is a primary messaging-topology signal.
- §3.1 the only Wave 1 signals are the two degraded rows — `ListQueues` returns URLs only, `AWS SDK Go v2 — sqs.ListQueuesOutput § QueueUrls`; every posture finding is wave 2, `docs/attention-signals.md § Signals § MESSAGING` row `sqs`.
- §3.2 Wave 2 signals (backlog threshold, rising unbounded, oldest-message age, is-DLQ with messages, RedrivePolicy unset) — `docs/attention-signals.md § Signals § MESSAGING` row `sqs`.
- §3.2 attribute field names (`ApproximateNumberOfMessages`, `ApproximateAgeOfOldestMessage`, `VisibilityTimeout`, `RedrivePolicy`, `RedriveAllowPolicy`) — `AWS SDK Go v2 — sqs/types.QueueAttributeName` enum constants.
- §3.3 Wave 3 CloudWatch trend — `docs/attention-signals.md § Not yet implemented`.
- §4 S4/S5 wording — a9s-devops (2026-04-21): possible=yes, worth=yes. Each row gives the operator a concrete cause in the list (e.g. `backlog: 50k msgs`, `DLQ has 12 msgs`) that can be triaged without opening detail; S5 adds the consequence sentence for the detail view.
- §5 backlog-threshold deferral — a9s-devops (2026-04-21): possible=yes-via-heuristic, worth=yes-but-decision-deferred. No universal absolute number works across interactive vs batch workloads; the condition stays deferred until a default, a per-queue tag override or a relative heuristic is chosen — `docs/attention-signals.md § Not yet implemented`.
- §5 rising-unbounded deferral — a9s-devops (2026-04-21): possible=yes, worth=yes-but-needs-sampling-contract. Needs a sample-cadence and delta-threshold specification and possibly a cache-format change; deferred until then — `docs/attention-signals.md § Not yet implemented`.
- §5 read-only invariant — `docs/architecture.md` § "What is a9s?".

<!-- BEGIN GENERATED: header -->
sqs — MESSAGING. Status key: `state` — the column naming it is the status column, and no fetcher writes it, so the cell is the finding phrase.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| sqs.missing-dlq | no DLQ configured | warn | wave2 | Messages this queue's consumers keep failing on are retried until they expire and are then thrown away, so a poison message is lost with no record of it. Set a redrive policy pointing at a dead-letter queue. |
| sqs.no-kms | not encrypted with KMS | warn | wave2 | The queue has neither the AWS-managed queue encryption nor a KMS key, so message bodies are held without server-side encryption. Turn on the managed queue encryption, which costs nothing and needs no key policy, or attach a KMS key when you need to control and audit the key yourself. |
| sqs.warn.details_denied | details denied | warn | wave1 | The per-item describe call for this row was denied, so a9s can show its name and nothing about its posture — the row is unjudged, not healthy. Grant the read-only describe permission for this type to the role you browse with, then refresh. |
| sqs.warn.details_unavailable | details unavailable | warn | wave1 | The per-item describe call for this row failed, so a9s can show its name and nothing about its posture — the row is unjudged, not healthy. Retry the refresh; if it persists, check the service's health and whether the call is being throttled. |
| sqs.public-policy | queue policy open to anyone | broken | wave2 | The queue policy allows any principal, so anyone can use this queue, depending on the actions allowed. Replace the wildcard principal with the accounts or roles that need it, or add a condition that requires the caller's account or ARN to equal one you expect; a condition that only says whether a key is set scopes nothing. |
| sqs.cross-account-policy | queue policy grants another account | warn | wave2 | The queue policy admits a caller from another AWS account, so that account can use this queue, depending on the actions allowed. Confirm each account belongs to a partner you meant to share with, and remove the rest from the queue policy. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| alarm | CloudWatch Alarms | yes |
| lambda | Lambda Functions | yes |
| sqs | Dead Letter Queues | yes |
| sns-sub | SNS Subscriptions | yes |
| sns | SNS Topics | yes |
| eb-rule | EventBridge Rules | yes |
| kms | KMS Key | no |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
