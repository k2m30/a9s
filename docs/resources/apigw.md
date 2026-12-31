---
shortName: apigw
name: API Gateways
awsApiRef: https://docs.aws.amazon.com/apigatewayv2/latest/api-reference/apis.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# apigw — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `apigw`
- **Display name**: API Gateways
- **AWS API reference**: <https://docs.aws.amazon.com/apigatewayv2/latest/api-reference/apis.html>
- **List API**: `apigatewayv2:GetApis` (plus REST v1 `apigateway:GetRestApis` for v1 APIs — see §1 note).
- **Describe API (if any)**: `apigatewayv2:GetStages` and `GetRoutes` per HTTP/WebSocket API, `apigateway:GetStages` and `GetDeployment` per REST API (Wave 2).

The list row identifies the API by `Name` and `ApiId`; protocol (`ProtocolType` = `HTTP` or `WEBSOCKET` for v2) is a useful disambiguator since one account can hold REST, HTTP, and WebSocket APIs with similar names.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `acm`, `alarm`, `cf`, `ct-events`, `elb`, `kms`, `lambda`, `logs`, `role`.

### `acm`

- **Why related**: Custom-domain TLS certificate — the cert that terminates TLS on the API's custom domain. If it expires the custom domain stops serving.
- **How discovered**: call `apigatewayv2:GetDomainNames` (account-wide) and `apigatewayv2:GetApiMappings` per domain; read `DomainNameConfigurations[].CertificateArn` and match API mappings back to this `ApiId`; a domain `GetApiMappings` maps nothing on is read again through `apigateway:GetBasePathMappings`, how an edge-optimized domain maps REST APIs ([how-to-edge-optimized-custom-domain-name](https://docs.aws.amazon.com/apigateway/latest/developerguide/how-to-edge-optimized-custom-domain-name.html)); a domain whose `routingMode` reads routing rules counts the APIs its rules' `InvokeApi.ApiId` name (`apigatewayv2:ListRoutingRules`, [rest-api-routing-mode](https://docs.aws.amazon.com/apigateway/latest/developerguide/rest-api-routing-mode.html)) — a9s-devops: cert→custom-domain→api is the only AWS-exposed chain.
- **Count shown**: yes.

### `alarm`

- **Why related**: Stage latency/error alarms watching this API.
- **How discovered**: reverse-scan the already-loaded `alarm` list for `Namespace=="AWS/ApiGateway"` with `Dimensions` containing `ApiName`/`ApiId` matching this API — a9s-devops: standard CloudWatch dimension convention for APIGW alarms, no extra API call needed when the alarm list is already loaded in the sweep.
- **Count shown**: yes.

### `cf`

- **Why related**: APIGW often fronted by CloudFront for edge caching, WAF, and a friendlier hostname.
- **How discovered**: reverse-scan the already-loaded `cf` list for an origin whose host is this API's own invoke host — the label before `.execute-api.` is the API's id, whole, so another API whose id merely contains this one's is not a match — a9s-devops: the CloudFront origin hostname is the only place that reveals the upstream API without walking APIGW configs.
- **Count shown**: yes.

### `elb`

- **Why related**: VpcLink NLB backend — HTTP APIs use a VpcLink backed by a Network Load Balancer to reach private VPC services.
- **How discovered**: Load balancers behind the API's private integrations: an HTTP API's `VPC_LINK` integration `IntegrationUri` is an ALB or NLB listener ARN, which names its load balancer (a Cloud Map service ARN names none and leaves a lower bound) ([apis-apiid-integrations](https://docs.aws.amazon.com/apigatewayv2/latest/api-reference/apis-apiid-integrations.html)); a REST API's `VPC_LINK` integration reaches the `targetArns` of its VPC link ([API_VpcLink](https://docs.aws.amazon.com/apigateway/latest/api/API_VpcLink.html)).
- **Count shown**: yes.

### `kms`

- **Why related**: KMS key referenced by Lambda integrations. Golden doc notes this is a **weak pair**: API Gateway itself exposes no direct KMS field.
- **How discovered**: KMS key referenced by Lambda integrations (weak pair: no direct API GW KMS field; follows Lambda integration FunctionConfiguration.KMSKeyArn); a REST API's integrations from `GetResources` ([API_GetResources](https://docs.aws.amazon.com/apigateway/latest/api/API_GetResources.html)).
- **Count shown**: yes.

### `lambda`

- **Why related**: Lambda integrations — the most common APIGW backend.
- **How discovered**: Lambda integrations: an HTTP or WebSocket API's `GetIntegrations`, a REST API's method integrations from `GetResources` with the `methods` embed ([API_GetResources](https://docs.aws.amazon.com/apigateway/latest/api/API_GetResources.html)).
- **Count shown**: yes.

### `logs`

- **Why related**: API access log destination — the log group that stores per-request access entries for the stage.
- **How discovered**: read `Stage.AccessLogSettings.DestinationArn` on each stage returned by `apigatewayv2:GetStages`; match to the already-loaded `logs` list by log-group ARN — a9s-devops: stage access logs are the single operator-visible log surface; execution logs live on a different per-method path and are rarely what on-call wants first.
- **Count shown**: yes.

### `role`

- **Why related**: Invocation/authorizer role — the IAM role APIGW assumes to call the integration target or to run a request authorizer.
- **How discovered**: Invocation/authorizer roles: integration credentials (`CredentialsArn`, or a REST method integration's `credentials`) and authorizer credentials (`AuthorizerCredentialsArn`, or a REST authorizer's `authorizerCredentials`) matched against the loaded `role` cache ([API_GetResources](https://docs.aws.amazon.com/apigateway/latest/api/API_GetResources.html)).
- **Count shown**: yes.

### `ct-events`

- **Why related**: Audit trail for API changes — who created/updated/deleted the API, stages, routes, integrations.
- **How discovered**: universal pivot — applies to every registered type; see docs/related-resources.md §Policy.
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [GetStages](https://docs.aws.amazon.com/apigateway/latest/api/API_GetStages.html)

Transcribed from `docs/attention-signals.md § Signals § DNS & CDN` row `apigw`.

### 3.1 Wave 1 — zero extra API calls

No Wave 1 signals — the list API does not return fields usable for attention.

`apigatewayv2:GetApis` returns `Api` structs whose visible fields are `Name`, `ApiId`, `ApiEndpoint`, `ProtocolType`, `CreatedDate`, `Description`, `Version`, `Tags` — none of which carry a deployment/health state (confirmed from `AWS SDK Go v2 — apigatewayv2/types.Api`). Every row is Healthy at Wave 1; attention must come from Wave 2.

### 3.2 Wave 2 — bounded extra API calls

- **Signal**: no stage of the API carries a `DeploymentId` (no stage at all, or only stages never deployed), read in the same `GetStages` pass the stage checks use.
  - **State bucket**: Warning.
  - **API call**: `apigatewayv2:GetStages` per HTTP/WebSocket API, `apigateway:GetStages` per REST API.
  - **Cost shape**: per-resource.

- **Signal**: a deployed stage carries a configuration gap with no code of its own.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

Whether a caller is checked is read off each method's or route's `AuthorizationType`: an authorizer guards only the methods that name it, so how many authorizers the API defines is not evidence. For a REST API the methods are what each deployed stage serves: "Every time you update an API, you must redeploy the API" ([Deploy REST APIs](https://docs.aws.amazon.com/apigateway/latest/developerguide/how-to-deploy-api.html)), so the editable definition `GetResources` returns is not what callers reach. Each deployment a stage serves, its own and the canary deployment its `CanarySettings` name, is read once with `GetDeployment` and the `apisummary` embed, "a summary of the RestApi at the date and time that the deployment resource was created" ([API_GetDeployment](https://docs.aws.amazon.com/apigateway/latest/api/API_GetDeployment.html)). An HTTP or WebSocket stage that auto-deploys ("updates to an API automatically trigger a new deployment", [Stages](https://docs.aws.amazon.com/apigatewayv2/latest/api-reference/apis-apiid-stages.html)) serves the current routes, read with `GetRoutes`. An HTTP stage that does not serves its deployment, read with `ExportApi` and the stage's name, which exports that stage rather than "the latest API configuration" ([ExportApi](https://docs.aws.amazon.com/apigatewayv2/latest/api-reference/apis-apiid-exports-specification.html)); a route with no security requirement in the export is open. Export covers HTTP APIs only ([Export HTTP APIs](https://docs.aws.amazon.com/apigateway/latest/developerguide/http-api-export.html)), so a WebSocket stage that does not auto-deploy has no read of what it serves and leaves the route verdict not inspected (`deployed routes not readable`). A method or route is open when its `AuthorizationType` is `NONE`; an `OPTIONS` method answers the CORS preflight and is not counted. A WebSocket API authorizes on its `$connect` route alone, and one without a `$connect` route accepts every connection. A refused `GetStages` decides no exposure: nothing says which deployment serves callers. A refused deployment, method or route read with no open method found leaves the row not inspected. The finding's row counts the distinct open methods or routes (`Open methods` / `Open routes`). An API no stage deploys answers no caller, so it carries the no-deployed-stage signal and never the no-authorization one. The related panel's REST `GetResources` asks for the largest page (500) and every call the SDK client sends stays inside the account quota AWS states as "5 requests every 2 seconds per account", which cannot be increased; a call whose context ends while it waits for the quota is not sent and holds no place in it.

- **Signal**: internet-facing REST API with a method that authorizes no caller and no scoped resource policy.
  - **Scoped resource policy**: a policy in which no wildcard grant survives unscoped. That covers a policy that grants only named principals, one with Deny statements only, one whose wildcard grant an unconditional Deny removes, one whose wildcard grant sits under a restrictive condition, and one fenced by a Deny to an account, organisation, VPC endpoint, address range or the principals a NotPrincipal block names. For a method with no IAM authorization, API Gateway admits an anonymous caller only when the policy grants it and no Deny matches: the policy is read for each open method of each deployed stage against the ARNs of the requests that method serves, `arn:partition:execute-api:region:account-id:api-id/stage/http-method/resource-path` ([ARN format](https://docs.aws.amazon.com/apigateway/latest/developerguide/arn-format-reference.html)): an `ANY` method serves every verb, and a path parameter or a greedy `{proxy+}` any value, so a grant that reaches one of those requests opens the method and a grant on another stage, verb or path opens nothing. API Gateway stores the `execute-api:/…` shorthand as the full ARN: "API Gateway converts the abbreviated syntax to the full ARN when you save the policy" ([resource policy examples](https://docs.aws.amazon.com/apigateway/latest/developerguide/apigateway-resource-policies-examples.html)). The ARN names the session's Region and account; when either is unknown, an API whose policy decides an open method is not inspected. A condition that holds for a request without the key (a `ForAllValues:` operator), or that names the API itself (`aws:ResourceAccount`, `aws:ResourceOrgID`, `aws:ResourceOrgPaths`), scopes nobody. API Gateway returns the policy JSON-escaped; it is read unescaped. A policy that does not parse leaves the row not inspected, never flagged.
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: private REST API, or HTTP or WebSocket API, with a method or route that authorizes no caller.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: a stage with no access log settings.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: a REST stage with `TracingEnabled == false`.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: a REST stage variable whose value scans as a credential.
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: CloudWatch `5XXError`/`4XXError`.
- OUT OF SCOPE: `GetUsagePlans` quota-breach detection.

### 3.4 On-Demand Detail Enrichment

Opening the detail, YAML, or JSON view reads the API's stages. List views are never affected.

- AWS API: `GetStages` (API Gateway for a REST API, API Gateway V2 for an HTTP or WebSocket API, every page up to the page cap)
- Payload: each stage's name, deployment, throttle, access log settings and variables, and for an HTTP API its last deployment status, as AWS returns them
- Cache: none — a deployment moves a stage
- Failure: a flash message; the row shows `not read: <cause>`. A list that stopped before its last page shows the stages read, and Attention reads `not inspected: <cause>`

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `apigw`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| No stage carries a `DeploymentId` | 2 | Warning | `~` | S2, S3, S4, S5 | `no deployed stages` |
| a deployed stage carries a configuration gap with no code of its own | 2 | Warning | `~` | S2, S3, S4, S5 | `stage configuration issues` |
| internet-facing REST API with a method whose `AuthorizationType` is `NONE` and no scoped resource policy | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `internet-facing with no authorizer` |
| private REST API, or HTTP or WebSocket API, with a method or route whose `AuthorizationType` is `NONE` | 2 | Warning | `~` | S2, S3, S4, S5 | `no authorizer` |
| a stage with no access log settings | 2 | Warning | `~` | S2, S3, S4, S5 | `no access logs` |
| a REST stage with `TracingEnabled == false` | 2 | Warning | `~` | S2, S3, S4, S5 | `X-Ray tracing off` |
| a REST stage variable whose value scans as a credential | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `credential in stage variables` |

Notes on the single row above:

- Severity is `~` (informational), not `!` — an undeployed API costs nothing and breaks nothing external; it's a cleanup/audit concern, not a page-the-on-call concern. The operator benefits from seeing the hint without the `issues:N` count in the menu climbing. If the team later decides undeployed APIs are a real problem (e.g. governance rule), promote to `!` in a follow-up — the spec change is the contract, not a code change.
- REST v1 APIs render entirely blank in S4 because a9s does not currently enrich v1 stages. This is an intentional omission documented in §3.2. The operator will see v1 and v2 mixed in the list and — critically — **no silent red rows** appear for v1 simply because stage enrichment is off. Silence is the correct UX when the tool has nothing factual to say.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes for v2 — a yellow row reading `no deployed stages` is self-explanatory — and yes for v1 by design, because v1 rows carry no enrichment today and therefore never surface a false alarm; the cost is that a genuinely broken v1 API won't surface either, which is a known gap the operator learns from the tool's docs, not from a surprise.

## 5. Out of Scope

- All §3.3 Wave 3 signals (CloudWatch `5XXError`/`4XXError`; `GetUsagePlans` quota-breach detection).
- REST v1 stage enrichment — not currently wired; documented as a known caveat rather than a TBD.
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").
- `vpce` discovery for HTTP v2 APIs via resource-policy parse — a9s-devops: possible=yes but brittle (string match on a JSON policy document), worth=no today. v1 `EndpointConfiguration.VpcEndpointIds` is the supported path; v2 remains a gap until a cleaner API field is added by AWS.

## 6. Citations

- `apigw` shortName + contract row — `docs/related-resources.md` § `apigw` (table row and "Per-target reasoning" subsection).
- Related targets (`acm`, `alarm`, `cf`, `ct-events`, `elb`, `kms`, `lambda`, `logs`, `role`) — `docs/related-resources.md` § `apigw`. `r53`, `sfn`, `sns`, `vpce` and `waf` carry no panel row — `docs/related-resources.md` § Explicitly excluded.
- Wave 1 = None; Wave 2 = `GetStages` per v2 API, no deployed stage → Warning — `docs/attention-signals.md § Signals § DNS & CDN` row `apigw`. The CloudWatch error rates and the `GetUsagePlans` quota-breach check are deferred — `docs/attention-signals.md § Not yet implemented`.
- `Api` struct fields (no `Status` field on list response; `ProtocolType`, `ApiId`, `Name`, `CreatedDate`) — `AWS SDK Go v2 — apigatewayv2/types.Api`.
- `Stage.AccessLogSettings`, `Stage.DeploymentId` (used to detect "no deployed stage") — `AWS SDK Go v2 — apigatewayv2/types.Stage § AccessLogSettings, DeploymentId`.
- `acm` discovery via `GetDomainNames` + `GetApiMappings` with `DomainNameConfigurations[].CertificateArn` — a9s-devops (2026-04-20): possible=yes, worth=yes. Cert expiry is a known outage vector for custom-domain APIs and operators want a direct pivot from the API to the cert.
- `alarm` discovery via reverse scan on `Namespace=AWS/ApiGateway` dimensions — a9s-devops (2026-04-20): possible=yes, worth=yes. Standard CloudWatch dimension convention, no extra API call when alarm list is already loaded.
- `cf` discovery via reverse scan on `Origins[].DomainName` matching `execute-api` — a9s-devops (2026-04-20): possible=yes, worth=yes. CloudFront origin hostname is the only AWS-exposed link.
- `elb` discovery via the private integration's `IntegrationUri` listener ARN — the field the integration records its backend in; a VPC link's subnets and security groups are shared by every load balancer placed in them.
- `kms` discovery is transitive via Lambda integration — a9s-devops (2026-04-20): possible=yes, worth=marginal. Keep per golden-doc contract; low-value but cheap since Lambda panel already resolves KMS.
- `lambda` discovery via `GetIntegrations` parsing Lambda function ARN in `IntegrationUri` — a9s-devops (2026-04-20): possible=yes, worth=yes. Highest-traffic pivot for this resource type.
- `logs` discovery via `Stage.AccessLogSettings.DestinationArn` — a9s-devops (2026-04-20): possible=yes, worth=yes. Stage access logs are the first log surface an operator wants when an API misbehaves.
- `r53` budget exclusion — `docs/related-resources.md` § Explicitly excluded.
- `role` discovery via `GetIntegrations.CredentialsArn` + `GetAuthorizers.AuthorizerCredentialsArn` — a9s-devops (2026-04-20): possible=yes, worth=yes. These are the only two APIGW-assumed-role fields.
- `sfn` budget exclusion — `docs/related-resources.md` § Explicitly excluded.
- `sns` budget exclusion — `docs/related-resources.md` § Explicitly excluded.
- `vpce` budget exclusion — `docs/related-resources.md` § Explicitly excluded. The v2 gap is also in §5 Out of Scope.
- `waf` budget exclusion — `docs/related-resources.md` § Explicitly excluded.
- `ct-events` universal-pivot policy — `docs/related-resources.md` § Policy.
- Allowed surfaces S1–S5, Wave→surface mapping, banned-words list, list-text ≤40 chars / detail ≤100 chars — `.claude/skills/a9s-resource-spec/SKILL.md` § "Allowed visualization surfaces" and § "UX rules the spec must enforce" (skill governance, not golden docs).
- Read-only invariant — `docs/architecture.md` § "What is a9s?".
- Severity choice `~` (not `!`) for "no deployed stage" — user decision deferred; current call is a9s-devops (2026-04-20): undeployed API is a cleanup/audit concern, not a page-the-on-call concern; promote to `!` only if governance escalation is adopted.

<!-- BEGIN GENERATED: header -->
apigw — DNS & CDN. Status key: `state` — the column naming it is the status column, and no fetcher writes it, so the cell is the finding phrase.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Applies to | Detail |
| --- | --- | --- | --- | --- | --- |
| apigw.no-deployed-stages | no deployed stages | warn | wave2 | all | This gateway has no deployed stage, so its routes exist in the definition and answer nothing — callers get a not-found from an endpoint that looks configured. Deploy it to a stage, or delete it if it was abandoned. |
| apigw.stage-config-issues | stage configuration issues | warn | wave2 | all | A stage on this endpoint has a default throttling rate or burst limit of 0, so the gateway rejects every request to it with HTTP 429, or has access logging switched off, so it leaves no record of who called it. Set the stage limits above 0 and point its access logs at a log group. |
| apigw.no-authorizer-public | internet-facing with no authorizer | broken | wave2 | all | Nothing checks the caller's identity and no resource policy scopes the caller, so anyone on the internet can call the routes this gateway exposes. Attach an authorizer, or scope the resource policy to the callers that should reach it. |
| apigw.no-authorizer | no authorizer | warn | wave2 | all | Nothing checks the caller's identity, so any client that can reach the network this gateway sits on can call the routes it exposes. Attach an authorizer. |
| apigw.no-access-logs | no access logs | warn | wave2 | all | The stage records no access logs, so a burst of abusive or failing requests leaves nothing to investigate. Point the stage's access logging at a log group. |
| apigw.tracing-off | X-Ray tracing off | warn | wave2 | REST | Requests through this stage are not traced, so a slow or failing integration cannot be followed to its cause. Turn on X-Ray tracing for the stage. |
| apigw.stage-variable-secret | credential in stage variables | broken | wave2 | all | A stage variable holds what looks like a credential, and stage variables are readable by anyone who can read the gateway's configuration. Move the value into Secrets Manager and reference it from the integration. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| logs | Log Groups | yes |
| lambda | Lambda Functions | yes |
| acm | ACM Certificates | yes |
| alarm | CloudWatch Alarms | yes |
| cf | CloudFront | yes |
| elb | Load Balancers | yes |
| kms | KMS Keys | yes |
| role | IAM Role | yes |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
