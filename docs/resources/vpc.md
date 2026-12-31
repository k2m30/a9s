---
shortName: vpc
name: VPCs
awsApiRef: https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_Vpc.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# vpc — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `vpc`
- **Display name**: VPCs
- **AWS API reference**: <https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_Vpc.html>
- **List API**: `DescribeVpcs` (returns the full `Vpc` shape per VPC, including `VpcId`, `State`, `CidrBlock`, `IsDefault`, `OwnerId`, `DhcpOptionsId`, `InstanceTenancy`, `CidrBlockAssociationSet[]`, `Ipv6CidrBlockAssociationSet[]`, and `Tags[]`).
- **Describe API (if any)**: not used for Wave 1 — list response already carries everything needed. Wave 2 uses `DescribeFlowLogs` (account-wide, client-side filter by `ResourceType=VPC`), not a per-VPC Describe call.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `cfn`, `ec2`, `elb`, `eni`, `igw`, `nat`, `rtb`, `sg`, `subnet`, `tgw`, `vpce`, `ct-events`.

### `cfn`

- **Why related**: The CloudFormation stack that created this VPC — operator's first pivot for "who owns this network and where is it declared in IaC?". Also the path to see the full set of resources the stack manages if a VPC change is in flight.
- **How discovered**: Read the `aws:cloudformation:stack-name` tag from this VPC's `Tags[]` (AWS writes it automatically on any resource created by a stack); open the matching entry in the already-loaded `cfn` list by `StackName`. No extra AWS call needed when the tag is present. — a9s-devops (2026-04-20): possible=yes (CloudFormation stamps the `aws:cloudformation:stack-name` tag on every resource it creates, including VPCs), worth=yes. Tag-based lookup is the standard IaC-ownership pivot — `DescribeStackResources` per VPC works too but costs one API call and is only needed when the tag is stripped.
- **Count shown**: yes (0 or 1 — a VPC belongs to at most one stack).

### `ec2`

- **Why related**: EC2 instances running inside this VPC — the answer to "what compute is in this network right now?" and the first thing an operator looks at during a VPC-level incident or before deleting a VPC.
- **How discovered**: Filter the already-loaded `ec2` list client-side where `Instance.VpcId == this.VpcId`. No extra AWS call needed. — a9s-devops (2026-04-20): possible=yes (`Instance.VpcId` is on every `DescribeInstances` response), worth=yes. Reverse-scan of the already-loaded list is the cheapest path and matches how operators mentally model the VPC → instance parent-child relationship.
- **Count shown**: yes.

### `elb`

- **Why related**: Load balancers (ELBv2 ALB/NLB/GWLB) inside this VPC — operator pivots here when a public endpoint is unreachable or when auditing what the VPC exposes.
- **How discovered**: Filter the already-loaded `elb` list where `LoadBalancer.VpcId == this.VpcId`. Classic (ELBv1) load balancers also carry `VPCId` on `DescribeLoadBalancers`. — a9s-devops (2026-04-20): possible=yes, worth=yes. ELBv2 carries `VpcId` directly on the list response.
- **Count shown**: yes.

### `eni`

- **Why related**: Every managed attachment into the VPC (RDS, Lambda-in-VPC, EFS mount target, VPC endpoint, NAT gateway, load balancer, ECS awsvpc task) surfaces as an ENI. This is the operator's catch-all for "what else, besides EC2 instances, is sitting in this network?" — especially useful when IP space is filling up or when a VPC won't delete.
- **How discovered**: Filter the already-loaded `eni` list where `NetworkInterface.VpcId == this.VpcId`. — a9s-devops (2026-04-20): possible=yes (`NetworkInterface.VpcId` is on every `DescribeNetworkInterfaces` response), worth=yes. ENIs are the single view that explains which AWS services have injected themselves into the VPC.
- **Count shown**: yes.

### `igw`

- **Why related**: The internet gateway attached to this VPC — operator opens this to answer "does this VPC have internet egress at all?" and to spot an attached-but-unused IGW.
- **How discovered**: Filter the already-loaded `igw` list where any entry in `InternetGateway.Attachments[].VpcId` equals this VPC's `VpcId`. — a9s-devops (2026-04-20): possible=yes, worth=yes. `Attachments[].VpcId` is the canonical pivot; a VPC usually has 0 or 1 IGW.
- **Count shown**: yes (usually 0 or 1).

### `nat`

- **Why related**: NAT gateways inside this VPC — operator pivots here when private-subnet egress is broken, or when auditing NAT cost (each NAT ~$32/mo plus data processing).
- **How discovered**: Filter the already-loaded `nat` list where `NatGateway.VpcId == this.VpcId`. — a9s-devops (2026-04-20): possible=yes (`NatGateway.VpcId` is on every `DescribeNatGateways` response), worth=yes.
- **Count shown**: yes.

### `rtb`

- **Why related**: Route tables scoped to this VPC — operator reaches here to trace "where does traffic from subnet X actually go?" and to spot blackhole routes after a gateway/ENI was deleted.
- **How discovered**: Filter the already-loaded `rtb` list where `RouteTable.VpcId == this.VpcId`. — a9s-devops (2026-04-20): possible=yes, worth=yes. The VPC main route table is included in the same filter; the `Associations[].Main` flag identifies it.
- **Count shown**: yes.

### `sg`

- **Why related**: Security groups scoped to this VPC — operator reaches here for connectivity debugging ("what SGs exist in this VPC, and which one allows / denies port X?") and for exposure audits.
- **How discovered**: Filter the already-loaded `sg` list where `SecurityGroup.VpcId == this.VpcId`. — a9s-devops (2026-04-20): possible=yes (`SecurityGroup.VpcId` is on every `DescribeSecurityGroups` response), worth=yes.
- **Count shown**: yes.

### `subnet`

- **Why related**: Subnets in this VPC — the fundamental breakdown of the VPC's IP plan across AZs. Operator pivots here to check AZ coverage, free IP addresses, and public/private layout.
- **How discovered**: Filter the already-loaded `subnet` list where `Subnet.VpcId == this.VpcId`. — a9s-devops (2026-04-20): possible=yes (`Subnet.VpcId` is on every `DescribeSubnets` response), worth=yes. This cross-reference is also the input to the Wave 1 "empty VPC" signal in §3.1.
- **Count shown**: yes.

### `tgw`

- **Why related**: Transit gateways this VPC is attached to — operator pivots here when inter-VPC or hybrid-network connectivity is broken, or when auditing what networks this VPC can reach.
- **How discovered**: Transit gateways this VPC is attached to, from the same `TransitGateway` attachments and the same liveness rule ([vpc-attachment-lifecycle](https://docs.aws.amazon.com/vpc/latest/tgw/tgw-vpc-attachments.html#vpc-attachment-lifecycle)).
- **Count shown**: yes (typically 0 or 1).

### `vpce`

- **Why related**: VPC endpoints inside this VPC (Gateway and Interface) — operator pivots here when a private call to S3/DynamoDB/an AWS service is failing, or when auditing how this VPC reaches AWS APIs without going to the internet.
- **How discovered**: Filter the already-loaded `vpce` list where `VpcEndpoint.VpcId == this.VpcId`. — a9s-devops (2026-04-20): possible=yes (`VpcEndpoint.VpcId` is on every `DescribeVpcEndpoints` response), worth=yes.
- **Count shown**: yes.

### `ct-events`

- **Why related**: Audit trail for VPC-level changes — universal pivot for "who changed this, and when?". Typical CloudTrail event names for VPC operations: `CreateVpc`, `DeleteVpc`, `ModifyVpcAttribute`, `AssociateVpcCidrBlock`, `CreateFlowLogs`, `DeleteFlowLogs`.
- **How discovered**: Call CloudTrail `LookupEvents` filtered by `ResourceName == VpcId` (and/or event-name filter). Universal pivot — applies to every registered type; see `docs/related-resources.md` § Policy.
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeVpcs](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_DescribeVpcs.html)

Transcribed from `docs/attention-signals.md § Signals § NETWORKING` row `vpc`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

- **Signal**: `State == pending` → Warning.
  - **State bucket**: Warning.
  - **How obtained**: `State` field on the list-response VPC.

- **Signal**: No subnets in this VPC → Warning (empty VPC). — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06)
  - **State bucket**: Warning.
  - **How obtained**: Cross-reference the already-loaded `subnet` list; count entries where `Subnet.VpcId == this.VpcId`. If zero, raise the signal.

- **Signal**: `State == deleting`.
  - **State bucket**: Warning. Tearing down: no Wave 2 read.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `State` outside `VpcState.Values()`.
  - **State bucket**: Warning. The row shows the value AWS reported.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal.

The read is one signal, `DescribeFlowLogs`, which owns the finding and the `flow_logs` column.

- **Signal**: The VPC's traffic is not all logged → Warning (CIS / Well-Architected SEC — network traffic is unlogged). It is logged when a delivering flow log targets the VPC itself, or one targets every subnet; a flow log delivers when its `FlowLogStatus` is `ACTIVE` and its `DeliverLogsStatus` is not `FAILED`. The finding names each failing delivery (`Delivery failing: <resource>: <DeliverLogsErrorMessage>`) and, when only some subnets are logged, how many (`Subnets logged: k of n`).
  - **State bucket**: Warning.
  - **API call**: `DescribeFlowLogs` — one account-wide call; ask for the VPC id and every subnet id on the row with a `resource-id` filter, because a flow log attaches to a VPC or to a subnet and both write the same records. Raise the signal when neither the VPC nor every subnet has a delivering flow log. A log scoped to a single network interface is not counted: attributing one to a VPC would need the interface list, and it records one interface rather than the VPC. A VPC whose subnets could not be listed in full is asked about by its own id alone: a delivering flow log there shows flow logs on, and finding none leaves the VPC not inspected, since a subnet-level log may still cover it. A VPC whose `OwnerId` is another account than the session's is shared into this account through AWS RAM: only its owner can create a flow log on it, so it raises no signal. A VPC whose owner, or whose session account, is unknown is judged as the account's own.
  - **Cost shape**: account-wide (one call covers every VPC in the region).

### 3.3 On-Demand Detail Enrichment

Opening the detail, YAML, or JSON view reads the VPC's two DNS attributes. List views are never affected.

- AWS API: `DescribeVpcAttribute`, once for `enableDnsSupport` and once for `enableDnsHostnames`
- Payload: whether DNS resolution and DNS host names are on
- Cache: none — each attribute can be changed at any time
- Failure: a flash message; the row shows `not read: <cause>`

### 3.4 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: `DescribeVpcAttribute(EnableDnsSupport)` per VPC — would detect VPCs that have DNS support or DNS hostnames disabled (a common "why can't my instances resolve names?" cause), but requires one extra API call per VPC and is out of the Wave 2 budget.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `vpc`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per §3 signal (Healthy case omitted per rule):

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `State == pending` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `pending` |
| no delivering flow log on the VPC or on every subnet | 2 | Warning | `~` | S2, S3, S4, S5 | `no active VPC flow logs` |
| no subnets in VPC — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06) | 1 | Warning | n/a | S2, S4 | `empty: no subnets` |
| `State == deleting` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `deleting` |
| `State` outside `VpcState.Values()` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<state> (unrecognised)` |

## 4.1 UX review (two sentences)

At 3am, glancing at the list, a yellow row reading `pending` says the VPC is still being created, and a yellow row reading `no active VPC flow logs` tells the operator what is missing without requiring a detail pivot. All problem rows are self-explanatory in the list — operator can triage without opening detail.

## 5. Out of Scope

- All §3.3 Wave 3 signals (DNS-support/hostnames per-VPC attribute check).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` § "What is a9s?").
- Default-VPC-present detection. `Vpc.IsDefault == true` exists on the list response, but whether a region still has its default VPC is a one-off account-posture question (CIS 5.1), not a daily-driver signal. — a9s-devops (2026-04-20): possible=yes, worth=no. This belongs in a Security Hub / Config rule, not in the attention column an operator glances at every day.
- VPC peering connections, Client VPN endpoints, Site-to-Site VPN gateways. These are not registered a9s resource types today; the related panel cannot surface them without adding those types first.
- `BlockPublicAccessStates` surfacing. The field exists on `Vpc` but is an AWS-VPC-wide security control whose operational value (detecting a newly-enabled or newly-disabled account posture) is outside the per-row attention contract. — a9s-devops (2026-04-20): possible=yes, worth=no.
- CloudWatch metrics per VPC — AWS does not publish a per-VPC CloudWatch namespace; VPC-level traffic visibility only exists via flow logs (covered in Wave 2 as presence/absence, not as volume metrics). — a9s-devops (2026-04-20): possible=no, worth=no.

## 6. Citations

- `shortName`, display name and the `vpc` signals — `docs/attention-signals.md § Signals § NETWORKING` row `vpc`; list API — `core/aws/vpc.go`.
- AWS API reference URL, related targets list — `docs/related-resources.md` § Per-type contract row for `vpc` and § `vpc` narrative block.
- Read-only invariant — `docs/architecture.md` § "What is a9s?".
- `Vpc.State`, `VpcId`, `CidrBlock`, `IsDefault`, `OwnerId`, `DhcpOptionsId`, `InstanceTenancy`, `CidrBlockAssociationSet`, `Ipv6CidrBlockAssociationSet`, `Tags`, `BlockPublicAccessStates` field names — `AWS SDK Go v2 — service/ec2/types.Vpc`.
- `VpcState` enum values (`pending`, `available`) — `AWS SDK Go v2 — service/ec2/types.VpcState` (`VpcStatePending`, `VpcStateAvailable`).
- `InternetGateway.Attachments[].VpcId` for the `igw` cross-reference — `AWS SDK Go v2 — service/ec2/types.InternetGateway § Attachments` and `service/ec2/types.InternetGatewayAttachment § VpcId`.
- `TransitGatewayAttachment.ResourceId`, `ResourceType`, `TransitGatewayId` for the `tgw` cross-reference — `AWS SDK Go v2 — service/ec2/types.TransitGatewayAttachment § ResourceId, ResourceType, TransitGatewayId`.
- `FlowLog.ResourceId` for the Wave 2 cross-reference — `AWS SDK Go v2 — service/ec2/types.FlowLog § ResourceId`.
- `ct-events` as universal pivot — `docs/related-resources.md` § Policy.
- CloudTrail event-name filter (`CreateVpc`, `DeleteVpc`, `ModifyVpcAttribute`, `AssociateVpcCidrBlock`, `CreateFlowLogs`, `DeleteFlowLogs`) — `a9s-devops (2026-04-20): possible=yes (CloudTrail records all VPC management-plane calls), worth=yes. These event names are the filter operators run when investigating a VPC state change.`
- `cfn` discovery via `aws:cloudformation:stack-name` tag — `a9s-devops (2026-04-20): possible=yes, worth=yes. CloudFormation stamps this tag on every resource it creates; tag-based lookup avoids a per-VPC DescribeStackResources call.`
- `ec2`, `elb`, `eni`, `nat`, `rtb`, `sg`, `subnet`, `vpce` discovered via reverse-scan of already-loaded lists on `VpcId` — `a9s-devops (2026-04-20): possible=yes, worth=yes. Every one of these AWS list responses carries`VpcId`(or an equivalent) directly; scanning already-loaded lists is cheaper than any extra AWS call.`
- `tgw` discovery via `DescribeTransitGatewayAttachments` filter — `a9s-devops (2026-04-20): possible=yes, worth=yes. TGW list responses do not carry child VPC IDs, so a single`DescribeTransitGatewayAttachments`call is the only path; most VPCs have ≤1 TGW attachment, so the cost is minimal.`
- Wave 1 signals (`State`, empty-VPC cross-ref) and Wave 2 signal (`DescribeFlowLogs`) — `docs/attention-signals.md § Signals § NETWORKING` row `vpc`.
- Wave 3 DNS-attribute probe out-of-scope — `docs/attention-signals.md § Not yet implemented`.
- Default-VPC detection out-of-scope rationale — `a9s-devops (2026-04-20): possible=yes (Vpc.IsDefault is on the list response), worth=no. Not a daily-driver signal; belongs in Security Hub / Config, not in the attention column.`
- `BlockPublicAccessStates` surfacing out-of-scope — `a9s-devops (2026-04-20): possible=yes, worth=no. Account-posture control, not per-row operational attention.`
- No per-VPC CloudWatch namespace — `a9s-devops (2026-04-20): possible=no, worth=no. AWS publishes flow logs (presence covered in Wave 2) but no per-VPC metric namespace.`

<!-- BEGIN GENERATED: header -->
vpc — NETWORKING. Status key: `state` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| vpc.state.unrecognised | <state> (unrecognised) | warn | wave1 | AWS reports a VPC state a9s does not recognise, so a9s cannot tell whether resources can be placed in it. Check it in the AWS console before relying on it. |
| vpc.state.deleting | deleting | warn | wave1 | The VPC is being deleted. Anything still placed in it has to be gone before the deletion completes; if this was not intended, recreate it from its infrastructure code before workloads need it. |
| vpc.state.pending | pending | warn | wave1 | The VPC is still being created, so subnets, gateways and endpoints cannot be attached to it yet. Wait for it to become available before building into it. |
| vpc.no-flow-logs | no active VPC flow logs | warn | wave2 | No delivering flow log covers this VPC — none on the VPC itself, and not one on every subnet; a flow log whose delivery fails writes nothing — so there is no record of what connected to what, and during an incident that question cannot be answered afterwards. Enable a flow log on the VPC, to CloudWatch Logs or to S3, and fix any failing delivery named below. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| subnet | Subnets | yes |
| sg | Security Groups | yes |
| ec2 | EC2 Instances | yes |
| elb | Load Balancers | yes |
| nat | NAT Gateways | yes |
| igw | Internet Gateways | yes |
| rtb | Route Tables | yes |
| vpce | VPC Endpoints | yes |
| cfn | CloudFormation | no |
| eni | Network Interfaces | yes |
| tgw | Transit Gateways | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
