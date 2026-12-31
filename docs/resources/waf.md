---
shortName: waf
name: WAF Web ACLs
awsApiRef: https://docs.aws.amazon.com/waf/latest/APIReference/API_WebACL.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# waf — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `waf`
- **Display name**: WAF Web ACLs
- **AWS API reference**: <https://docs.aws.amazon.com/waf/latest/APIReference/API_WebACL.html>
- **List API**: `ListWebACLs` (returns `WebACLSummary` — config-only; no health fields)
- **Describe API (if any)**: `GetWebACL` (per ACL; returns `WebACL` with `Rules`, `DefaultAction`, etc.)

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `alarm`, `apigw`, `cf`, `ct-events`, `elb`, `logs`.

### `alarm`

- **Why related**: Blocked-request alarms — CloudWatch alarms tracking WAF `BlockedRequests` / `AllowedRequests` on this Web ACL are the primary runtime observability signal for a WAF deployment (docs/related-resources.md §`waf`).
- **How discovered**: cross-reference the already-loaded `alarm` list by `Dimensions` — CloudWatch alarms with `Namespace=AWS/WAFV2` and a `WebACL` dimension equal to the ACL's `VisibilityConfig.MetricName` ("The metric name of the WebACL", read with `GetWebACL`), or a `WebACLArn` dimension equal to its ARN ([waf-metrics](https://docs.aws.amazon.com/waf/latest/developerguide/waf-metrics.html)). The metric name need not be the ACL's name.
- **Count shown**: yes.

### `apigw`

- **Why related**: API Gateways with this Web ACL attached (docs/related-resources.md §`waf`).
- **How discovered**: call `ListResourcesForWebACL` with `ResourceType=API_GATEWAY` per Web ACL (Regional scope only) — a9s-devops: this is the only first-class AWS API that enumerates protected resources from the WAF side; list is bounded and cheap per ACL.
- **Count shown**: yes.

### `cf`

- **Why related**: CloudFront distributions with this Web ACL attached (docs/related-resources.md §`waf`).
- **How discovered**: only ACLs with `Scope=CLOUDFRONT` (us-east-1 global) can bind to CloudFront; for those, call `cloudfront:ListDistributionsByWebACLId(WebACLId=<ACL ARN>)` and `cloudfront:ListDistributionTenantsByCustomization(WebACLArn=<ACL ARN>)`, because a tenant of a multi-tenant distribution can have a web ACL of its own; a tenant counts as its distribution — paged through `NextMarker` up to the per-parent page cap, past which the count reads as a lower bound (`N+`) — and match the returned distributions against the already-loaded `cf` list. `REGIONAL`-scope ACLs resolve to 0 without a call. — a9s-devops: `wafv2:ListResourcesForWebACL` has no resource type for a distribution, so the CloudFront association is enumerated from the CloudFront side; deterministic and bounded per ACL.
- **Count shown**: yes.

### `elb`

- **Why related**: Application Load Balancers with this Web ACL attached (docs/related-resources.md §`waf`).
- **How discovered**: call `ListResourcesForWebACL` with `ResourceType=APPLICATION_LOAD_BALANCER` per Web ACL (Regional scope) — a9s-devops: the only direct WAF→ALB enumeration; returns ALB ARNs that match entries in the already-loaded `elb` list.
- **Count shown**: yes.

### `logs`

- **Why related**: Logging configuration → CloudWatch Logs destination (docs/related-resources.md §`waf`).
- **How discovered**: `GetLoggingConfiguration` for every `LogScope` (CUSTOMER, SECURITY_LAKE, CLOUDWATCH_TELEMETRY_RULE_MANAGED) → CW Logs destinations ([API_GetLoggingConfiguration](https://docs.aws.amazon.com/waf/latest/APIReference/API_GetLoggingConfiguration.html)).
- **Count shown**: yes.

### `ct-events`

- **Why related**: Audit trail for ACL rule changes (docs/related-resources.md §`waf`).
- **How discovered**: universal pivot — applies to every registered type; see docs/related-resources.md §Policy.
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [GetWebACL](https://docs.aws.amazon.com/waf/latest/APIReference/API_GetWebACL.html)

Transcribed from `docs/attention-signals.md § Signals § SECURITY & IAM` row `waf`.

### 3.1 Wave 1 — zero extra API calls

No Wave 1 signals — the list API does not return fields usable for attention. `ListWebACLs` returns `WebACLSummary` (ARN, Name, Id, Description, LockToken) which is config-only and exposes no health, state, or rule data.

### 3.2 Wave 2 — bounded extra API calls

- **Signal**: `Rules==[]` AND `DefaultAction.Allow` set: the default action applies to every request no rule matches, so this ACL lets every request through. An ACL with no rules and `DefaultAction.Block` blocks every request and raises nothing.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: `GetLoggingConfiguration` reports no destination for this web ACL under any `LogScope` — `CUSTOMER`, `SECURITY_LAKE` and `CLOUDWATCH_TELEMETRY_RULE_MANAGED` are all asked, and a configuration under any of them is logging. When none is found, each scope whose read fails with anything but "not found" is a cause that names it (`wafv2:GetLoggingConfiguration for SECURITY_LAKE denied`), and the row is not inspected.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: the web ACL protects nothing — `ListResourcesForWebACL` returns no associations, and for a `CLOUDFRONT` ACL `cloudfront:ListDistributionsByWebACLId` and `cloudfront:ListDistributionTenantsByCustomization`, asked first, no distribution and no distribution tenant. `ListResourcesForWebACL` answers one resource type per call (`APPLICATION_LOAD_BALANCER` when none is named), so an ACL is asked once per type of its scope — `AMPLIFY` and `AMPLIFY_GEN_3` for `CLOUDFRONT`, every other type the SDK lists for `REGIONAL` (`APPLICATION_LOAD_BALANCER`, `API_GATEWAY`, `APPSYNC`, `COGNITO_USER_POOL`, `APP_RUNNER_SERVICE`, `VERIFIED_ACCESS_INSTANCE`, `ELB_PROXY`, `AGENTCORE_GATEWAY`) — up to the first type that names a resource, and protects nothing only when every answer is empty. A call that fails ends the reads and leaves the row not inspected with its cause: a denial can be for that ACL alone, so nothing is carried to another. A distribution list that stopped at its page cap with none found leaves a `CLOUDFRONT` row not inspected (`stopped at the page limit`). The call has a quota of one request per second ([AWS WAF quotas](https://docs.aws.amazon.com/waf/latest/developerguide/limits.html)), so in an account with many unassociated ACLs the background pass marks the rows it does not reach `stopped at the time limit`.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: CloudWatch `BlockedRequests` spike detection.
- OUT OF SCOPE: managed-rule-group version drift check.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `waf`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3 that has operator-readable surface text:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `Rules==[]` with `DefaultAction.Allow` (lets every request through) | 2 | Warning | `~` | S2, S3, S4, S5 | `web ACL has no rules` |
| `GetLoggingConfiguration` reports no destination for this web ACL under any `LogScope` | 2 | Warning | `~` | S2, S3, S4, S5 | `no logging configuration` |
| the web ACL protects nothing (`ListResourcesForWebACL`, and `ListDistributionsByWebACLId` and `ListDistributionTenantsByCustomization` for `CLOUDFRONT`) | 2 | Warning | `~` | S2, S3, S4, S5 | `not associated with any resource` |

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes — every WAF finding carries its cause in the Status column (`web ACL has no rules`, `no logging configuration`, `not associated with any resource`), so the row colour and that text tell the operator exactly which configuration gap exists without opening detail.

### 4.2 On-Demand Detail Enrichment

Opening the detail, YAML, or JSON view reads the web ACL. List views are never affected.

- AWS API: `GetWebACL`, in the scope of the ACL
- Payload: `DefaultAction`, `Rules` in priority order, and the rule groups a Firewall Manager policy runs before and after them, `PreProcessFirewallManagerRuleGroups` and `PostProcessFirewallManagerRuleGroups` ([API_WebACL](https://docs.aws.amazon.com/waf/latest/APIReference/API_WebACL.html)), as AWS returns them
- Cache: none — an operator watches a changed rule take effect
- Failure: a flash message; the rows of a refused read show `not read: <cause>`, and everything else that was read is shown

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").

## 6. Citations

- Contract row and related targets — `docs/related-resources.md` § `waf` (targets: `alarm`, `apigw`, `cf`, `ct-events`, `elb`, `logs`).
- Wave 1 = None, Wave 2 signals — `docs/attention-signals.md § Signals § SECURITY & IAM` row `waf`.
- Wave 3 signals — `docs/attention-signals.md § Not yet implemented`.
- Read-only invariant — `docs/architecture.md` § "What is a9s?".
- `WebACL` shape (`Rules`, `DefaultAction`, `ARN`, `Id`, `Name`, `VisibilityConfig`) — `AWS SDK Go v2 — service/wafv2/types.WebACL`.
- `WebACLSummary` shape (list-response fields: `ARN`, `Description`, `Id`, `LockToken`, `Name`) — `AWS SDK Go v2 — service/wafv2/types.WebACLSummary`.
- `DefaultAction.Allow` / `DefaultAction.Block` discriminator — `AWS SDK Go v2 — service/wafv2/types.DefaultAction § Allow, Block`.
- `Rule` shape (`Name`, `Priority`, `Statement`, `Action`, `VisibilityConfig`) — `AWS SDK Go v2 — service/wafv2/types.Rule`.
- `alarm` discovery via CloudWatch alarm `Dimensions` with `Namespace=AWS/WAFV2` and `WebACL` dimension — a9s-devops (2026-04-20): possible=yes, worth=yes. CloudWatch's WAFV2 namespace emits `BlockedRequests`/`AllowedRequests` with a `WebACL` dimension on the ACL name; reverse-scan of the already-loaded alarm list matches the operator's pattern of binding alarms to their protected resource.
- `apigw` / `elb` discovery via `ListResourcesForWebACL` per ACL (`ResourceType=API_GATEWAY` | `APPLICATION_LOAD_BALANCER`, Regional scope) — a9s-devops (2026-04-20): possible=yes, worth=yes. This is the only WAF-side API that enumerates protected regional resources; cost is one call per ACL per resource type, bounded and cheap.
- `cf` discovery via `cloudfront:ListDistributionsByWebACLId` and `cloudfront:ListDistributionTenantsByCustomization` for `Scope=CLOUDFRONT` ACLs (REGIONAL ACLs resolve to 0 without a call) — a9s-devops (2026-04-20): possible=yes, worth=yes. `ListResourcesForWebACL` does not cover the CloudFront scope, so the association is enumerated from the CloudFront side; bounded pages per ACL.
- `logs` discovery via `GetLoggingConfiguration` per ACL, filtering `LogDestinationConfigs[]` ARNs that begin with `arn:aws:logs:` — a9s-devops (2026-04-20): possible=yes, worth=yes. WAF logging also supports Kinesis Firehose and S3 sinks; only CW Logs destinations bind to the `logs` panel target.
- `~` severity for `Rules==[]`: an empty ACL is a config hygiene concern, not an active security regression — the ACL simply does nothing — a9s-devops (2026-04-20): possible=yes, worth=yes. The signal is raised only with the allow-all default: zero rules under `DefaultAction.Block` stop every request, which is not an absence of protection.
- List text and detail text wording for both Wave 2 signals — generated per the output-template §4 rules (≤40 char S4, no jargon, state + cause).

<!-- BEGIN GENERATED: header -->
waf — SECURITY & IAM. Status key: `state` — the column naming it is the status column, and no fetcher writes it, so the cell is the finding phrase.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| waf.orphan | not associated with any resource | warn | wave2 | This web ACL is not attached to any resource it can protect — a load balancer, gateway stage, GraphQL endpoint, user pool, App Runner service, Verified Access instance or distribution — so none of its rules are inspecting traffic. Associate it with the resource it was written for, or delete it. |
| waf.no-logging | no logging configuration | warn | wave2 | This web ACL is not writing request logs anywhere, so a blocked or allowed request leaves no trace to investigate an incident with. Attach a logging configuration pointing at a Kinesis Firehose stream, S3 bucket, or CloudWatch log group. |
| waf.no-rules | web ACL has no rules | warn | wave2 | This web ACL contains no rules and its default action is Allow, so every request reaches the protected resource and the ACL provides no protection at all. Add rule groups or custom rules, or remove the ACL so it does not read as coverage it is not providing. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| elb | Load Balancers | no |
| apigw | API Gateways | no |
| cf | CloudFront | yes |
| alarm | CloudWatch Alarms | yes |
| logs | Log Groups | no |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
