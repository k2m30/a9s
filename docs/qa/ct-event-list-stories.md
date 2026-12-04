# CloudTrail Events List View — QA Stories (#246)

Scope: the `ct-events` resource list view. Detail-view behavior is
covered by `docs/qa/issue-59-cloudtrail-events.md` and
`docs/qa/ct-event-detail-stories.md`; this file covers only the
**list** view.

Sources of truth: the `ct-events` catalog entry in
`core/aws/catalog_monitoring.go` (columns, findings, row colour),
`core/aws/ct_events.go` (cell values and severity ladder), and
`core/semantics/ctevent/` (verb glyph and TARGET).

All synthetic data uses account IDs `111111111111`,
`222222222222`, `333333333333`. Event names, principals, and ARN
fragments are illustrative only.

---

## 1. Column set, order, and widths

### Story: Default column set in order

**Given:** the user opens `:ct-events` in a wide terminal
**When:** the list view loads its first page
**Then:** the columns appear left-to-right as: V (verb glyph, 1ch),
TIME (16ch), Status (12ch), ACTOR (36ch), ORIGIN (7ch), EVENT
(34ch), TARGET (36ch), OUTCOME (14ch).

### Story: Time column uses canonical absolute format

**Given:** an event recorded at 14:31:12 UTC on 2026-04-07
**When:** the row is rendered
**Then:** the TIME cell shows `2026-04-07 14:31`, the canonical a9s
timestamp format (UTC, minutes). No relative time, no timezone
suffix.

### Story: Long values are cut at the column width

**Given:** a row whose TARGET or OUTCOME is wider than its column
(for example `errorCode = AccessDeniedException` in the 14ch
OUTCOME column)
**When:** the row is rendered
**Then:** the cell is cut to the column width. The full value is in
the detail view.

**AWS comparison:**

```
aws cloudtrail lookup-events --max-results 25
```

Expected fields visible: V (verb glyph), TIME, Status, ACTOR, ORIGIN,
EVENT, TARGET, OUTCOME.

---

## 2. Verb glyphs

The verb glyph comes from `ctevent.ClassifyCTVerb`. In the list, the
glyph cell has the colour of its row (section 3); the glyph itself has
no colour of its own. The colours per glyph appear only in the help
legend (section 11).

### Story: R glyph for read events

**Given:** events `DescribeInstances`, `GetCallerIdentity`,
`ListBuckets`, `HeadObject`
**When:** rendered
**Then:** column 1 shows `R` on each row.

### Story: W glyph for mutating writes

**Given:** events `PutObject`, `CreateFleet`, `UpdateFunctionCode`,
`AttachRolePolicy`, `ModifyInstanceAttribute`
**When:** rendered
**Then:** column 1 shows `W` on each row.

### Story: D glyph for destructive events

**Given:** events `TerminateInstances`, `DeleteLogGroup`,
`RevokeSecurityGroupIngress`, `DetachRolePolicy`
**When:** rendered
**Then:** column 1 shows `D` on each row.

### Story: S glyph for service-emitted events

**Given:** an event with `eventType = AwsServiceEvent`
**When:** rendered
**Then:** column 1 shows `S`, whatever the event name.

### Story: I glyph for Insight events

**Given:** an event with `eventCategory = Insight`
**When:** rendered
**Then:** column 1 shows `I`.

### Story: N glyph for NetworkActivity events

**Given:** an event with `eventCategory = NetworkActivity`
**When:** rendered
**Then:** column 1 shows `N`.

### Story: ? glyph for ambiguous classifications

**Given:** an event whose name matches no verb prefix (e.g.
`ConsoleLogin`) and is not a service, Insight, or network event
**When:** rendered
**Then:** column 1 shows `?`.

**AWS comparison:**

```
aws cloudtrail lookup-events --lookup-attributes AttributeKey=EventName,AttributeValue=DescribeInstances
```

Expected fields visible: V (verb glyph `R`), TIME, ACTOR, EVENT.

---

## 3. Row colour and Status phrase

Every event carries one finding, so every row has a colour and a
Status phrase. The whole row is drawn in one foreground colour; there
is no background tint. The ladder is evaluated top to bottom and the
first match wins (`computeCTStatus`):

| Order | Condition | Status phrase | Row colour |
|---|---|---|---|
| 1 | `errorCode` set | `failed: <errorCode>` | red |
| 2 | verb `D` | `destructive call` | red |
| 3 | verb `W` | `modifying call` | yellow |
| 4 | `userIdentity.type = Root` | `root account activity` | yellow |
| 5 | `userIdentity.accountId` ≠ `recipientAccountId` | `cross-account access` | yellow |
| 6 | sensitive read (e.g. `secretsmanager:GetSecretValue`, `ssm:GetParameter`) | `reads sensitive data (<event>)` | yellow |
| 7 | anything else | `routine event` | dim |

### Story: An error outranks the root user

**Given:** an event whose `userIdentity.type = Root` and whose
`errorCode = AccessDenied`
**When:** the row is rendered
**Then:** the row is red and Status shows `failed: AccessDenied`.

### Story: Error row for a non-root caller

**Given:** an event from IAM user `bob` with
`errorCode = AccessDenied`
**When:** rendered
**Then:** the row is red and Status shows `failed: AccessDenied`.

### Story: Root read without an error

**Given:** a `DescribeInstances` event with
`userIdentity.type = Root` and no error
**When:** rendered
**Then:** the row is yellow and Status shows
`root account activity`.

### Story: Cross-account read

**Given:** a read event where `recipientAccountId = 111111111111` and
`userIdentity.accountId = 222222222222`, with no error
**When:** rendered
**Then:** the row is yellow and Status shows `cross-account access`.

### Story: Service event in the same account

**Given:** an event with `eventType = AwsServiceEvent` from
`ec2.amazonaws.com`, no error, same account
**When:** rendered
**Then:** the row is dim and Status shows `routine event`.

### Story: Plain successful read

**Given:** a successful `DescribeInstances` event from `bob` in
account `111111111111` against account `111111111111`
**When:** rendered
**Then:** the row is dim and Status shows `routine event`. No
CloudTrail row is green.

### Story: Cross-account outranks the service-event default

**Given:** an event with `eventType = AwsServiceEvent` AND
`recipientAccountId != userIdentity.accountId`, no error
**When:** rendered
**Then:** the row is yellow and Status shows `cross-account access`,
not dim `routine event`.

**AWS comparison:**

```
aws cloudtrail lookup-events --lookup-attributes AttributeKey=Username,AttributeValue=Root
```

Expected fields visible: a yellow row (`cross-account access`, a warning);
ACTOR shows the counterparty account ID as a `<account-id>/` prefix.

---

## 4. ACTOR rendering for each userIdentity type

ACTOR has the colour of its row; it has no colour of its own.

### Story: IAM user actor

**Given:** `userIdentity.type = IAMUser`, `userName = bob`
**When:** rendered
**Then:** ACTOR shows `bob`.

### Story: Root actor

**Given:** `userIdentity.type = Root`
**When:** rendered
**Then:** ACTOR shows `ROOT`.

### Story: Assumed role actor

**Given:** `userIdentity.type = AssumedRole`,
`sessionContext.sessionIssuer.userName = KarpenterNodeRole`, and
`userIdentity.arn` ending `assumed-role/KarpenterNodeRole/k-1759`
**When:** rendered
**Then:** ACTOR shows `KarpenterNodeRole/k-1759`.

### Story: SSO user actor

**Given:** `userIdentity.type = AssumedRole` from an IAM Identity
Center role, `sessionIssuer.userName = AWSReservedSSO_AdminAccess_0123abcd`,
and session name `alice@corp`
**When:** rendered
**Then:** ACTOR shows `AWSReservedSSO_AdminAccess_0123abcd/alice@corp`,
cut at the column width.

### Story: AWS service principal actor

**Given:** `userIdentity.type = AWSService`,
`invokedBy = ec2.amazonaws.com`
**When:** rendered
**Then:** ACTOR shows `ec2.amazonaws.com`.

### Story: Cross-account principal actor

**Given:** IAM user `carol` with `userIdentity.accountId = 222222222222`
while `recipientAccountId = 111111111111`
**When:** rendered
**Then:** ACTOR shows `222222222222/carol`.

### Story: Federated user actor

**Given:** `userIdentity.type = FederatedUser` with
`principalId = 111111111111:dave`
**When:** rendered
**Then:** ACTOR shows `111111111111:dave`.

**AWS comparison:**

```
aws cloudtrail lookup-events --lookup-attributes AttributeKey=Username,AttributeValue=bob
```

Expected fields visible: ACTOR.

---

## 5. ORIGIN parsing

ORIGIN is one of `Console`, `CLI`, `SDK`, `Service`, `TF`, `Boto`,
`Browser`, `VPCE`, or empty (`computeCTOrigin`). It has the colour of
its row.

### Story: Console origin

**Given:** `sessionCredentialFromConsole = true`, or a `userAgent`
that contains `console`
**When:** rendered
**Then:** ORIGIN shows `Console`.

### Story: CLI origin

**Given:** `userAgent` contains `aws-cli/`
**When:** rendered
**Then:** ORIGIN shows `CLI`.

### Story: SDK and Boto origins

**Given:** `userAgent` is `aws-sdk-go/1.44.0`, or
`Boto3/1.28.0 Python/3.11`
**When:** rendered
**Then:** ORIGIN shows `SDK` for the Go SDK and `Boto` for Boto3.

### Story: Service origin

**Given:** an empty `userAgent` on an `AwsServiceEvent` or on a
`userIdentity.type = AWSService` event, or a `userAgent` that
contains `amazonaws.com`
**When:** rendered
**Then:** ORIGIN shows `Service`.

**AWS comparison:**

```
aws cloudtrail lookup-events
```

Expected fields visible: ORIGIN derived from each event's
`userAgent` field.

---

## 6. TARGET extraction (never blank)

TARGET is the first row of the detail view's TARGET section
(`ctevent.ExtractTarget`). An ARN is shown without its
`arn:<partition>:<service>:<region>:<account>:` prefix; an ARN from
another account keeps its account as a `<account>:` prefix.

### Story: EC2 instance target from resources[]

**Given:** an event with `resources = [{type: AWS::EC2::Instance,
ARN: arn:aws:ec2:us-east-1:111111111111:instance/i-0f1e2d3c4b5a69788}]`
and `recipientAccountId = 111111111111`
**When:** rendered
**Then:** TARGET shows `instance/i-0f1e2d3c4b5a69788`.

### Story: Several resources

**Given:** an event that lists three resources
**When:** rendered
**Then:** TARGET shows the first one followed by `+2 more` (for example `instance/i-0aaa +2 more`).

### Story: Insight target fallback

**Given:** an Insight event `ApiCallRateInsight` with baseline
average 10 and insight average 42
**When:** rendered
**Then:** TARGET shows `ApiCallRateInsight ×4.2`.

### Story: NetworkActivity target fallback

**Given:** a NetworkActivity event with
`vpcEndpointId = vpce-0fab12` and `eventSource = s3.amazonaws.com`
**When:** rendered
**Then:** TARGET shows `vpce-0fab12 → s3`.

### Story: AwsServiceEvent target fallback

**Given:** a service-emitted event from `kms.amazonaws.com` with no
`resources[]`
**When:** rendered
**Then:** TARGET shows `kms.amazonaws.com`.

### Story: Management event without resources renders (none)

**Given:** a `ListBuckets` event with no `resources[]` and no
fallback applies
**When:** rendered
**Then:** TARGET shows `(none)`. TARGET is never the empty
string.

**AWS comparison:**

```
aws cloudtrail lookup-events --lookup-attributes AttributeKey=ResourceName,AttributeValue=i-0f1e2d3c4b5a69788
```

Expected fields visible: TARGET.

---

## 7. OUTCOME column

OUTCOME has the colour of its row.

### Story: Successful event shows OK

**Given:** an event with no `errorCode`
**When:** rendered
**Then:** OUTCOME shows `OK`.

### Story: Failed event shows the error code

**Given:** an event with `errorCode = AccessDenied`
**When:** rendered
**Then:** OUTCOME shows `AccessDenied`, and the row is red with Status
`failed: AccessDenied`.

### Story: UnauthorizedOperation is cut at the column width

**Given:** a `CreateFleet` event with
`errorCode = UnauthorizedOperation`
**When:** rendered
**Then:** OUTCOME shows `UnauthorizedOperation` cut to 14 columns,
and the row is red.

### Story: Insight events show OK

**Given:** an Insight event with no `errorCode`
**When:** rendered
**Then:** OUTCOME shows `OK`. The Insight state (`Start`, `End`) is in
the detail view, not in OUTCOME.

**AWS comparison:**

```
aws cloudtrail lookup-events --lookup-attributes AttributeKey=ReadOnly,AttributeValue=false
```

Expected fields visible: OUTCOME.

---

## 8. Default sort

### Story: Newest first by default

**Given:** the user opens `:ct-events`
**When:** the page loads
**Then:** rows are ordered TIME descending — the newest event is
at row 1, the oldest is at the bottom.

### Story: Column sort keys

**Given:** the cursor is on the list and the current sort is
TIME desc
**When:** the user presses a column digit, e.g. `6` (EVENT)
**Then:** the list sorts by that column ascending; pressing `6`
again reverses it. `2` sorts by TIME.

**AWS comparison:**

```
aws cloudtrail lookup-events --max-results 25
```

The CloudTrail API returns events in reverse chronological
order; a9s preserves this ordering for the default view.

---

## 9. Filter (`/`)

The filter is a case-insensitive substring match over the row's ID,
event name, every visible cell, the stored severity tier, and the
Status phrase.

### Story: Filter on failures

**Given:** the user presses `/` and types `failed`
**When:** the filter is applied
**Then:** only rows whose Status reads `failed: <error>` (or whose
other cells contain `failed`) remain. The frame title shows
`ct-events(N/114)` and the header shows `/failed`.

### Story: Filter matches across visible columns

**Given:** the user types `/i-0f1e2d3c`
**When:** filter applies
**Then:** rows whose TARGET contains the EC2 instance ID are
shown.

### Story: Filter matches actor substring

**Given:** the user types `/bob`
**When:** filter applies
**Then:** all rows whose ACTOR contains `bob` are shown.

### Story: No sigils, no shortcuts

**Given:** the user types `/root`
**When:** filter applies
**Then:** the matcher treats it as a literal substring. It matches
rows whose ACTOR is `ROOT` and rows whose Status is
`root account activity`. There is no special `/root` shortcut.

### Story: Esc clears the filter

**Given:** an active filter `bob`
**When:** the user presses `esc`
**Then:** the filter is cleared and all loaded events are
visible again.

**AWS comparison:**

```
aws cloudtrail lookup-events --lookup-attributes AttributeKey=Username,AttributeValue=bob
```

Note: a9s filter is client-side over the loaded pages; for
authoritative principal pivots use the detail view's right
column.

---

## 10. Navigation — enter opens detail

### Story: Enter opens the detail view for the highlighted row

**Given:** the cursor is on a row whose event is
`TerminateInstances` against `i-0f1e2d3c4b5a69788`
**When:** the user presses `enter`
**Then:** the CloudTrail event detail view opens for that
specific event, with the same time, actor, and event name shown in
the list row.

### Story: Esc returns to the list with cursor preserved

**Given:** the user is in the detail view of an event opened
from row 7
**When:** the user presses `esc`
**Then:** the list view is restored with the cursor still on
row 7.

**AWS comparison:**

```
aws cloudtrail lookup-events --lookup-attributes AttributeKey=EventName,AttributeValue=TerminateInstances
```

---

## 11. Help screen additions

### Story: Help shows the verb-glyph legend

**Given:** the user is on the ct-events list view
**When:** the user presses `?`
**Then:** the help view includes a "CloudTrail Events Legend" with a
VERB GLYPHS section: `R` dim, `W` bold yellow, `D` bold red, and
`S`, `I`, `N`, `?` dim, each with its meaning.

### Story: Help shows the severity tiers

**Given:** the user opens help from the ct-events list
**When:** the legend renders
**Then:** a SEVERITY TIERS section lists `ct-info` (dim, routine
reads), `ct-attention` (yellow: writes, ROOT, sensitive reads,
cross-account), and `ct-danger` (red: destructive calls or
failures).

### Story: Legend is scoped to ct-events

**Given:** the user opens help from any non-ct-events list view
(e.g. EC2)
**When:** help renders
**Then:** the CloudTrail legend section is NOT shown.

### Story: Any key closes help

**Given:** the help view is open with the legend visible
**When:** the user presses any key
**Then:** help closes and the ct-events list is restored.

---

## 12. Key bindings and bottom border

### Story: Bottom border lists the list keys

**Given:** the ct-events list view is open from the main menu
**When:** the frame is rendered
**Then:** the key hints are `y` YAML, `J` JSON, `o` Open, `ctrl+r`
Refresh, `ctrl+z` Only !, and `m` More while another page exists.
A list opened from a related panel also shows `esc` Back first. There is no `t` hint: ct-events has no CloudTrail key of its
own.

### Story: No duplicated helper bars

**Given:** the list is rendered
**When:** inspected
**Then:** the key hint line appears exactly once — embedded in
the bottom border — and there is no separate footer bar.

### Story: Esc exits the list view

**Given:** the user is on the ct-events list with no active
filter
**When:** the user presses `esc`
**Then:** the view returns to the main menu.

### Story: Filter input shows in the header

**Given:** the user has typed `/failed`
**When:** the filter input is active
**Then:** the right side of the header shows `/failed`.

---

## 13. Narrow terminals

### Story: Leftmost columns stay, the rest scroll

**Given:** the terminal is narrower than the total column width
**When:** the list re-renders
**Then:** the leftmost columns that fit are shown, starting with V,
TIME, and Status. `h` and `l` scroll the column window to reveal the
others. Column widths and the TIME format do not change with the
terminal width.

### Story: Below the minimum width

**Given:** the terminal is narrower than 60 columns
**When:** the list re-renders
**Then:** the screen shows `Terminal too narrow (min 60 columns)`.

---

## 14. Empty state

### Story: No events returned

**Given:** the CloudTrail lookup returns zero events
**When:** the list view loads
**Then:** the frame title shows `ct-events(0)` and the frame shows
`No resources found`.

### Story: Empty state still allows esc to exit

**Given:** the empty-state message is visible
**When:** the user presses `esc`
**Then:** the view returns to the main menu without error.

**AWS comparison:**

```
aws cloudtrail lookup-events --start-time 2030-01-01T00:00:00Z --end-time 2030-01-01T00:01:00Z
```

Expected: empty `Events: []` response.
