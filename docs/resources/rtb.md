---
shortName: rtb
name: Route Tables
awsApiRef: https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_RouteTable.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# rtb — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `rtb`
- **Display name**: Route Tables
- **AWS API reference**: <https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_RouteTable.html>
- **List API**: `DescribeRouteTables`
- **Describe API (if any)**: not used — Wave 1 only; `DescribeRouteTables` already returns the full `Routes[]`, `Associations[]`, and `Tags[]` needed for every signal and related-panel pivot.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `cfn`, `eni`, `igw`, `nat`, `subnet`, `tgw`, `vpc`, `vpce`, `ct-events`.

### `cfn`

- **Why related**: CloudFormation stack that created the route table — jump to the stack to see the template, parameters, and sibling resources managed alongside this RTB.
- **How discovered**: read `Tags[]` on the route table; match the value of the tag whose key is `aws:cloudformation:stack-name` against the already-loaded `cfn` list — a9s-devops: the `aws:cloudformation:*` tag set is applied automatically by CFN to every resource it creates, so this is the canonical cross-reference for IaC-provenance pivots.
- **Count shown**: unknown.

### `eni`

- **Why related**: ENI route targets (for example, a firewall/NVA appliance hop) — operator wants to inspect the target interface's state, SG, and owning instance.
- **How discovered**: read `Routes[].NetworkInterfaceId` on the route table; cross-reference the already-loaded `eni` list by `NetworkInterfaceId`.
- **Count shown**: unknown.

### `igw`

- **Why related**: Internet Gateway route targets — the default-route target for public subnets; operator pivots to confirm IGW attachment.
- **How discovered**: read `Routes[].GatewayId` on live routes, filter to values with the `igw-` prefix; cross-reference the already-loaded `igw` list by gateway ID. A blackhole route keeps the stale target id after the gateway is detached and is not counted, and its target field in the detail is not a link.
- **Count shown**: unknown.

### `nat`

- **Why related**: NAT Gateway route targets — default-route target for private subnets; operator pivots to confirm the NAT is `available` and to inspect its EIP.
- **How discovered**: read `Routes[].NatGatewayId` on live routes; cross-reference the already-loaded `nat` list by NAT gateway ID. A blackhole route keeps the stale target id after the NAT gateway is deleted and is not counted, and its target field in the detail is not a link.
- **Count shown**: unknown.

### `subnet`

- **Why related**: Explicitly-associated subnets — which subnets actually use this RTB (and, for the VPC main RTB, which subnets implicitly fall back to it).
- **How discovered**: read `Associations[].SubnetId` on the route table; cross-reference the already-loaded `subnet` list by subnet ID. (For the main RTB, `Associations[].Main==true` covers every subnet in the VPC that has no explicit association: AWS returns no `SubnetId` for an implicit association, so both ends read it through the one predicate that holds the VPC's subnets against the tables naming one explicitly.)
- **Count shown**: unknown.

### `tgw`

- **Why related**: Transit Gateway route targets — inter-VPC/on-prem hops; operator pivots to confirm TGW attachment and routes.
- **How discovered**: read `Routes[].TransitGatewayId` on live routes; cross-reference the already-loaded `tgw` list by transit gateway ID. A blackhole route keeps the stale target id after the attachment is deleted and is not counted, and its target field in the detail is not a link.
- **Count shown**: unknown.

### `vpc`

- **Why related**: Parent VPC — the route table belongs to exactly one VPC; the operator pivots for VPC-level context (CIDR, flow logs, siblings).
- **How discovered**: read `VpcId` on the route table; cross-reference the already-loaded `vpc` list by VPC ID.
- **Count shown**: unknown.

### `vpce`

- **Why related**: Gateway-endpoint routes (S3 and DynamoDB gateway endpoints) attach to route tables by adding prefix-list routes; operator pivots to confirm endpoint state and policy.
- **How discovered**: read `Routes[].GatewayId` on the route table, filter to values with the `vpce-` prefix (gateway endpoints appear as a gateway target on the route); cross-reference the already-loaded `vpce` list by endpoint ID.
- **Count shown**: unknown.

### `ct-events`

- Universal pivot — applies to every registered type; see `docs/related-resources.md` §Policy.
- **Why related**: Audit trail for route changes (CreateRoute, DeleteRoute, ReplaceRoute, AssociateRouteTable, etc.) — explains "who changed what, when" on this RTB.
- **How discovered**: call the CloudTrail `LookupEvents` API filtered by the route table ID.
- **Count shown**: unknown.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeRouteTables](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_DescribeRouteTables.html)

Transcribed from `docs/attention-signals.md § Signals § NETWORKING` row `rtb`.

### 3.1 Wave 1 — zero extra API calls

- **Signal**: `Routes[].State == blackhole` — at least one route in the table has a dead target (gateway detached, NAT deleted, ENI gone, peering torn down).
  - **State bucket**: Broken.
  - **How obtained**: `DescribeRouteTables` response — inspect each `Route.State` on every `RouteTable.Routes[]`.

- **Signal**: `Associations[]` contains no entries AND the route table is not the VPC main RTB (`Associations[].Main != true`) — orphan route table that no subnet and no gateway uses.
  - **State bucket**: Warning.
  - **How obtained**: `DescribeRouteTables` response — inspect `RouteTable.Associations[]` (length, and `Main` flag on each association).

### 3.2 Wave 2 — bounded extra API calls

No Wave 2 signals.

### 3.3 Wave 3 — OUT OF SCOPE

Nothing is recorded out of scope for `rtb`. There is nothing to copy.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `rtb`: Wave 1 issue-colored rows only — this type registers no Wave 2 enricher, so nothing else bumps the count.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `Routes[].State == blackhole` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `blackhole route (target deleted)` |
| no associations AND not VPC main | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `no subnet associations` |

Rules for filling list and detail text:

- Banned words (internal jargon must never appear here): `Wave 1`, `Wave 2`, `Wave 3`, `finding`, `enrichment`, `probe`, `truncated`, `lower bound`, `bucket`, `severity`.
- A bare state keyword (`DORMANT`, `stopped`, `available`, `failed`) in the List text column is not acceptable. Pair it with the cause, or put the cause in the adjacent description column. Tests will assert the cause is present.
- For signals that legitimately have no operator-actionable cause (e.g. pure `Healthy`), you may omit the row from this table entirely; §3 still describes it.
- Keep the List text short enough to fit: ≤ 40 chars. The Detail cell quotes the finding's Detail constant verbatim, however long it is.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes — a red row with `blackhole route (target deleted)` tells the on-call exactly which route table has a dead hop, and a yellow row with `no subnet associations` flags an unused table for cleanup; both are self-explanatory in the list and operator can triage without opening detail.

## 5. Out of Scope

- All §3.3 Wave 3 signals (documented upstream as `None`; nothing to exclude here beyond the Wave-3 budget itself).
- Per-route propagation health, BGP state, or dynamic route churn — not available from `DescribeRouteTables` alone and would require VGW/Direct-Connect APIs.
- Route-target deep validation beyond `blackhole` state (e.g. IGW detached vs attached, NAT `failed` vs `available`) — those conditions surface on the target's own row (`igw`, `nat`) rather than being re-reported on the RTB.
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`docs/architecture.md` §"What is a9s?").

## 6. Citations

- Per-type contract row for `rtb` — `docs/related-resources.md` § Per-type contract table, row `rtb` (targets `cfn`, `ct-events`, `eni`, `igw`, `nat`, `subnet`, `tgw`, `vpc`, `vpce`).
- Per-target reasoning for `rtb` — `docs/related-resources.md` § `rtb` subsection (one-line rationale per target).
- `ct-events` as a universal pivot — `docs/related-resources.md` § Policy (applies to every registered type).
- The `rtb` signals — `docs/attention-signals.md § Signals § NETWORKING` row `rtb`.
- `RouteTable.Routes[]`, `RouteTable.Associations[]`, `RouteTable.VpcId`, `RouteTable.Tags` — `AWS SDK Go v2 — service/ec2/types.RouteTable § Routes, Associations, VpcId, Tags`.
- `Route.State == blackhole` semantics ("the route's target isn't available") — `AWS SDK Go v2 — service/ec2/types.Route § State` (godoc comment) and `AWS SDK Go v2 — service/ec2/types.RouteState` enum (`active`, `blackhole`, `filtered`).
- `Route.GatewayId`, `Route.NatGatewayId`, `Route.TransitGatewayId`, `Route.NetworkInterfaceId` as target fields for `igw`/`nat`/`tgw`/`eni`/`vpce` discovery — `AWS SDK Go v2 — service/ec2/types.Route § GatewayId, NatGatewayId, TransitGatewayId, NetworkInterfaceId`.
- `RouteTableAssociation.SubnetId` and `RouteTableAssociation.Main` as the subnet-pivot and main-RTB flag — `AWS SDK Go v2 — service/ec2/types.RouteTableAssociation § SubnetId, Main`.
- `cfn` discovery via `aws:cloudformation:stack-name` tag — a9s-devops (2026-04-20): possible=yes, worth=yes. CloudFormation automatically stamps this tag on every managed resource; it is the canonical IaC-provenance pivot used throughout a9s and matches the pattern called out for `secrets` in `docs/related-resources.md` § `secrets` (`SecretListEntry.Tags["aws:cloudformation:stack-name"]`).
- `vpce` discovered via `Routes[].GatewayId` with `vpce-` prefix (gateway endpoints, not interface endpoints) — a9s-devops (2026-04-20): possible=yes, worth=yes. S3 and DynamoDB gateway endpoints install themselves as a route whose target is the `vpce-*` gateway ID; interface endpoints attach via ENI/DNS rather than a route and pivot from elsewhere.
- Read-only invariant — `docs/architecture.md` § "What is a9s?".
- Count-shown values left `unknown` — `docs/related-resources.md` § `rtb` and `docs/historical/analysis/enrichment-visibility.md` do not specify per-target count visibility for `rtb`; HOW decision deferred to a per-resource UX review rather than invented here.

<!-- BEGIN GENERATED: header -->
rtb — NETWORKING. Status key: `state` — the column naming it is the status column, and no fetcher writes it, so the cell is the finding phrase.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| rtb.route.blackhole | blackhole route (target deleted) | broken | wave1 | A route in this table points at a gateway or interface that no longer exists, so traffic matching it is dropped silently — from the instance's side it looks like a firewall problem. Repoint the route at a live target or remove it. |
| rtb.orphan-unassociated | no subnet associations | warn | wave1 | No subnet uses this route table, so the routes in it affect nothing; if it was meant to carry traffic somewhere, that traffic is following the main table instead. Associate the subnets it was written for, or delete it. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| subnet | Subnets | yes |
| nat | NAT Gateways | yes |
| igw | Internet Gateways | yes |
| cfn | CloudFormation | yes |
| vpc | VPC | yes |
| eni | Network Interfaces | no |
| tgw | Transit Gateways | yes |
| vpce | VPC Endpoints | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
