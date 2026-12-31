---
shortName: eni
name: Network Interfaces
awsApiRef: https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_NetworkInterface.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# eni — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `eni`
- **Display name**: Network Interfaces
- **AWS API reference**: <https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_NetworkInterface.html>
- **List API**: `DescribeNetworkInterfaces` with `IncludeManagedResources`, so interfaces AWS manages for a service are listed. A Region that does not know the parameter answers `UnknownParameter`; the list is read again without it and its count reads as a lower bound, since AWS-managed interfaces may be missing.
- **Describe API (if any)**: not used — all Wave 1 signals live on the list response shape (`NetworkInterface`); no Wave 2 enricher is registered.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `ec2`, `eip`, `elb`, `lambda`, `nat`, `sg`, `subnet`, `vpc`, `vpce`, `ct-events`.

### `ec2`

- **Why related**: The instance this ENI is attached to — the primary hop when an ENI looks wrong.
- **How discovered**: read field `NetworkInterface.Attachment.InstanceId` on the resource; cross-reference the already-loaded `ec2` list by `Instance.InstanceId`. Absent when the ENI is not attached (`Status == available`) or is attached to a non-EC2 service (lambda, nat, vpce).
- **Count shown**: yes.

### `eip`

- **Why related**: Public IP or allocated Elastic IP bound to this ENI — tells the operator whether the interface is internet-reachable and whether the EIP is billed.
- **How discovered**: read `NetworkInterface.Association.AllocationId` (or `Association.PublicIp`), which carries the primary private address's association, and every `PrivateIpAddresses[].Association.AllocationId`, which carries the association of each secondary address; cross-reference the already-loaded `eip` list by `Address.AllocationId` / `Address.PublicIp`.
- **Count shown**: yes.

### `elb`

- **Why related**: When the ENI backs a load balancer AZ, the operator needs to pivot to the LB to see listener / target-group state.
- **How discovered**: read field `NetworkInterface.InterfaceType` — values `load_balancer`, `network_load_balancer`, `gateway_load_balancer` identify ELBv2-managed ENIs. Extract the LB name from `NetworkInterface.Description` (AWS writes `ELB app/<name>/<id>` or `ELB net/<name>/<id>`) and cross-reference the already-loaded `elb` list — a9s-devops: the LB name embedded in `Description` is AWS-stable and is the standard pivot when no formal cross-reference field exists on the ENI shape.
- **Count shown**: yes.

### `lambda`

- **Why related**: Lambda-in-VPC functions provision ENIs; when one is orphaned or stuck the operator wants to jump to the function.
- **How discovered**: read `NetworkInterface.InterfaceType == lambda`, the ENI's `SubnetId` and `Groups[]`; cross-reference the already-loaded `lambda` list for the functions whose `VpcConfig.SubnetIds` hold the subnet and whose `VpcConfig.SecurityGroupIds` are exactly the ENI's groups — "Other functions in your account that use the same subnet and security group combination can also use this ENI" ([configuration-vpc](https://docs.aws.amazon.com/lambda/latest/dg/configuration-vpc.html)). The description names only the function the ENI was first created for.
- **Count shown**: yes.

### `nat`

- **Why related**: NAT gateway backing ENI — when the ENI is misbehaving the fault almost always lives on the NAT gateway (FailureCode, EIP).
- **How discovered**: read field `NetworkInterface.InterfaceType == natGateway`. The NAT gateway ID is embedded in `NetworkInterface.Description` (AWS format `Interface for NAT Gateway nat-<id>`); cross-reference the already-loaded `nat` list by `NatGateway.NatGatewayId` — a9s-devops: description-parse is the supported pivot here. The gateway counts while this interface is one of its live addresses, the `nat` → `eip` rule ([API_NatGatewayAddress](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_NatGatewayAddress.html)).
- **Count shown**: yes.

### `sg`

- **Why related**: Security groups attached to this ENI — the rules that actually govern this interface's traffic.
- **How discovered**: read field `NetworkInterface.Groups[].GroupId` on the resource; cross-reference the already-loaded `sg` list by `SecurityGroup.GroupId`.
- **Count shown**: yes.

### `subnet`

- **Why related**: Subnet the ENI lives in — needed to assess IP pressure, AZ, and routing for this interface.
- **How discovered**: read field `NetworkInterface.SubnetId` on the resource; cross-reference the already-loaded `subnet` list by `Subnet.SubnetId`.
- **Count shown**: yes.

### `vpc`

- **Why related**: Parent VPC — the broader network boundary this ENI belongs to.
- **How discovered**: read field `NetworkInterface.VpcId` on the resource; cross-reference the already-loaded `vpc` list by `Vpc.VpcId`.
- **Count shown**: yes.

### `vpce`

- **Why related**: Interface endpoints provision one ENI per AZ; operator pivots to the endpoint to see `State`, `LastError`, and policy.
- **How discovered**: read field `NetworkInterface.InterfaceType == vpc_endpoint`. The endpoint ID is embedded in `NetworkInterface.Description` (AWS format `VPC Endpoint Interface vpce-<id>`); cross-reference the already-loaded `vpce` list by `VpcEndpoint.VpcEndpointId` — a9s-devops: AWS records the owning endpoint in the description string; this is the standard cross-link.
- **Count shown**: yes.

### `ct-events`

- **Why related**: Universal pivot — CloudTrail audit trail scoped to this ENI (`AttachNetworkInterface`, `DetachNetworkInterface`, `CreateNetworkInterface`, `DeleteNetworkInterface`, `ModifyNetworkInterfaceAttribute`). Answers "who changed this, and when?".
- **How discovered**: universal pivot — applies to every registered type; see docs/related-resources.md §Policy.
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeNetworkInterfaces](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_DescribeNetworkInterfaces.html)

Transcribed from `docs/attention-signals.md § Signals § NETWORKING` row `eni`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

- **Signal**: `Status` in `attaching` or `detaching` → Warning (transitional).
  - **State bucket**: Warning.
  - **How obtained**: `NetworkInterface.Status` on the list response.

- **Signal**: `Status == detaching`.
  - **State bucket**: Warning.
  - **How obtained**: `NetworkInterface.Status` on the list response.

- **Signal**: `Status == available` AND `RequesterManaged == false` → Warning (orphan — ENI is unattached and billed while it sits idle).
  - **State bucket**: Warning.
  - **How obtained**: `NetworkInterface.Status` and `NetworkInterface.RequesterManaged` on the list response. A requester-managed interface (OpenSearch, RDS and other service ENIs) sits `available` while its owner is live, so status alone does not make it an orphan; the owner-gone case is the signal below.

- **Signal**: Requester-managed ENI with `Description` referencing a deleted service → Warning (zombie — AWS forgot to reap after the owning service went away). — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06)
  - **State bucket**: Warning.
  - **How obtained**: `NetworkInterface.RequesterManaged == true` AND `NetworkInterface.Description` is set AND the referenced owner (parsed from the description string, e.g. NAT gateway id, function name, endpoint id) is not present in the already-loaded sibling list (`nat`, `lambda`, `vpce`, `elb`).

- **Signal**: `Status` outside `NetworkInterfaceStatus.Values()`.
  - **State bucket**: Warning. The row shows the value AWS reported.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

No Wave 2 signals.

### 3.3 Wave 3 — OUT OF SCOPE

`docs/attention-signals.md § Not yet implemented` lists nothing deferred for `eni`. No out-of-scope signals are recorded.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `eni`: Wave 1 issue-colored rows only — this type registers no Wave 2 enricher, so nothing else bumps the count.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `Status == attaching` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `attaching` |
| `Status == detaching` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `detaching` |
| `Status == available`, not requester-managed (orphan) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `available` |
| Requester-managed, owner gone — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06) | 1 | Warning | n/a | S2 + S4 | `zombie: owner <kind> <id> gone` |
| `Status` outside `NetworkInterfaceStatus.Values()` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<status> (unrecognised)` |

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? All problem rows are self-explanatory in the list — a yellow row reading `available` tells the operator the interface is attached to nothing and can be reclaimed, no detail press needed; transitional `attaching` / `detaching` rows carry their state word, which is enough context because the next refresh will resolve them.

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above) — none recorded for `eni`.
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").

## 6. Citations

- a9s golden doc — expected related targets (`ec2`, `eip`, `elb`, `lambda`, `nat`, `sg`, `subnet`, `vpc`, `vpce`, `ct-events`) — `docs/related-resources.md` § Per-type contract row `eni` and § `eni`.
- a9s golden doc — Wave 1 signals for `eni` (`Status` bucketing, `available` orphan, requester-managed zombie) — `docs/attention-signals.md § Signals § NETWORKING` row `eni`.
- a9s golden doc — every `eni` signal reads the list response and nothing is deferred — `docs/attention-signals.md § Signals § NETWORKING` row `eni` and `docs/attention-signals.md § Not yet implemented`.
- a9s golden doc — read-only invariant — `docs/architecture.md` § "What is a9s?".
- a9s golden doc — `ct-events` universal pivot — `docs/related-resources.md` § Policy item 4.
- AWS SDK Go v2 — `Status` enum values (`available`, `associated`, `attaching`, `in-use`, `detaching`) — `AWS SDK Go v2 — service/ec2/types.NetworkInterfaceStatus`.
- AWS SDK Go v2 — `NetworkInterface.Status` field — `AWS SDK Go v2 — service/ec2/types.NetworkInterface § Status`.
- AWS SDK Go v2 — `NetworkInterface.Attachment.InstanceId` for `ec2` pivot — `AWS SDK Go v2 — service/ec2/types.NetworkInterfaceAttachment § InstanceId`.
- AWS SDK Go v2 — `NetworkInterface.Association.AllocationId` / `PublicIp` for `eip` pivot — `AWS SDK Go v2 — service/ec2/types.NetworkInterfaceAssociation § AllocationId, PublicIp`.
- AWS SDK Go v2 — `NetworkInterface.Groups[].GroupId` for `sg` pivot — `AWS SDK Go v2 — service/ec2/types.NetworkInterface § Groups`.
- AWS SDK Go v2 — `NetworkInterface.SubnetId` for `subnet` pivot — `AWS SDK Go v2 — service/ec2/types.NetworkInterface § SubnetId`.
- AWS SDK Go v2 — `NetworkInterface.VpcId` for `vpc` pivot — `AWS SDK Go v2 — service/ec2/types.NetworkInterface § VpcId`.
- AWS SDK Go v2 — `NetworkInterface.InterfaceType` values (`natGateway`, `load_balancer`, `network_load_balancer`, `gateway_load_balancer`, `vpc_endpoint`, `lambda`) — `AWS SDK Go v2 — service/ec2/types.NetworkInterfaceType`.
- AWS SDK Go v2 — `NetworkInterface.Description` (carrier for owning-service id when `InterfaceType` is a managed variant) — `AWS SDK Go v2 — service/ec2/types.NetworkInterface § Description`.
- AWS SDK Go v2 — `NetworkInterface.RequesterManaged` (zombie detection precondition) — `AWS SDK Go v2 — service/ec2/types.NetworkInterface § RequesterManaged`.
- a9s-devops consultation — pivot from `eni` to `elb`/`lambda`/`nat`/`vpce` via `InterfaceType` + `Description` parsing — `a9s-devops (2026-04-20): possible=yes, worth=yes. The ENI shape exposes no direct owning-resource ID for managed variants; AWS encodes the owner into InterfaceType plus a stable Description prefix, which is the standard cross-link used by operators and the in-console Network Interface detail view.`
- a9s-devops consultation — zombie detection (`RequesterManaged` + cross-reference to already-loaded sibling lists) — `a9s-devops (2026-04-20): possible=yes, worth=yes. Requester-managed ENIs whose owner is gone are a real cleanup item (common after Lambda VPC churn and failed vpce teardown). Sibling-list cross-reference is zero-cost during normal browsing and matches the golden-doc's Wave 1 phrasing.`

<!-- BEGIN GENERATED: header -->
eni — NETWORKING. Status key: `status` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| eni.state.unrecognised | <status> (unrecognised) | warn | wave1 | AWS reports a network interface status a9s does not recognise, so a9s cannot tell whether the interface carries traffic. Check it in the AWS console before relying on it. |
| eni.state.attaching | attaching | warn | wave1 | The interface is still being attached, so the instance it belongs to does not have this network path yet. If it stays here, read the attachment's error: the usual causes are the interface and the instance being in different Availability Zones, the device index already in use, or the instance type having no room for another interface. |
| eni.state.detaching | detaching | warn | wave1 | The interface is being removed from its instance, so the addresses on it stop working there. Confirm nothing is still bound to those addresses. |
| eni.state.available | available | warn | wave1 | The interface is attached to nothing, which normally means the resource that owned it was deleted and left it behind; it holds addresses in the subnet and can block the subnet's deletion. Delete it once you have confirmed nothing is about to claim it. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| ec2 | EC2 Instances | no |
| sg | Security Groups | yes |
| eip | Elastic IPs | yes |
| vpc | VPC | yes |
| subnet | Subnet | yes |
| elb | Load Balancers | yes |
| lambda | Lambda Functions | yes |
| nat | NAT Gateways | yes |
| vpce | VPC Endpoints | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
