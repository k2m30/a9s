---
shortName: subnet
name: Subnets
awsApiRef: https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_Subnet.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# subnet — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `subnet`
- **Display name**: Subnets
- **AWS API reference**: <https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_Subnet.html>
- **List API**: `DescribeSubnets`
- **Describe API (if any)**: not used — all Wave 1 signals derive from the list response

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `asg`, `cfn`, `ct-events`, `ec2`, `efs`, `eks`, `elb`, `eni`, `nat`, `rtb`, `vpc`, `vpce`.

### `vpc`

- **Why related**: Every subnet belongs to exactly one VPC — operator diagnosing a subnet issue almost always needs to confirm the VPC-level context (CIDR, flow logs, empty-VPC warnings).
- **How discovered**: read field `Subnet.VpcId` on the resource.
- **Count shown**: yes (always 1).

### `rtb`

- **Why related**: Subnet's effective routing is governed by the associated route table — or the VPC main route table if no explicit association exists. The spec already uses this cross-reference for the `MapPublicIpOnLaunch` misconfigured-public-subnet check, so the operator needs the pivot to inspect routes.
- **How discovered**: cross-reference the already-loaded `rtb` list by `RouteTable.Associations[].SubnetId == Subnet.SubnetId`; fall back to the VPC main route table (`Associations[].Main == true` with matching `VpcId`) when there is no explicit association.
- **Count shown**: yes.

### `ec2`

- **Why related**: Operator's most common subnet question is "what is running in here?" — list instances placed in this subnet to triage capacity, ENI allocation, or routing issues.
- **How discovered**: cross-reference the already-loaded `ec2` list by `Instance.SubnetId == Subnet.SubnetId` (primary ENI). Cited use of `Instance.SubnetId` in `docs/related-resources.md` § Per-target reasoning.
- **Count shown**: yes.

### `eni`

- **Why related**: Subnet's `AvailableIpAddressCount` depletes as ENIs are provisioned; operator needs to see the ENI population directly to understand what's consuming IPs (instances, NAT GWs, VPC endpoints, Lambda, etc.).
- **How discovered**: cross-reference the already-loaded `eni` list by `NetworkInterface.SubnetId == Subnet.SubnetId`.
- **Count shown**: yes.

### `nat`

- **Why related**: NAT gateways live inside a subnet and must be placed in a public subnet; the NAT's health and presence are routinely cross-checked against subnet configuration.
- **How discovered**: cross-reference the already-loaded `nat` list by `NatGateway.SubnetId == Subnet.SubnetId`.
- **Count shown**: yes.

### `elb`

- **Why related**: ELBv2 load balancers attach to subnets per AZ; operator pivots here to see which LBs depend on this subnet (e.g. before changes or when diagnosing a 5xx that tracks back to one AZ).
- **How discovered**: cross-reference the already-loaded `elb` list by `LoadBalancer.AvailabilityZones[].SubnetId == Subnet.SubnetId`.
- **Count shown**: yes.

### `eks`

- **Why related**: EKS cluster control plane and workloads declare subnets in `ResourcesVpcConfig.SubnetIds`; pivot lets operator confirm cluster subnet mapping during a connectivity or AZ-rebalance investigation.
- **How discovered**: cross-reference the already-loaded `eks` list by `Cluster.ResourcesVpcConfig.SubnetIds[] contains Subnet.SubnetId` (the `SubnetIds` field is only populated after `eks` Wave 2 `DescribeCluster`).
- **Count shown**: yes.

### `asg`

- **Why related**: Auto Scaling groups launch instances into one or more subnets via `VPCZoneIdentifier` — operator needs this to understand which ASG will replace capacity in the affected AZ.
- **How discovered**: cross-reference the already-loaded `asg` list by parsing `AutoScalingGroup.VPCZoneIdentifier` (comma-separated subnet IDs) for `Subnet.SubnetId`.
- **Count shown**: yes.

### `efs`

- **Why related**: EFS file systems project into a subnet via one mount target per AZ; losing a subnet (or running out of IPs) breaks EFS reachability from that AZ. Related-resources.md §subnet lists `efs` as a DevOps audit pivot.
- **How discovered**: zero-call ENI scan — EFS mount-target ENIs name their file system in `NetworkInterface.Description`, in the documented form (`Mount target fsmt-… for file system fs-…`) or the console's (`EFS mount target for fs-… (fsmt-…)`); scan the already-loaded `eni` list for entries with `NetworkInterface.SubnetId == Subnet.SubnetId`, read the file-system id each description names as a whole token, and match it against the already-loaded `efs` list. Avoids the per-file-system `DescribeMountTargets` fan-out (mount targets are not on the top-level `efs` list response).
- **Count shown**: yes (subject to the `eni` and `efs` lists being loaded).

### `vpce`

- **Why related**: Interface-type VPC endpoints materialize an ENI in each configured subnet; when endpoints fail or land in an AZ-down subnet, this pivot shows which endpoints are affected.
- **How discovered**: cross-reference the already-loaded `vpce` list by `VpcEndpoint.SubnetIds[] contains Subnet.SubnetId` (Interface endpoints only; Gateway endpoints attach to route tables, not subnets).
- **Count shown**: yes.

### `cfn`

- **Why related**: When a subnet was created by CloudFormation, operator needs one-keypress access to the stack to understand drift, ownership, and change history.
- **How discovered**: read the subnet's `Tags[]` for `aws:cloudformation:stack-name` (and/or `aws:cloudformation:stack-id`); cross-reference with the loaded `cfn` list. Tag-based discovery is the conventional CFN back-reference — no dedicated AWS API field exists on `Subnet`.
- **Count shown**: yes (0 or 1 — a subnet is owned by at most one stack).

### `ct-events`

- **Why related**: Universal pivot — applies to every registered type; see docs/related-resources.md §Policy.
- **How discovered**: `LookupEvents(ResourceName=<SubnetId>)`.
- **Count shown**: unknown (ct-events is event-stream, not count-oriented).

## 3. Attention / Issues Algorithm

**Source API**: [DescribeSubnets](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_DescribeSubnets.html)

Transcribed from `docs/attention-signals.md § Signals § NETWORKING` row `subnet`.

### 3.1 Wave 1 — zero extra API calls

- **Signal**: `State == pending`.
  - **State bucket**: Warning.
  - **How obtained**: `Subnet.State` on the list response.

- **Signal**: `State == unavailable`.
  - **State bucket**: Broken.
  - **How obtained**: `Subnet.State` on the list response.

- **Signal**: `State == failed`.
  - **State bucket**: Broken.
  - **How obtained**: `Subnet.State` on the list response. Per AWS SDK: "The underlying infrastructure to support the subnet failed to provision as expected."

- **Signal**: `State == failed-insufficient-capacity`.
  - **State bucket**: Broken.
  - **How obtained**: `Subnet.State` on the list response. Per AWS SDK: "The underlying infrastructure to support the subnet failed to provision due to a shortage of EC2 instance capacity." Operator implication: ENI provisioning into this subnet will fail — move workloads to another AZ.

- **Signal**: `MapPublicIpOnLaunch == true`.
  - **Finding**: `subnet.auto-public-ip`, phrase `auto-assigns public IPs`.
  - **State bucket**: Warning.
  - **How obtained**: read `Subnet.MapPublicIpOnLaunch` on the list response. A nil pointer is unknown, not misconfigured, and emits nothing.

- **Signal**: `AvailableIpAddressCount / CIDR-size < 0.1` (IP pool running low). — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06)
  - **State bucket**: Warning.
  - **How obtained**: compute on the list response — `Subnet.AvailableIpAddressCount` against the host count of `Subnet.CidrBlock`.

- **Signal**: `AvailableIpAddressCount / CIDR-size < 0.02` (IP pool nearly exhausted). — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06)
  - **State bucket**: Broken.
  - **How obtained**: compute on the list response — same fields as above.

- **Signal**: the same field AND the effective route table for this subnet has no `0.0.0.0/0 → IGW` default route (where "effective" = the explicitly associated route table, or the VPC main route table when no explicit association exists). — NOT IMPLEMENTED (backlog; no emission in code as of 2026-09-07)
  - **State bucket**: Warning (misconfigured public subnet).
  - **How obtained**: read `Subnet.MapPublicIpOnLaunch`; cross-reference the already-loaded `rtb` list by `Associations[].SubnetId` (falling back to the VPC main route table); scan `Routes[]` for a `DestinationCidrBlock == "0.0.0.0/0"` with `GatewayId` starting `igw-`.

- **Signal**: `State` outside `SubnetState.Values()`.
  - **State bucket**: Warning. The row shows the value AWS reported.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

No Wave 2 signals.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: None.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `subnet`: Wave 1 issue-colored rows only — this type registers no Wave 2 enricher, so nothing else bumps the count.
<!-- END GENERATED: badge -->

One row per signal from §3:

Lifecycle findings render their phrase only — the state IS the whole fact, and a Detail
sentence would restate it. Their S5 cell reads `—`.

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `State == pending` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `pending` |
| `State == unavailable` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `unavailable` |
| `State == failed` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `failed` |
| `State == failed-insufficient-capacity` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `failed-insufficient-capacity` |
| `MapPublicIpOnLaunch == true` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `auto-assigns public IPs` |
| IP pool low (`< 10%` free) — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06) | 1 | Warning | n/a | S2, S4 | `IPs low: N free of M` |
| IP pool exhausted (`< 2%` free) — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06) | 1 | Broken | n/a | S2, S4 | `IPs exhausted: N free of M` |
| public subnet with no `0.0.0.0/0` route to an internet gateway — NOT IMPLEMENTED (backlog; no emission in code as of 2026-09-07) | 1 | Warning | n/a | S2, S4 | `public IP on launch, no IGW route` |
| `State` outside `SubnetState.Values()` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<state> (unrecognised)` |

Rules for filling list and detail text:

- Banned words (internal jargon must never appear here): `Wave 1`, `Wave 2`, `Wave 3`, `finding`, `enrichment`, `probe`, `truncated`, `lower bound`, `bucket`, `severity`.
- A bare state keyword (`pending`, `available`, `failed`) in the List text column is not acceptable. Pair it with the cause, or put the cause in the adjacent description column.
- For signals that legitimately have no operator-actionable cause (pure Healthy `State == available`), the row is omitted from this table.
- Keep the List text short: ≤ 40 chars. The Detail cell quotes the finding's Detail constant verbatim, however long it is.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? All problem rows are self-explanatory in the list — a red `failed-insufficient-capacity` row tells the operator to move workloads to another availability zone, a red `failed` or `unavailable` row tells them AWS has taken the subnet out of service, and a yellow `auto-assigns public IPs` row tells them anything launched here reaches the internet by default — operator can triage without opening detail.

## 5. Out of Scope

- All §3.3 Wave 3 signals (none for this resource).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").
- AZ-level health (which AZ a subnet sits in is informational; the AZ's operational status is not a subnet signal in Wave 1/2 — confirmed unavailable from Wave 1 AWS surface on `Subnet`).

## 6. Citations

- Related-panel targets list (`asg, cfn, ct-events, ec2, efs, eks, elb, eni, nat, rtb, vpc, vpce`) — `docs/related-resources.md` § Per-type contract, `subnet` row.
- Related-panel `vpc` discovery (`Subnet.VpcId`) — `AWS SDK Go v2 — ec2/types.Subnet § VpcId`.
- Related-panel `rtb` discovery (explicit association via `Associations[].SubnetId`, fallback to VPC main) — `docs/related-resources.md` § `subnet` Wave 1 row ("including the VPC main RTB when subnet has no explicit association"); `AWS SDK Go v2 — ec2/types.RouteTableAssociation § SubnetId, Main`.
- Related-panel `ec2` discovery (`Instance.SubnetId`) — `docs/related-resources.md` § Per-target reasoning ("Instance.SubnetId — primary ENI's subnet"); `AWS SDK Go v2 — ec2/types.Instance § SubnetId`.
- Related-panel `eni` discovery (`NetworkInterface.SubnetId`) — `AWS SDK Go v2 — ec2/types.NetworkInterface § SubnetId`.
- Related-panel `nat` discovery (`NatGateway.SubnetId`) — `AWS SDK Go v2 — ec2/types.NatGateway § SubnetId`.
- Related-panel `elb` discovery (`LoadBalancer.AvailabilityZones[].SubnetId`) — `docs/related-resources.md` § Per-target reasoning ("AZ subnets the LB listens in"); `AWS SDK Go v2 — elasticloadbalancingv2/types.AvailabilityZone § SubnetId`.
- Related-panel `eks` discovery (`Cluster.ResourcesVpcConfig.SubnetIds`) — `docs/related-resources.md` § Per-target reasoning ("Cluster.ResourcesVpcConfig.SubnetIds — cluster subnets"); `AWS SDK Go v2 — eks/types.VpcConfigResponse § SubnetIds`.
- Related-panel `asg` discovery (parse `VPCZoneIdentifier`) — `docs/related-resources.md` § Per-target reasoning ("AutoScalingGroup.VPCZoneIdentifier — subnets the ASG launches into"); `AWS SDK Go v2 — autoscaling/types.AutoScalingGroup § VPCZoneIdentifier`.
- Related-panel `efs` discovery (mount-target ENI scan of the loaded `eni` list by `NetworkInterface.SubnetId` + EFS mount-target description) — `docs/related-resources.md` § `subnet` (`efs` bullet); `AWS SDK Go v2 — ec2/types.NetworkInterface § SubnetId, Description`.
- Related-panel `vpce` discovery (Interface endpoints' `VpcEndpoint.SubnetIds`) — `docs/related-resources.md` § Per-target reasoning ("Interface endpoint subnets"); `AWS SDK Go v2 — ec2/types.VpcEndpoint § SubnetIds`.
- Related-panel `cfn` discovery (tag-based, `aws:cloudformation:stack-name`) — `AWS SDK Go v2 — ec2/types.Subnet § Tags`. Tag convention is an AWS-wide CFN behaviour, used for CFN tag-based pivots throughout `docs/related-resources.md` § Per-target reasoning.
- Related-panel `ct-events` universal pivot — `docs/related-resources.md` § Policy (universal pivot).
- §3 Wave 1 signals (`State` enum, `AvailableIpAddressCount`, `MapPublicIpOnLaunch`, `rtb` cross-ref) — `docs/attention-signals.md § Signals § NETWORKING` row `subnet`.
- §3 `State` enum values (`pending`, `available`, `unavailable`, `failed`, `failed-insufficient-capacity`) match exactly — `AWS SDK Go v2 — ec2/types.SubnetState` (const `SubnetStatePending`, `SubnetStateAvailable`, `SubnetStateUnavailable`, `SubnetStateFailed`, `SubnetStateFailedInsufficientCapacity`).
- §3 Wave 1 `failed-insufficient-capacity` operator meaning — `AWS SDK Go v2 — ec2/types.Subnet § State` (inline comment: "The underlying infrastructure to support the subnet failed to provision due to a shortage of EC2 instance capacity.").
- §3 Wave 1 `AvailableIpAddressCount` field — `AWS SDK Go v2 — ec2/types.Subnet § AvailableIpAddressCount` ("The number of unused private IPv4 addresses in the subnet. The IPv4 addresses for any stopped instances are considered unavailable.").
- §3 Wave 1 `MapPublicIpOnLaunch` field — `AWS SDK Go v2 — ec2/types.Subnet § MapPublicIpOnLaunch` ("Indicates whether instances launched in this subnet receive a public IPv4 address.").
- §3.2 "No Wave 2 signals" — `docs/attention-signals.md § Signals § NETWORKING` row `subnet`.
- §3.3 "None" (no Wave 3 items listed) — `docs/attention-signals.md § Not yet implemented`.
- §5 read-only invariant — `docs/architecture.md` § "What is a9s?" (line 13: "a9s is a read-only terminal UI for AWS.").
- `efs` count caveat (mount-target data is not on the top-level `efs` list response — it requires `DescribeMountTargets` per FS) — `AWS SDK Go v2 — efs/types.FileSystemDescription` (no subnet field on `FileSystemDescription`; subnet data only on `MountTargetDescription`).
- `cfn` tag-based discovery is conventional (no direct field on `Subnet`) — a9s-devops (2026-04-20): possible=yes, worth=yes. Real-world subnets that are CFN-managed carry `aws:cloudformation:stack-name`; operator commonly pivots from a subnet to its stack during drift or change investigations. No AWS surface carries a direct Stack reference on `Subnet` itself, so tags are the only read-only discovery path.
- `efs` pivot worth surfacing despite indirect discovery — a9s-devops (2026-04-20): possible=yes, worth=yes. Subnet IP exhaustion or AZ failure directly breaks EFS mount-target reachability in that AZ; operator routinely asks "which FS mounts through this subnet?" during AZ incident triage. Surfaced via the zero-call mount-target ENI scan, so the count is present whenever the `eni` and `efs` lists are loaded.

<!-- BEGIN GENERATED: header -->
subnet — NETWORKING. Status key: `state` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| subnet.state.unrecognised | <state> (unrecognised) | warn | wave1 | AWS reports a subnet state a9s does not recognise, so a9s cannot tell whether launches into it can get an address. Check it in the AWS console before relying on it. |
| subnet.state.pending | pending | warn | wave1 | The subnet is still being created and cannot host network interfaces yet. Wait for it to become available before launching into it. |
| subnet.state.unavailable | unavailable | broken | wave1 | The subnet is not usable, so anything scheduled into it fails to get an address — which presents as launch failures rather than as a subnet problem. Check the Availability Zone's status and the subnet's configuration, and place workloads elsewhere meanwhile. |
| subnet.state.failed | failed | broken | wave1 | The subnet could not be created, so any launch template, node group or service that names it will fail. Recreate it, or repoint the resources that reference it at a working subnet. |
| subnet.state.failed-insufficient-capacity | failed-insufficient-capacity | broken | wave1 | AWS had no capacity in this Availability Zone to create the subnet, so nothing can be placed here. Use another zone, and spread the workload's subnets across zones so one zone's capacity cannot block it again. |
| subnet.auto-public-ip | auto-assigns public IPs | warn | wave1 | Every instance launched into this subnet is given a public address by default, so a workload reaches the internet whether or not its owner intended it to. Turn the subnet's auto-assign public address setting off and attach an elastic address to the instances that genuinely need one. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| ec2 | EC2 Instances | yes |
| eni | Network Interfaces | yes |
| nat | NAT Gateways | yes |
| elb | Load Balancers | yes |
| rtb | Route Tables | yes |
| cfn | CloudFormation | yes |
| vpc | VPC | yes |
| asg | Auto Scaling Groups | yes |
| efs | EFS File Systems | yes |
| eks | EKS Clusters | yes |
| vpce | VPC Endpoints | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
