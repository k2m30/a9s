---
shortName: kinesis
name: Kinesis Streams
awsApiRef: https://docs.aws.amazon.com/kinesis/latest/APIReference/API_StreamDescription.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# kinesis — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `kinesis`
- **Display name**: Kinesis Streams
- **AWS API reference**: <https://docs.aws.amazon.com/kinesis/latest/APIReference/API_StreamDescription.html>
- **List API**: `ListStreams` — returns `StreamSummaries []StreamSummary` plus a parallel `StreamNames []string`. `StreamSummary` carries `StreamARN`, `StreamName`, `StreamStatus`, `StreamCreationTimestamp`, `StreamModeDetails` — enough for the one Wave 1 signal (stream status). The per-stream `DescribeStreamSummary` call is the next field.
- **Describe API (if any)**: `DescribeStreamSummary` per stream — returns `StreamDescriptionSummary`, which is the only shape that carries `KeyId` (the CMK ARN used for server-side encryption) and `EncryptionType`. No `kinesis` signal on `docs/attention-signals.md § Signals § MESSAGING` row `kinesis` reads it; it is required for the `kms` related-panel pivot (see §2).

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `alarm`, `cfn`, `ct-events`, `ddb`, `kms`, `lambda`.

### `alarm`

- **Why related**: CloudWatch alarms on `IteratorAge` / `IncomingRecords` / `WriteProvisionedThroughputExceeded` — the primary observable health signal for a Kinesis stream, since stream-level health beyond `StreamStatus` lives entirely in CloudWatch.
- **How discovered**: cross-reference the already-loaded `alarm` list; keep alarms whose `Namespace == "AWS/Kinesis"` and whose `Dimensions[]` contains `{Name: "StreamName", Value: <this stream's StreamName>}` — a9s-devops: this is the idiomatic reverse scan; no per-stream API call required when the `alarm` list has been loaded this session.
- **Count shown**: yes.

### `cfn`

- **Why related**: CloudFormation stack that created the stream — operators routinely pivot from a stream to "what owns this? who deploys changes to it?" when investigating drift, outages, or on-call handoff.
- **How discovered**: read `ListTagsForStream(StreamName=...)` (per stream) page by page, following `HasMoreTags` from `ExclusiveStartTagKey` ([API_ListTagsForStream](https://docs.aws.amazon.com/kinesis/latest/APIReference/API_ListTagsForStream.html)), and read the tag `aws:cloudformation:stack-name` — tags left unread past the page cap or behind a failed page make a missing stack tag a lower bound or the failure, never a proven 0; cross-reference the already-loaded `cfn` list by stack name — a9s-devops: CloudFormation stamps this tag on every managed resource; Kinesis tags are not on `ListStreams` or `DescribeStreamSummary` so the per-stream tag call is unavoidable but cheap and cached with the detail view.
- **Count shown**: yes (0 or 1).

### `ct-events`

- **Why related**: Universal pivot — who created, updated shard count, changed retention, enabled encryption, or deleted this stream.
- **How discovered**: pre-built CloudTrail query scoped to the stream name / ARN as the resource identifier.
- **Count shown**: unknown (CloudTrail queries are windowed; a reliable total isn't available without a separate count call).
- Universal pivot — applies to every registered type; see `docs/related-resources.md` §Policy.

### `ddb`

- **Why related**: DynamoDB tables that stream change data into this Kinesis stream through a Kinesis Data Streams destination — when a table has one, this stream is the sink.
- **How discovered**: reverse scan of the already-loaded `ddb` list calling `DescribeKinesisStreamingDestination` per table and keeping each `KinesisDataStreamDestinations[]` entry whose `StreamArn` is this stream's ARN. A destination whose `DestinationStatus` is `DISABLED` no longer receives the table's changes and an `ENABLE_FAILED` one never did, so neither counts ([API_KinesisDataStreamDestination](https://docs.aws.amazon.com/amazondynamodb/latest/APIReference/API_KinesisDataStreamDestination.html)); the table side of the pair reads the same status.
- **Count shown**: yes; a lower bound while the `ddb` list is partly read.

### `kms`

- **Why related**: Customer-managed KMS key encrypting server-side data on this stream — operators need this for encryption audits, key-rotation reviews, and access-denied debugging ("why can't this consumer read?").
- **How discovered**: call `DescribeStreamSummary(StreamName=...)`, read `StreamDescriptionSummary.KeyId` (field is absent or `alias/aws/kinesis` when AWS-managed; non-empty customer ARN or `alias/<name>` when CMK-encrypted); cross-reference the already-loaded `kms` list by key ARN or alias — a9s-devops: `KeyId` is on `StreamDescriptionSummary`, not on `StreamSummary`, so the describe call is required; the pivot is worth it because CMK audit is a standard security review step.
- **Count shown**: yes (0 or 1).

### `lambda`

- **Why related**: Lambda functions consuming records from this stream via event-source mappings — the first question an operator asks about a lagging stream is "who's reading this, and are they keeping up?"
- **How discovered**: `ListEventSourceMappings` for this stream's `StreamARN`, and for each enhanced fan-out consumer `ListStreamConsumers` returns, the mappings for that consumer's `ConsumerARN`: a function reading through a consumer is mapped to the consumer, not the stream ([with-kinesis](https://docs.aws.amazon.com/lambda/latest/dg/with-kinesis.html)). — a9s-devops: ESM is the authoritative link (documented on the SDK shape as `(Kinesis, DynamoDB Streams, Amazon MSK, ...)`).
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeStreamSummary](https://docs.aws.amazon.com/kinesis/latest/APIReference/API_DescribeStreamSummary.html)

Transcribed from `docs/attention-signals.md § Signals § MESSAGING` row `kinesis`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

- **Signal**: `StreamStatus == CREATING`.
  - **State bucket**: Warning.
  - **How obtained**: `StreamSummary.StreamStatus` from `ListStreams`.

- **Signal**: `StreamStatus == UPDATING`.
  - **State bucket**: Warning.
  - **How obtained**: `StreamSummary.StreamStatus` from `ListStreams`.

- **Signal**: `StreamStatus == DELETING`.
  - **State bucket**: Warning. Tearing down: no Wave 2 read.
  - **How obtained**: `StreamSummary.StreamStatus` from `ListStreams`.

- **Signal**: `StreamStatus` outside `StreamStatus.Values()`.
  - **State bucket**: Warning. The row shows the value AWS reported.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal. Each runs on the type's bounded second pass, after the rows are on screen.

- **Signal**: `EncryptionType` NONE or absent.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: `RetentionPeriodHours` at or below the 24-hour default.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 On-Demand Detail Enrichment

Opening the detail, YAML, or JSON view reads the stream's summary. List views are never affected.

- AWS API: `DescribeStreamSummary`
- Payload: open shard count, retention in hours, enhanced fan-out consumer count, encryption type and key, as AWS returns them
- Cache: none — resharding and retention changes move these
- Failure: a flash message; the row shows `not read: <cause>`

### 3.4 Wave 3 — OUT OF SCOPE

Copy from `docs/attention-signals.md § Not yet implemented`:

- OUT OF SCOPE: CloudWatch `GetRecords.IteratorAgeMilliseconds` (consumer lag).
- OUT OF SCOPE: CloudWatch `WriteProvisionedThroughputExceeded`.
- OUT OF SCOPE: CloudWatch `ReadProvisionedThroughputExceeded`.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `kinesis`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `StreamStatus == CREATING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `creating` |
| `StreamStatus == UPDATING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `updating` |
| `StreamStatus == DELETING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `deleting` |
| `EncryptionType` NONE or absent | 2 | Warning | `~` | S2, S3, S4, S5 | `not encrypted at rest` |
| `RetentionPeriodHours` at or below the 24-hour default | 2 | Warning | `~` | S2, S3, S4, S5 | `24h retention` |
| `StreamStatus` outside `StreamStatus.Values()` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<status> (unrecognised)` |

Rules for filling list and detail text:

- Banned words (internal jargon must never appear here): `Wave 1`, `Wave 2`, `Wave 3`, `finding`, `enrichment`, `probe`, `truncated`, `lower bound`, `bucket`, `severity`.
- A bare state keyword alone is not acceptable when a cause helps. For `UPDATING` the cause ("resharding") is the only useful amplification AWS exposes at list time; for `CREATING` / `DELETING` the state word is itself the cause because no richer reason field exists on `StreamSummary`.
- `StreamStatus == ACTIVE` is omitted from this table — healthy rows render blank per the rules.
- Keep the List text short: ≤ 40 chars. The Detail cell quotes the finding's Detail constant verbatim, however long it is.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, a yellow Kinesis row reads `creating` / `updating` / `deleting` in the Status column — the operator instantly knows whether the stream is being brought up, reshaped, or torn down without opening detail. All problem rows are self-explanatory in the list — operator can triage without opening detail.

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above): CloudWatch `IteratorAgeMilliseconds`, `WriteProvisionedThroughputExceeded`, `ReadProvisionedThroughputExceeded`. These are the metrics that actually answer "is this stream healthy in production" — they are excluded from a9s because they exceed the Wave 2 cost budget, not because they are low value.
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").

## 6. Citations

One bullet per claim in §§2–4.1.

- a9s golden doc — per-type contract row for `kinesis` — `docs/related-resources.md` § Per-type contract (row `kinesis` → `alarm, cfn, ct-events, ddb, kms, lambda`).
- a9s golden doc — detailed `kinesis` related list — `docs/related-resources.md` § `kinesis` (AWS API: `API_StreamDescription`).
- a9s golden doc — Wave 1 `StreamStatus` bucketing and absence of Wave 2 signals — `docs/attention-signals.md § Signals § MESSAGING` row `kinesis`.
- a9s golden doc — Wave 3 CloudWatch metrics explicitly excluded — `docs/attention-signals.md § Not yet implemented`.
- a9s golden doc — universal `ct-events` pivot policy — `docs/related-resources.md` § Policy.
- a9s golden doc — read-only invariant — `docs/architecture.md` § "What is a9s?".
- AWS Go SDK v2 — `StreamSummary` carries `StreamStatus` on the list response — `AWS SDK Go v2 — kinesis/types.StreamSummary § StreamStatus`.
- AWS Go SDK v2 — `StreamStatus` enum values `CREATING`, `DELETING`, `ACTIVE`, `UPDATING` — `AWS SDK Go v2 — kinesis/types.StreamStatus`.
- AWS Go SDK v2 — `KeyId` / `EncryptionType` live on `StreamDescriptionSummary` (from `DescribeStreamSummary`), not on `StreamSummary` — `AWS SDK Go v2 — kinesis/types.StreamDescriptionSummary § KeyId, § EncryptionType`.
- AWS Go SDK v2 — `ListStreamsOutput` returns both `StreamSummaries` and `StreamNames` — `AWS SDK Go v2 — kinesis.ListStreamsOutput § StreamSummaries, § StreamNames`.
- AWS Go SDK v2 — Lambda ESM link to Kinesis by stream ARN — `AWS SDK Go v2 — lambda/types.EventSourceMappingConfiguration § EventSourceArn` (comment notes "Kinesis, DynamoDB Streams, Amazon MSK, and self-managed Apache Kafka").
- AWS Go SDK v2 — tag shape on Kinesis — `AWS SDK Go v2 — kinesis/types.Tag § Key, § Value`.
- a9s-devops consultation — `alarm` discovery via reverse scan of loaded `alarm` list on `Namespace==AWS/Kinesis` and `Dimensions.StreamName` — `a9s-devops (2026-04-20): possible=yes, worth=yes. Idiomatic reverse-scan pivot; IteratorAge/throughput alarms are the primary Kinesis health signal an operator looks for.`
- a9s-devops consultation — `cfn` discovery via `ListTagsForStream` + `aws:cloudformation:stack-name` tag — `a9s-devops (2026-04-20): possible=yes, worth=yes. CloudFormation stamps this tag on every managed resource; tags are not on ListStreams/DescribeStreamSummary so a per-stream call is unavoidable but cheap.`
- a9s-devops consultation — `kms` discovery requires Wave-2 `DescribeStreamSummary` to read `KeyId` — `a9s-devops (2026-04-20): possible=yes, worth=yes. KeyId is absent from StreamSummary; the describe call is justified because CMK audit is a standard security review step operators repeat.`
- a9s-devops consultation — `lambda` discovery via reverse scan of ESM by `EventSourceArn` — `a9s-devops (2026-04-20): possible=yes, worth=yes. ESM is the canonical consumer link; scanning an already-loaded ESM set is zero-cost and answers "who is reading this stream?" the first question operators ask about a lagging stream.`
- AWS DynamoDB API reference — `KinesisDataStreamDestination.DestinationStatus` values, cited for `ddb` in §2 — <https://docs.aws.amazon.com/amazondynamodb/latest/APIReference/API_KinesisDataStreamDestination.html>.
- AWS Lambda Developer Guide — a function mapped to an enhanced fan-out consumer, cited for `lambda` in §2 — <https://docs.aws.amazon.com/lambda/latest/dg/with-kinesis.html>.

<!-- BEGIN GENERATED: header -->
kinesis — MESSAGING. Status key: `status` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| kinesis.warn.creating | creating | warn | wave1 | The stream is still being created and cannot take records or be read from yet. Wait for it to become active before starting producers and consumers. |
| kinesis.warn.updating | updating | warn | wave1 | A change to the stream is being applied. Only a resharding operation changes the shard list; a retention, encryption or capacity-mode change leaves it alone. Check which operation is running, and refresh shard discovery in any hand-written consumer if it is a reshard. |
| kinesis.warn.deleting | deleting | warn | wave1 | The stream is being removed, so producers start getting errors and any records still in it are lost. If this was not intended, stop the producers before they exhaust their retries, and check whether a replacement stream exists. |
| kinesis.warn.unrecognised_status | <status> (unrecognised) | warn | wave1 | Kinesis reports a stream status a9s does not recognise, so a9s cannot tell whether the stream takes and serves records. Check the stream in the Kinesis console before relying on it. |
| kinesis.unencrypted | not encrypted at rest | warn | wave2 | Records sit unencrypted at rest, so anyone who reaches the backing storage reads whatever the stream carries. Turn on server-side encryption and point the stream at a KMS key. |
| kinesis.min-retention | 24h retention | warn | wave2 | The stream keeps only the default 24 hours of records, so a consumer that falls behind for a day, or an outage longer than one, loses data with no way to replay it. Raise the retention period to cover the longest replay you expect to need. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| alarm | CW Alarms | yes |
| lambda | Lambda Functions | yes |
| cfn | CloudFormation | yes |
| ddb | DynamoDB Tables | yes |
| kms | KMS Key | no |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
