---
shortName: vpce
name: VPC Endpoints
awsApiRef: https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_VpcEndpoint.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# vpce — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `vpce`
- **Display name**: VPC Endpoints
- **AWS API reference**: <https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_VpcEndpoint.html>
- **List API**: `DescribeVpcEndpoints` (returns the full `VpcEndpoint` shape per endpoint, including `VpcEndpointId`, `VpcEndpointType` (`Interface` | `Gateway` | `GatewayLoadBalancer` | `Resource` | `ServiceNetwork`), `State` (sent lower-camel — `available`, `pendingAcceptance`, `failed` — not in the SDK enum constants' spelling), `VpcId`, `ServiceName`, `RouteTableIds[]`, `SubnetIds[]`, `Groups[].GroupId`, `NetworkInterfaceIds[]`, `DnsEntries[].{DnsName, HostedZoneId}`, `PrivateDnsEnabled`, `LastError.{Code, Message}`, `FailureReason`, `PolicyDocument`, `CreationTimestamp`, `Tags[]`).
- **Describe API (if any)**: not used. Wave 1 signals are sufficient; there is no per-endpoint Describe call in the Wave 2 budget (endpoint-policy semantic analysis and DNS-resolution probes are Wave 3 — see §3.3).

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `alarm`, `ct-events`, `eni`, `logs`, `r53`, `rtb`, `sg`, `subnet`, `vpc`.

### `alarm`

- **Why related**: CloudWatch alarms watching interface-endpoint connectivity and data volume (for example `AWS/PrivateLinkEndpoints` namespace: `ActiveConnections`, `BytesProcessed`, `PacketsDropped`). Operator pivots here when an endpoint is marked Available but consumers are getting timeouts, or when auditing what monitoring exists on a critical endpoint. — a9s-devops (2026-04-20): possible=yes, worth=yes. `AWS/PrivateLinkEndpoints` publishes per-endpoint metrics keyed by `VPC Endpoint Id`, and alarms written against that dimension are the standard operational signal.
- **How discovered**: Filter the already-loaded `alarm` list client-side where any entry in `MetricAlarm.Dimensions[]` has `Name=="VPC Endpoint Id"` (or legacy `VpcEndpointId`) and `Value==this.VpcEndpointId`. For `MetricAlarms` keyed by `Namespace==AWS/PrivateLinkEndpoints`. — a9s-devops (2026-04-20): possible=yes, worth=yes. Dimension-based scan of the already-loaded alarm list is the cheap path and mirrors how engineers actually find endpoint alarms.
- **Count shown**: yes (0 or more).

### `eni`

- **Why related**: For an interface endpoint, AWS provisions one ENI per subnet — these ENIs carry the private IPs that clients reach. Operator pivots here when DNS resolves the endpoint to an IP but connections time out (firewall at the ENI level), or when auditing which IPs a consumer is actually talking to.
- **How discovered**: Filter the already-loaded `eni` list where `NetworkInterface.NetworkInterfaceId` appears in `this.NetworkInterfaceIds[]` — direct FK from the endpoint to its ENIs.
- **Count shown**: yes (equal to the number of subnets the interface endpoint occupies; gateway endpoints have no ENIs).

### `logs`

- **Why related**: VPC flow logs in this VPC (or subnet-scoped flow logs for endpoint subnets) carry REJECT / ACCEPT records for traffic to the endpoint ENI's IPs — operator pivots here to answer "is traffic even reaching the endpoint, or is an NACL/SG dropping it before it gets there?". — a9s-devops (2026-04-20): possible=yes, worth=yes. Flow logs land in CloudWatch Logs groups (or S3), and an operator chasing "connection refused" wants a one-hop pivot from the endpoint to the log group.
- **How discovered**: Flow logs on the endpoint's VPC, subnets or network interfaces (`NetworkInterfaceIds`), from `DescribeFlowLogs` by `resource-id`, that deliver to CloudWatch Logs ([API_CreateFlowLogs](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_CreateFlowLogs.html)).
- **Count shown**: yes (0 or more log groups covering this endpoint's traffic).

### `r53`

- **Why related**: Private DNS for an interface endpoint is implemented as a Route 53 private hosted zone that AWS manages inside the VPC (`PrivateDnsEnabled==true`) — operator pivots here when service discovery is broken ("my resource resolves the public AWS IP, not the endpoint IP") to confirm the private zone is present and associated with this VPC.
- **How discovered**: call `route53:ListHostedZonesByVPC(VPCId=this.VpcId, VPCRegion=<region>)` — one call per endpoint — and look the returned `HostedZoneSummaries[].HostedZoneId` up in the `r53` list, whose first page is read when it is not loaded. A zone with `Owner.OwningService` is left out; one with another account in `Owner.OwningAccount` leaves a lower bound. The AWS-managed private zones backing endpoint DNS are VPC-associated, not in the account's `ListHostedZones` output, so the association list lives on this dedicated API rather than in the r53 cache. — a9s-devops (2026-04-20): possible=yes, worth=yes; one bounded call per detail open fits the checker budget.
- **Count shown**: yes (0 or more private zones associated with the endpoint's VPC).

### `rtb`

- **Why related**: For a Gateway endpoint (S3, DynamoDB), AWS injects a prefix-list route into each associated route table. Operator pivots here when "why can't my private subnet reach S3?" — the answer is almost always "the gateway endpoint is not attached to that subnet's route table." Also the pivot when a blackhole route is the surviving ghost of a deleted endpoint.
- **How discovered**: Direct field: `VpcEndpoint.RouteTableIds[]` gives the IDs of route tables wired to this gateway endpoint. Filter the already-loaded `rtb` list by `RouteTable.RouteTableId` membership in this set. — a9s-devops (2026-04-20): possible=yes, worth=yes. `RouteTableIds[]` is on every `DescribeVpcEndpoints` response for `Gateway` endpoints.
- **Count shown**: yes (0 for interface endpoints; 1+ for gateway endpoints).

### `sg`

- **Why related**: For an interface endpoint, the attached security groups govern inbound TLS (typically 443) to the endpoint ENIs. Operator pivots here when a consumer is getting connection-refused or timeouts through the endpoint — the cause is almost always an SG that doesn't allow the consumer's CIDR on 443.
- **How discovered**: Direct field: `VpcEndpoint.Groups[].GroupId` gives the IDs of security groups on the endpoint ENIs. Filter the already-loaded `sg` list by `SecurityGroup.GroupId` membership in this set. — a9s-devops (2026-04-20): possible=yes, worth=yes. `Groups[].GroupId` is on every `DescribeVpcEndpoints` response for interface endpoints.
- **Count shown**: yes (0 for gateway endpoints; 1+ for interface endpoints).

### `subnet`

- **Why related**: For an interface endpoint, one ENI is provisioned per subnet listed on the endpoint — operator pivots here to confirm the endpoint covers every AZ the consumer workload runs in, and to spot single-AZ endpoints feeding a multi-AZ workload (availability risk).
- **How discovered**: Direct field: `VpcEndpoint.SubnetIds[]` gives the subnet IDs for this interface endpoint. Filter the already-loaded `subnet` list by `Subnet.SubnetId` membership in this set. — a9s-devops (2026-04-20): possible=yes, worth=yes. `SubnetIds[]` is on every `DescribeVpcEndpoints` response for interface endpoints.
- **Count shown**: yes (0 for gateway endpoints; 1+ for interface endpoints).

### `vpc`

- **Why related**: The parent VPC this endpoint belongs to — operator pivots up one level to see sibling networking resources (route tables, subnets, flow logs) and to confirm the endpoint is in the VPC they think it is.
- **How discovered**: Direct field: `VpcEndpoint.VpcId`. Open the matching entry in the already-loaded `vpc` list. — a9s-devops (2026-04-20): possible=yes, worth=yes. `VpcId` is on every `DescribeVpcEndpoints` response.
- **Count shown**: yes (always 1).

### `ct-events`

- **Why related**: Audit trail for endpoint lifecycle and configuration changes — universal pivot for "who deleted / modified / accepted this endpoint, and when?". Typical CloudTrail event names: `CreateVpcEndpoint`, `DeleteVpcEndpoints`, `ModifyVpcEndpoint`, `AcceptVpcEndpointConnections`, `RejectVpcEndpointConnections`.
- **How discovered**: Call CloudTrail `LookupEvents` filtered by `ResourceName==this.VpcEndpointId` (and/or event-name filter on the names above). Universal pivot — applies to every registered type; see `docs/related-resources.md` § Policy.
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeVpcEndpoints](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_DescribeVpcEndpoints.html)

Transcribed from `docs/attention-signals.md § Signals § NETWORKING` row `vpce`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

- **Signal**: `State == pendingAcceptance` → Warning.
  - **State bucket**: Warning.
  - **How obtained**: `State` field on the list-response endpoint (producer hasn't accepted the consumer's PrivateLink request yet).

- **Signal**: `State == pending` → Warning.
  - **State bucket**: Warning.
  - **How obtained**: `State` field on the list-response endpoint (endpoint is provisioning).

- **Signal**: `State == deleting` → Warning.
  - **State bucket**: Warning.
  - **How obtained**: `State` field on the list-response endpoint.

- **Signal**: `State == failed` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `State` field on the list-response endpoint; surface `LastError.Code` + `LastError.Message` as the cause.

- **Signal**: `State == rejected` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `State` field on the list-response endpoint (producer rejected the consumer's PrivateLink request).

- **Signal**: `State == expired` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `State` field on the list-response endpoint.

- **Signal**: `State == partial` → Broken.
  - **State bucket**: Broken.
  - **How obtained**: `State` field on the list-response endpoint (interface endpoint with some AZ ENIs failed to provision — subset of expected ENIs came up).

- **Signal**: `PolicyDocument` grants a wildcard action — `*` or a service-wide `s3:*` — to a wildcard principal with no restrictive condition (not on a deleting/deleted endpoint).
  - **Restrictive condition**: a condition scopes the grant only when it compares a scoping key with fixed values: a value with `*`, `?` or a policy variable (`arn:aws:iam::123456789012:role/app-*`) scopes nobody, and an `aws:SourceIp` range broader than /8 (IPv4) or /32 (IPv6) does not either.
  - **Explicit Deny**: a Deny statement that takes the grant from every caller on every granted resource clears the signal, and so do Deny statements that together fence both AWS service principals and every other caller to an account, organisation, VPC endpoint, address range or the principals a NotPrincipal block names. A conditional Deny that spares AWS service principals, or that names only part of the granted resources, does not clear it and is shown in the `Deny when` row. A condition that holds for a request without the key (a `ForAllValues:` operator) scopes nobody; one that names the resource being called (`aws:ResourceAccount`, `aws:ResourceOrgID`, `aws:ResourceOrgPaths`, `s3:ResourceAccount`) scopes the endpoint to those resources.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `PolicyDocument` does not parse, so whether the endpoint is open cannot be judged (not on a deleting/deleted endpoint).
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `State == deleted` → Dim.
  - **State bucket**: Dim.
  - **How obtained**: `State` field on the list-response endpoint.

- **Signal**: `State` outside the documented list.
  - **State bucket**: Warning. The row shows the value AWS reported.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

No Wave 2 signals.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: Endpoint policy analysis — parse `PolicyDocument` and detect policies that are over-broad (`Effect: Allow, Principal: *, Action: *, Resource: *`) or that contradict their referenced bucket/table policies. Requires JSON policy evaluation and cross-resource correlation that is out of the Wave 2 budget.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `vpce`: Wave 1 issue-colored rows only — this type registers no Wave 2 enricher, so nothing else bumps the count.
<!-- END GENERATED: badge -->

One row per §3 signal (Healthy case omitted per rule):

Lifecycle findings render their phrase only — the state IS the whole fact, and a Detail
sentence would restate it. Their S5 cell reads `—`.

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `State == pendingAcceptance` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `pending acceptance` |
| `State == pending` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `pending` |
| `State == deleting` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `deleting` |
| `State == failed` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `failed` |
| `State == rejected` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `rejected` |
| `State == expired` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `expired` |
| `State == partial` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `partial` |
| One `PolicyDocument` statement grants a wildcard action — `*` or a service-wide `s3:*` — on `Resource: "*"` to a wildcard principal with no restrictive condition (not on a deleting/deleted endpoint) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `endpoint policy open to anyone` |
| `PolicyDocument` does not parse (not on a deleting/deleted endpoint) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `endpoint policy not inspected` |
| `State == deleted` | 1 | Dim | n/a | S2, S4 | `deleted` |
| `State` outside the documented list | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<state> (unrecognised)` |

A `PolicyDocument` that does not parse never reads as scoped: the row reads `endpoint policy not inspected` in yellow, and no `endpoint policy open to anyone` signal is raised for it.

Note: S4 cells pair the state with a cause per the "state keywords are not explanations" rule; bare `Pending` or `Failed` would be insufficient. When `LastError.Message` is present for a `Failed` row, it replaces the generic `failed` cause at render time. Truncate `LastError.Message` at 40 chars for the list view — the full sentence is available in the detail view's field block (which is always rendered for any resource and is not an S5 enrichment line).

## 4.1 UX review (two sentences)

At 3am, glancing at the list, a red vpce row reading `failed`, `rejected`, `expired` or `partial` tells the operator the endpoint is down, and detail carries the AWS error message that says why; a yellow row reading `pending acceptance` points them at the owner who has not accepted yet. A yellow `endpoint policy open to anyone` row says the endpoint is still on the open policy AWS supplies by default. All problem rows are self-explanatory in the list — operator can triage without opening detail.

## 4.2 Detail Page

The detail also shows `LastError` and `DnsEntries` from `DescribeVpcEndpoints`: why the endpoint failed, and the names a client uses. No read.

## 5. Out of Scope

- Wave 3 endpoint-policy semantics beyond the wildcard-principal/wildcard-action case now covered in §4.
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` § "What is a9s?").
- `PrivateDnsEnabled==false` on an interface endpoint — surfacing this as a Warning would be presumptuous: private-DNS-off is a deliberate choice for services with conflicting names, not a misconfiguration. — a9s-devops (2026-04-20): possible=yes, worth=no. Show it as a field in the detail view, not as an attention signal.
- CloudWatch `AWS/PrivateLinkEndpoints` metrics (`PacketsDropped`, `BytesProcessed`) per endpoint. Exceeds the Wave 2 budget (one GetMetricStatistics call per endpoint per dimension) and operators reach these via `alarm` pivots instead. — a9s-devops (2026-04-20): possible=yes, worth=no (for Wave 2). Handled out-of-band via CloudWatch alarm integration.
- DNS resolution probe ("does `com.amazonaws.<region>.s3` resolve from inside this VPC?") — a9s does not dial into the VPC. — a9s-devops (2026-04-20): possible=no from outside the VPC, worth=n/a.
- `DescribeVpcEndpointServicePermissions` / `DescribeVpcEndpointConnections` — producer-side views of PrivateLink connections. Not registered as an a9s resource type; outside this spec's scope.
- Endpoint `PolicyDocument` rendered as a parsed-tree surface. Show the raw document in the detail view's field block; semantic analysis belongs in Security Hub / IAM Access Analyzer, not a9s.
- Per-endpoint CloudTrail data events for S3 gateway endpoints (who accessed which bucket through this endpoint). Routed through the `trail` / `ct-events` resources, not through `vpce`.

## 6. Citations

- `shortName`, display name and the `vpce` signals (`State` bucket mapping, `LastError`, `NetworkInterfaceIds`, `RouteTableIds` rules) — `docs/attention-signals.md § Signals § NETWORKING` row `vpce`; list API — `core/aws/vpce.go`.
- AWS API reference URL, related targets list — `docs/related-resources.md` § Per-type contract row for `vpce` and § `vpce` narrative block.
- Read-only invariant — `docs/architecture.md` § "What is a9s?".
- `VpcEndpoint.VpcEndpointId`, `VpcEndpointType`, `State`, `VpcId`, `ServiceName`, `RouteTableIds`, `SubnetIds`, `Groups[].GroupId`, `NetworkInterfaceIds`, `DnsEntries[].{DnsName, HostedZoneId}`, `PrivateDnsEnabled`, `LastError.{Code, Message}`, `FailureReason`, `PolicyDocument`, `CreationTimestamp`, `Tags` field names — `AWS SDK Go v2 — service/ec2/types.VpcEndpoint`.
- `State` values as `DescribeVpcEndpoints` sends them (`pendingAcceptance`, `pending`, `available`, `deleting`, `deleted`, `rejected`, `failed`, `expired`, `partial`) — live read-only accounts (2026-09-23); the SDK enum `AWS SDK Go v2 — service/ec2/types.State` (`StatePendingAcceptance`, `StatePending`, …) spells them capitalised (`PendingAcceptance`, `Pending`, …), a spelling the wire never carries.
- `VpcEndpointType` enum values (`Interface`, `Gateway`, `GatewayLoadBalancer`, `Resource`, `ServiceNetwork`) — `AWS SDK Go v2 — service/ec2/types.VpcEndpointType`.
- `LastError.{Code, Message}` shape — `AWS SDK Go v2 — service/ec2/types.LastError § Code, Message`.
- `SecurityGroupIdentifier.GroupId` for the `sg` cross-reference — `AWS SDK Go v2 — service/ec2/types.SecurityGroupIdentifier § GroupId`.
- `DnsEntry.{DnsName, HostedZoneId}` shape (detail-view field block) — `AWS SDK Go v2 — service/ec2/types.DnsEntry § DnsName, HostedZoneId`.
- `ct-events` as universal pivot — `docs/related-resources.md` § Policy.
- CloudTrail event-name filter (`CreateVpcEndpoint`, `DeleteVpcEndpoints`, `ModifyVpcEndpoint`, `AcceptVpcEndpointConnections`, `RejectVpcEndpointConnections`) — `a9s-devops (2026-04-20): possible=yes (CloudTrail records all endpoint management-plane calls), worth=yes. These event names are the filter operators run when investigating endpoint lifecycle and PrivateLink connection decisions.`
- `acm` budget exclusion — `docs/related-resources.md` § Explicitly excluded.
- `alarm` discovery via dimension-scan on `VPC Endpoint Id` — `a9s-devops (2026-04-20): possible=yes, worth=yes. AWS/PrivateLinkEndpoints publishes per-endpoint metrics; dimension-based scan of the already-loaded alarm list is the cheap path.`
- `cf` budget exclusion — `docs/related-resources.md` § Explicitly excluded.
- `eni`, `rtb`, `sg`, `subnet`, `vpc` discovered via direct FK fields on `VpcEndpoint` (`NetworkInterfaceIds`, `RouteTableIds`, `Groups[].GroupId`, `SubnetIds`, `VpcId`) — `a9s-devops (2026-04-20): possible=yes, worth=yes. These are first-class FKs on every DescribeVpcEndpoints response and are the standard operator pivots.`
- `logs` discovery via reuse of the vpc-level `DescribeFlowLogs` cache, matching on `ResourceId == this.VpcId` or subnet IDs — `a9s-devops (2026-04-20): possible=yes, worth=yes. Reuses an existing account-wide Wave 2 call from the vpc spec; no new AWS call for the vpce pivot.`
- `r53` discovery via `route53:ListHostedZonesByVPC` per endpoint (keyed by `VpcId`) — `a9s-devops (2026-04-20): possible=yes, worth=yes. The VPC-associated private zones are not in the account hosted-zone cache; the dedicated API is one bounded call per endpoint.`
- `s3` budget exclusion — `docs/related-resources.md` § Explicitly excluded.
- `tg` budget exclusion — `docs/related-resources.md` § Explicitly excluded.
- `waf` budget exclusion — `docs/related-resources.md` § Explicitly excluded.
- Truncation of `LastError.Message` at 40 chars for S4 — `a9s-devops (2026-04-20): possible=yes, worth=yes. AWS error messages exceed 40 chars regularly; truncation preserves the identity/state columns and the full message is still in the detail field block.`
- `PrivateDnsEnabled==false` not a signal — `a9s-devops (2026-04-20): possible=yes, worth=no. Deliberate configuration choice for services with DNS conflicts, not a misconfiguration.`
- CloudWatch Wave 3 metrics rationale — `a9s-devops (2026-04-20): possible=yes, worth=no for Wave 2. Per-endpoint GetMetricStatistics exceeds the Wave 2 budget; alarm pivot covers the operational path.`
- DNS-probe out-of-scope — `a9s-devops (2026-04-20): possible=no, worth=n/a. a9s does not dial into the VPC.`
- Wave 1 `State` bucket mapping, `LastError`, `NetworkInterfaceIds==[]`, `RouteTableIds==[]` rules — `docs/attention-signals.md § Signals § NETWORKING` row `vpce`.
- Wave 3 endpoint-policy analysis out-of-scope — `docs/attention-signals.md § Not yet implemented`.

<!-- BEGIN GENERATED: header -->
vpce — NETWORKING. Status key: `state` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| vpce.state.unrecognised | <state> (unrecognised) | warn | wave1 | AWS reports an endpoint state a9s does not recognise, so a9s cannot tell whether the service is reachable through it. Check it in the AWS console before relying on it. |
| vpce.state.pending_acceptance | pending acceptance | warn | wave1 | The endpoint is waiting for the service owner to accept the connection, so it carries no traffic and callers see timeouts. Ask the service's owner to accept the request. |
| vpce.state.pending | pending | warn | wave1 | The endpoint is still being set up, so its interfaces or route entries are not in place and the service is not reachable through it yet. Wait for it to become available. |
| vpce.state.deleting | deleting | warn | wave1 | The endpoint is being removed, and traffic that used it falls back to whatever other path exists — usually none, for a private-only service. Confirm nothing still depends on it. |
| vpce.state.failed | failed | broken | wave1 | The endpoint could not be created, so the service it was meant to reach privately is unreachable from this VPC. Check the subnets, the security groups and the service name, then create it again. |
| vpce.state.rejected | rejected | broken | wave1 | The service owner refused this connection, so the endpoint exists and carries nothing. Sort out access with the owning account before recreating it. |
| vpce.state.expired | expired | broken | wave1 | The connection request was never answered and has lapsed, so the endpoint is dead and its traffic has nowhere to go. Delete it, and raise a new request once the service owner is ready to accept. |
| vpce.state.partial | partial | broken | wave1 | The endpoint works in only some of the Availability Zones it was created for, so traffic from the others fails while the endpoint itself looks present. Check which subnets are missing an interface, and whether the service is offered in those zones. |
| vpce.state.deleted | deleted | dim | wave1 | — |
| vpce.policy-open | endpoint policy open to anyone | warn | wave1 | The endpoint policy allows any principal, so anyone can use this endpoint, depending on the actions allowed. Replace the wildcard principal with the accounts or roles that need it, or add a condition that requires the caller's account or ARN to equal one you expect; a condition that only says whether a key is set scopes nothing. |
| vpce.policy-not-inspected | endpoint policy not inspected | warn | wave1 | The endpoint policy document AWS returned does not parse, so a9s cannot say whether it opens this endpoint to anyone. Read the document in the detail view and judge its grants by hand. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| subnet | Subnets | no |
| sg | Security Groups | no |
| rtb | Route Tables | no |
| eni | Network Interfaces | no |
| vpc | VPC | no |
| alarm | CloudWatch Alarms | yes |
| logs | Log Groups | yes |
| r53 | Route 53 Zones | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
