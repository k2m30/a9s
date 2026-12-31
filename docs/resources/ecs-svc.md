---
shortName: ecs-svc
name: ECS Services
awsApiRef: https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_Service.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# ecs-svc — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `ecs-svc`
- **Display name**: ECS Services
- **AWS API reference**: <https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_Service.html>
- **List API**: `DescribeServices` (invoked per cluster after `ListServices` returns ARNs; `ListServices` itself returns ARNs only — every field a9s renders on the list row comes from the `DescribeServices` response).
- **Describe API (if any)**: Same `DescribeServices` output also carries Wave 2 fields (`deployments[].rolloutState`, `events[]`) — no additional per-service API call. a9s-devops-persona: ECS exposes service state only through `DescribeServices`, batched up to 10 service ARNs per call, so "list" and "describe" are the same wire call in practice.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `alarm`, `cfn`, `eb-rule`, `ecr`, `ecs`, `ecs-task`, `elb`, `logs`, `role`, `secrets`, `sfn`, `sg`, `subnet`, `tg`, `vpc`, `ct-events`.

### `alarm`

- **Why related**: CloudWatch alarms watching the service's CPU, memory, or PendingTaskCount — first signal of capacity/throttling impact.
- **How discovered**: cross-reference the already-loaded `alarm` list by `MetricAlarm.Dimensions[]` containing `{Name: "ClusterName", Value: <cluster>}` AND `{Name: "ServiceName", Value: <service>}` — a9s-devops-persona: ECS service alarms always carry this dimension pair in the `AWS/ECS` namespace, so a cache-scan is sufficient; no extra API call.
- **Count shown**: yes.

### `cfn`

- **Why related**: CloudFormation stack that created the service — infra-as-code provenance.
- **How discovered**: read field `Service.Tags[]` for key `aws:cloudformation:stack-name` or `aws:cloudformation:stack-id`; cross-reference the already-loaded `cfn` list by `StackName` — a9s-devops-persona: CloudFormation stamps these reserved tags on every stack-managed resource including ECS services, so tag lookup is the correct pivot; no API call when `cfn` is already loaded.
- **Count shown**: yes.

### `eb-rule`

- **Why related**: EventBridge scheduled-task rules that target this ECS service — most "cron on ECS" workflows are EB rules with an ECS target.
- **How discovered**: the rules whose `EventPattern` matches an event ECS emits about this service — "ECS Service Action" (`resources` `[<service ARN>]`, `detail.clusterArn`) and "ECS Task State Change" (`detail.group` `service:<name>`, `detail.clusterArn`) ([ecs_service_events](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/ecs_service_events.html), [ecs_task_events](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/ecs_task_events.html)); the pattern is read the way EventBridge reads one — literal lists and every content filter it documents (`prefix`, `suffix`, `anything-but`, `equals-ignore-case`, `exists`, `numeric`, `cidr`, `wildcard`, `""`, `null`, `$or`) ([eb-event-patterns](https://docs.aws.amazon.com/eventbridge/latest/userguide/eb-event-patterns.html), [eb-create-pattern-operators](https://docs.aws.amazon.com/eventbridge/latest/userguide/eb-create-pattern-operators.html)); a pattern it cannot read (an undocumented operator, a malformed filter), a field the events do not carry, or one naming no resource (the source alone) makes the count a lower bound rather than a match. Plus the rules that target the service's cluster (`ListRuleNamesByTarget` on the cluster ARN) with `EcsParameters.TaskDefinitionArn` of the service's task-definition family (`ListTargetsByRule`), whatever their pattern.
- **Count shown**: yes.

### `ecr`

- **Why related**: Container images the service's tasks pull — upstream supply chain for every task launched by this service.
- **How discovered**: resolve `Service.TaskDefinition` → `DescribeTaskDefinition` → `ContainerDefinitions[].Image`; match each image against the loaded `ecr` rows' own `RepositoryUri`, registry host and repository path both equal, with the `:tag` or `@digest` after them naming an image inside the repository — a9s-devops-persona: the task definition is the only place that names the images, and `DescribeTaskDefinition` is one call per distinct `TaskDefinition` ARN (often one per service). Worth it because operators routinely pivot from a failing service to "is the image still there? when was it pushed?".
- **Count shown**: yes.

### `ecs`

- **Why related**: Parent cluster — context for capacity, container-instance pool, cluster-wide settings.
- **How discovered**: read field `Service.ClusterArn`; cross-reference the already-loaded `ecs` list by `Cluster.clusterArn` or `Cluster.clusterName`.
- **Count shown**: yes.

### `ecs-task`

- **Why related**: Running tasks for this service — drill-down to actual container health and exit codes.
- **How discovered**: `ListTasks(cluster=<clusterArn>, serviceName=<serviceName>)` returns task ARNs scoped to the service; cross-reference the already-loaded `ecs-task` list by `Task.Group == "service:<serviceName>"` (Tasks launched by a service carry that group marker) — a9s-devops-persona: `Task.Group` is the reliable link and is returned by `DescribeTasks`; when tasks are preloaded, this is a cache scan with zero extra calls.
- **Count shown**: yes.

### `elb`

- **Why related**: Load balancer fronting the service — user-facing traffic path.
- **How discovered**: resolve via `Service.LoadBalancers[].TargetGroupArn` → the already-loaded `tg` list → `TargetGroup.LoadBalancerArns[]` → cross-reference the already-loaded `elb` list by `LoadBalancer.LoadBalancerArn` — a9s-devops-persona: ECS does not record the LB ARN on the service object; only the target group is attached, so the LB is one hop away through `tg`. No extra API call when `tg` and `elb` are already loaded.
- **Count shown**: yes.

### `logs`

- **Why related**: CloudWatch Log Groups receiving container stdout/stderr — primary runtime diagnostic for task failures.
- **How discovered**: resolve `Service.TaskDefinition` → `DescribeTaskDefinition` → `ContainerDefinitions[].LogConfiguration` read each container's group: `Options["awslogs-group"]` for the `awslogs` driver, and for `awsfirelens` the Fluent Bit CloudWatch output's `log_group_name` ([firelens-taskdef](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/firelens-taskdef.html)), a config file or `log_group_template` leaving a lower bound; cross-reference the already-loaded `logs` list by `logGroupName`. A definition that cannot be read (the call refused, or no ECS client) proves nothing either way, so the row falls back to the log groups whose name carries the family, as candidates without a count — a9s-devops-persona: awslogs is the overwhelmingly common driver for ECS; `Options["awslogs-group"]` names the log group directly.
- **Count shown**: yes.
- **Service log view** (`L`): the newest 200 lines of the service, newest first. Every awslogs container of the task definition is read — its `awslogs-group`, narrowed to its own streams by `LogStreamNamePrefix` = `<awslogs-stream-prefix>/<container name>/` (the awslogs stream name is `<prefix>/<container>/<task-id>`), in its `awslogs-region` through the session's client for that Region — and the containers' lines are merged newest first. Each source is read back from now in windows of doubling width (`FilterLogEvents` answers oldest-first, so each window is read whole). The oldest line shown is newer than every line not shown; Load More continues with the next older 200. A window that does not fit the bounded read (100 calls per source, and for each source its share of the 30 s a list read has, in which `FilterLogEvents` allows 5 to 25 calls a second by Region) is left unread and the view is marked partial; Load More retries it narrowed to a quarter of its width, so every press makes progress. A single millisecond that alone does not fit shows what was read of it, is marked partial, and Load More continues it from the `FilterLogEvents` `nextToken` where the read stopped. Rows are keyed by `eventId`. A line read in another Region carries that Region, and its console link (`o`) opens that Region's console.

### `role`

- **Why related**: Service role + task-level execution and task roles — IAM surface that gates service operations and in-container AWS access.
- **How discovered**: `Service.RoleArn`, and the task definition's `taskRoleArn` and `executionRoleArn` ([API_TaskDefinition](https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_TaskDefinition.html)).
- **Count shown**: yes.

### `secrets`

- **Why related**: Secrets Manager secrets injected as container env vars — rotation or deletion here surfaces as task-launch failures.
- **How discovered**: Secrets Manager secrets the task definition references: container `secrets[].valueFrom` and `logConfiguration.secretOptions[].valueFrom` by ARN, a bare name there being an SSM parameter ([API_Secret](https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_Secret.html)), and `repositoryCredentials.credentialsParameter` by ARN or, in the task's Region, by name ([API_RepositoryCredentials](https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_RepositoryCredentials.html)).
- **Count shown**: yes.

### `sfn`

- **Why related**: Step Functions state machines that launch tasks in this service via the `ecs:runTask.sync` integration — relevant for orchestrated batch/pipeline workloads.
- **How discovered**: `DescribeStateMachine` for each loaded state machine; a Task state whose `Resource` is the `ecs:runTask` integration runs the service's task-definition family when its `TaskDefinition` — in `Parameters` (JSONPath) or `Arguments` (JSONata), as a family, `family:revision` or an ARN — has that family ([connect-ecs](https://docs.aws.amazon.com/step-functions/latest/dg/connect-ecs.html)). A family that is a prefix of another is a different family. A `TaskDefinition` given by a path or a JSONata expression cannot be read and leaves the count a lower bound.
- **Count shown**: unknown — a9s-devops-persona: depends on whether SFN definitions are preloaded in the cross-reference cache; if only the list is loaded, count is 0 or omitted rather than fetched live.

### `sg`

- **Why related**: Security groups attached to the service's awsvpc-mode ENIs — network-reachability troubleshooting.
- **How discovered**: read field `Service.NetworkConfiguration.AwsvpcConfiguration.SecurityGroups[]`; cross-reference the already-loaded `sg` list by `SecurityGroup.GroupId`. a9s-devops-persona: only populated for services using awsvpc networking (Fargate is always awsvpc; EC2 launch type may be bridge/host, in which case the count is 0).
- **Count shown**: yes.

### `subnet`

- **Why related**: Subnets the service's tasks launch into — AZ coverage and IP-exhaustion troubleshooting.
- **How discovered**: read field `Service.NetworkConfiguration.AwsvpcConfiguration.Subnets[]`; cross-reference the already-loaded `subnet` list by `Subnet.SubnetId`. Populated only for awsvpc networking.
- **Count shown**: yes.

### `tg`

- **Why related**: Target groups receiving the service's tasks as targets — load-balancer health and routing.
- **How discovered**: read field `Service.LoadBalancers[].TargetGroupArn`; cross-reference the already-loaded `tg` list by `TargetGroup.TargetGroupArn`.
- **Count shown**: yes.

### `vpc`

- **Why related**: Parent VPC of the service's subnets — network-boundary context.
- **How discovered**: derive via `Service.NetworkConfiguration.AwsvpcConfiguration.Subnets[0]` → already-loaded `subnet` entry → `Subnet.VpcId`; cross-reference the already-loaded `vpc` list by `Vpc.VpcId`. a9s-devops-persona: VPC is never on the Service object directly; the subnet list is the only reliable hop.
- **Count shown**: yes.

### `ct-events`

- **Why related**: Audit trail for service changes (UpdateService, CreateService, DeleteService, force-new-deployment). Universal pivot — applies to every registered type; see docs/related-resources.md §Policy.
- **How discovered**: `LookupEvents(ResourceName=<serviceName>)` or filter by `EventSource=ecs.amazonaws.com` and `Resources[].ResourceName`.
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeServices](https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_DescribeServices.html)

Transcribed from `docs/attention-signals.md § Signals § COMPUTE` row `ecs-svc`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

> Note: every Wave 1 signal below reads a field from the `DescribeServices` response body. ECS's `ListServices` returns ARNs only, so a9s already issues `DescribeServices` as part of the "list load" for this type; Wave 1 here means "readable from the list-load response without any additional API call."

- **Signal**: `Service.status == "DRAINING"`.
  - **State bucket**: Warning.
  - **How obtained**: `Service.Status` field on the list-load response.

- **Signal**: `Service.status == "INACTIVE"`.
  - **State bucket**: Broken.
  - **How obtained**: `Service.Status` field on the list-load response.

- **Signal**: `desiredCount > 0` AND `runningCount == 0` (Wave 1, no context).
  - **State bucket**: Broken.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `Service.runningCount < Service.desiredCount`.
  - **State bucket**: Warning.
  - **How obtained**: compare `Service.RunningCount` and `Service.DesiredCount` on the list-load response. No awareness of active deployments at this stage — a running deployment is the common benign cause and is distinguished in Wave 2.

A service `DescribeServices` did not describe is KEPT with its name and cluster: `details denied` (Warning) when the call was refused for authorization, `details unavailable` (Warning) when it failed otherwise or left the service out. A service the call reports `MISSING` is dropped. A refused batch no longer fails the whole page. Wave 2 does not send `DescribeServices` again for a kept service: its finding already states that call failed. The Service Tasks child view keeps a task `DescribeTasks` did not describe the same way.

- **Signal**: `DescribeServices` was denied for this service.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `DescribeServices` did not answer for this service.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `status` is a value the ECS API Reference does not list
  - **State bucket**: Warning. The row is not shown clean; the value AWS sent is in the phrase
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal.

> Note: these signals reuse the same `DescribeServices` response body Wave 1 reads (deployments, events are on the Service object) — no additional API call is required. The Wave-1/Wave-2 split here is about *what a9s interprets*, not about extra calls; see `docs/attention-signals.md § Signals § COMPUTE` row `ecs-svc`.

- **Signal**: `Service.deployments[].rolloutState == FAILED`.
  - **State bucket**: Broken.
  - **API call**: none beyond list-load (`DescribeServices` response already carries `deployments[]`).
  - **Cost shape**: per-resource (amortised — `DescribeServices` batches 10 services per call).

- **Signal**: `Service.runningCount < Service.desiredCount` AND no active `deployments[]` entry with `status == "PRIMARY"` and `rolloutState == "IN_PROGRESS"`.
  - **State bucket**: Broken.
  - **API call**: none beyond list-load.
  - **Cost shape**: per-resource (amortised).

- **Signal**: `Service.events[]` contains a message matching `"unable to place"` OR `"ELB health checks failed"` with `createdAt` within the last 10 minutes.
  - **State bucket**: Broken.
  - **API call**: none beyond list-load (`Events[]` is a rolling buffer of up to 100 most-recent events on the Service object).
  - **Cost shape**: per-resource (amortised).

- **Signal**: `events[]` matches `ELB health checks failed` ≤10m.
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: deployment circuit-breaker triggered (inferred from `Service.deployments[]` entry with `rolloutState == "FAILED"` plus `DeploymentConfiguration.DeploymentCircuitBreaker.Enable == true`).
  - **State bucket**: Broken.
  - **API call**: none beyond list-load.
  - **Cost shape**: per-resource (amortised).

- **Signal**: `awsvpcConfiguration.assignPublicIp == ENABLED`.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: CloudWatch `CPUUtilization`/`MemoryUtilization` p99 per service.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `ecs-svc`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `DescribeServices` was denied for this service | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `details denied` |
| `DescribeServices` did not answer for this service | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `details unavailable` |
| `status == DRAINING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `draining` |
| `status == INACTIVE` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `inactive (service deleted)` |
| `desiredCount > 0` AND `runningCount == 0` (Wave 1, no context) | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `no tasks running` |
| `runningCount < desiredCount` (Wave 1, no context) | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `running below desired count` |
| `deployments[].rolloutState == FAILED` | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `not running its desired tasks` |
| `runningCount < desiredCount` AND no IN_PROGRESS deployment | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `not running its desired tasks` |
| `events[]` matches `unable to place` ≤10m | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `not running its desired tasks` |
| `events[]` matches `ELB health checks failed` ≤10m | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `not running its desired tasks` |
| deployment circuit-breaker triggered | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `not running its desired tasks` |
| `awsvpcConfiguration.assignPublicIp == ENABLED` | 2 | Warning | `~` | S2, S3, S4, S5 | `tasks get public IPs` |
| `status` is a value the ECS API Reference does not list | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<status> (unrecognised)` |

Rules for filling list and detail text:

- Banned words (internal jargon must never appear here): `Wave 1`, `Wave 2`, `Wave 3`, `finding`, `enrichment`, `probe`, `truncated`, `lower bound`, `bucket`, `severity`. Applied.
- A bare state keyword (`DORMANT`, `stopped`, `available`, `failed`, `ACTIVE`, `INACTIVE`, `DRAINING`) in the List text column is not acceptable. Pair it with the cause, or put the cause in the adjacent description column. Applied — every row above pairs state with the operator-visible reason (e.g. `running 2/4: no active deploy` rather than bare `INACTIVE`).
- For signals that legitimately have no operator-actionable cause (e.g. pure `Healthy`), the row is omitted — `ACTIVE` healthy services render S4 blank and do not appear in §4.
- Keep the List text short enough to fit: ≤ 40 chars. The Detail cell quotes the finding's Detail constant verbatim, however long it is. Verified on every row.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes — every red row carries a specific cause in the Status column (`no tasks running`, `not running its desired tasks`, `inactive (service deleted)`), and a yellow one reads `running below desired count` or `draining`, so the on-call engineer can triage (capacity vs. health-check vs. scheduler) directly from the list; the detail pane is only needed to read the full event message and pivot to `tg` / `ecs-task` / `logs`.

## 4.2 On-Demand Detail Enrichment

Opening the detail, YAML, or JSON view reads the task definition the service runs. List views are never affected.

- AWS API: `DescribeTaskDefinition` of `Service.TaskDefinition`. A service with an `EXTERNAL` deployment controller names none ([API_CreateService](https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_CreateService.html)); its definition is the one of its `PRIMARY` task set, and with no such task set nothing is read
- Payload: the container definitions (image, command, health check, ports, log configuration, environment as AWS returns it), the task role, the execution role, CPU, memory and volumes
- Cache: one answer per revision per session, because a revision never changes. A refusal is not kept: the next open or Ctrl+R asks again
- Failure: a flash message; the rows of a refused read show `not read: <cause>`, and everything else that was read is shown

A task of the Service Tasks child view reads the revision it runs (`Task.TaskDefinitionArn`) and shows the same containers, roles and volumes, with the same cache.

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above): CloudWatch CPU/Memory p99 per service.
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings, derived list-level banners, ceremonial "Background Check" headers.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").
- Per-resource CloudWatch metric sampling (budget excluded — Wave 3).

## 6. Citations

One bullet per claim in §§2–4.1. Citation sources, in order of authority:

- `ecs-svc` related-targets contract — `docs/related-resources.md` § `Per-type contract` row `ecs-svc` (16 targets: `alarm, cfn, ct-events, eb-rule, ecr, ecs, ecs-task, elb, logs, role, secrets, sfn, sg, subnet, tg, vpc`).
- `sg` discovered via `AwsvpcConfiguration.SecurityGroups` — `docs/related-resources.md` § `ecs-svc`.
- `subnet` discovered via `AwsvpcConfiguration.Subnets` — `docs/related-resources.md` § `ecs-svc`.
- `tg` discovered via `Service.LoadBalancers[].TargetGroupArn` — `docs/related-resources.md` § `ecs-svc`.
- `vpc` implied via `AwsvpcConfiguration` subnets — `docs/related-resources.md` § `ecs-svc`.
- `role` via `Service.RoleArn` — `docs/related-resources.md` § `ecs-svc`.
- `ecs` as parent cluster — `docs/related-resources.md` § `ecs-svc`.
- `ecs-task.Group == "service:<name>"` — `docs/related-resources.md` § `ecs-task`.
- `elb` via TG hop — `docs/related-resources.md` § `ecs-svc` (`Load balancer fronting the service (via TG)`).
- `eb-rule` as scheduled-tasks pivot — `docs/related-resources.md` § `ecs-svc` (`Scheduled tasks are EB-driven`).
- `cfn` as stack provenance — `docs/related-resources.md` § `ecs-svc`.
- `alarm` as CPU/Memory/PendingTasks watchers — `docs/related-resources.md` § `ecs-svc`.
- `logs` as task container logs — `docs/related-resources.md` § `ecs-svc`.
- `ct-events` universal pivot — `docs/related-resources.md` § `Policy` item 4.
- `ecr`, `secrets`, `sfn` listed in contract with audit-count reasoning — `docs/related-resources.md` § `ecs-svc` (`Mentioned by 1/6 independent DevOps audits`).
- a9s-devops persona — `ecr` workflow rationale (task-definition parse, image-URI match) — persona (2026-04-20): possible=yes, worth=yes. Task definition is the only place that names images; operators pivot from failing service to "is the image still there?". No extra calls beyond one `DescribeTaskDefinition` per distinct task-def ARN.
- a9s-devops persona — `logs` workflow rationale (awslogs driver + `awslogs-group` option) — persona (2026-04-20): possible=yes, worth=yes. awslogs is the overwhelmingly common driver; reuses the same `DescribeTaskDefinition` call.
- a9s-devops persona — `secrets` workflow rationale (container env `Secrets[].ValueFrom`) — persona (2026-04-20): possible=yes, worth=yes. Deleted-or-scheduled-for-deletion secrets are a common task-launch failure cause; reuses the task-def call.
- a9s-devops persona — `sfn` pivot is indirect — persona (2026-04-20): possible=yes, worth=yes (if SFN definitions preloaded), else count unknown. No first-class field on the service links to SFN; detection requires scanning state-machine definition JSON for `ecs:runTask.sync` steps. When pipelines break, operators ask "what state machine drove this run?", so the pivot stays in the panel with count=unknown rather than being dropped.
- a9s-devops persona — `alarm` via `ClusterName`+`ServiceName` dimension pair — persona (2026-04-20): possible=yes, worth=yes. `AWS/ECS` namespace alarms use this exact dimension pair; pure cache scan.
- a9s-devops persona — `eb-rule` via `ListTargetsByRule` `EcsParameters` — persona (2026-04-20): possible=yes, worth=yes. EventBridge is the canonical way to schedule ECS tasks; the target carries the cluster ARN.
- a9s-devops persona — `vpc` must route through `subnet` — persona (2026-04-20): possible=yes, worth=yes. No VpcId on the Service object; subnet is the only reliable hop.
- a9s-devops persona — Wave-1/Wave-2 split is interpretive on ECS — persona (2026-04-20): possible=yes, worth=yes. `ListServices` returns ARNs only; `DescribeServices` is always issued as part of list-load, so "Wave 2" for this resource does not add API calls, it adds interpretation. Noted inline in §3 so the spec doesn't mislead a reader about cost shape.
- AWS SDK Go v2 — `Service.Status` string field with values `ACTIVE`/`DRAINING`/`INACTIVE` — `AWS SDK Go v2 — service/ecs/types.Service § Status`.
- AWS SDK Go v2 — `Service.RunningCount`/`Service.DesiredCount` int32 — `AWS SDK Go v2 — service/ecs/types.Service § RunningCount, DesiredCount`.
- AWS SDK Go v2 — `Service.Deployments[]` list of `Deployment` — `AWS SDK Go v2 — service/ecs/types.Service § Deployments`.
- AWS SDK Go v2 — `Deployment.RolloutState` values `IN_PROGRESS`/`COMPLETED`/`FAILED` — `AWS SDK Go v2 — service/ecs/types.Deployment § RolloutState`.
- AWS SDK Go v2 — `Deployment.Status` values `PRIMARY`/`ACTIVE`/`INACTIVE` — `AWS SDK Go v2 — service/ecs/types.Deployment § Status`.
- AWS SDK Go v2 — `Service.Events[]` list of `ServiceEvent{CreatedAt, Id, Message}` capped at most-recent 100 — `AWS SDK Go v2 — service/ecs/types.Service § Events` and `types.ServiceEvent`.
- AWS SDK Go v2 — `Service.NetworkConfiguration.AwsvpcConfiguration.{Subnets, SecurityGroups}` — `AWS SDK Go v2 — service/ecs/types.Service § NetworkConfiguration`.
- AWS SDK Go v2 — `Service.LoadBalancers[].TargetGroupArn` — `AWS SDK Go v2 — service/ecs/types.Service § LoadBalancers`.
- AWS SDK Go v2 — `Service.ClusterArn`, `Service.TaskDefinition`, `Service.RoleArn` — `AWS SDK Go v2 — service/ecs/types.Service § ClusterArn, TaskDefinition, RoleArn`.
- AWS SDK Go v2 — `ListServicesOutput.ServiceArns` returns ARNs only (no status fields) — `AWS SDK Go v2 — service/ecs.ListServicesOutput § ServiceArns`. Justifies the §1 note that `DescribeServices` is the effective list API.
- Read-only invariant — `docs/architecture.md` § `What is a9s?`.
- Wave classification and ECS signal set — `docs/attention-signals.md § Signals § COMPUTE` row `ecs-svc`.

<!-- BEGIN GENERATED: header -->
ecs-svc — COMPUTE. Status key: `status` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| ecs-svc.state.inactive | inactive (service deleted) | broken | wave1 | The service has been deleted and only its record remains, so it runs nothing and will never place a task again. Recreate it if the workload is still needed; otherwise remove whatever still points at it. |
| ecs-svc.state.draining | draining | warn | wave1 | The service is being wound down and its tasks are being deregistered from their load balancer, so it carries less traffic each minute. Confirm the replacement is already serving before the last task goes. |
| ecs-svc.state.unrecognised | <status> (unrecognised) | warn | wave1 | Amazon ECS reports a service status a9s does not recognise, so a9s cannot tell whether the service is placing its tasks. Check the service's events before relying on it. |
| ecs-svc.tasks.none-running | no tasks running | broken | wave1 | The service is asking for tasks and none of them are running, so it is serving nothing. Read the service's events and the stopped tasks' reasons — an image pull failure, a failing health check or no capacity in the cluster are the usual causes. |
| ecs-svc.tasks.below-desired | running below desired count | warn | wave1 | Fewer tasks are running than the service asks for, so it is carrying its traffic on reduced capacity. Read the service's events for placement failures and check the cluster has room for the missing tasks. |
| ecs-svc.deployment-failed | not running its desired tasks | broken | wave2 | This service is not running the tasks it was asked to run: a deployment failed, the tasks cannot be placed, or the load balancer is failing their health checks. Read the service's events and task-stopped reasons to find which, then fix the task definition, the capacity, or the health check that is rejecting them. |
| ecs-svc.public-ip | tasks get public IPs | warn | wave2 | Every task this service launches gets its own routable public address, so each one is reachable from the internet on whatever its security groups leave open. Turn off public address assignment on the service and reach the tasks through a load balancer or NAT gateway. |
| ecs-svc.warn.details_denied | details denied | warn | wave1 | The per-item describe call for this row was denied, so a9s can show its name and nothing about its posture — the row is unjudged, not healthy. Grant the read-only describe permission for this type to the role you browse with, then refresh. |
| ecs-svc.warn.details_unavailable | details unavailable | warn | wave1 | The per-item describe call for this row failed, so a9s can show its name and nothing about its posture — the row is unjudged, not healthy. Retry the refresh; if it persists, check the service's health and whether the call is being throttled. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| ecs | ECS Clusters | no |
| tg | Target Groups | no |
| alarm | CloudWatch Alarms | yes |
| elb | Load Balancers | yes |
| logs | Log Groups | yes |
| sg | Security Groups | no |
| role | IAM Role | no |
| cfn | CloudFormation Stacks | yes |
| ct-events | CloudTrail Events | no |
| eb-rule | EventBridge Rules | yes |
| ecr | ECR Repositories | yes |
| ecs-task | ECS Tasks | yes |
| secrets | Secrets | no |
| sfn | Step Functions | yes |
| subnet | Subnets | no |
| vpc | VPC | yes |
<!-- END GENERATED: related -->
