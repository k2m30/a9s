---
shortName: ecs-task
name: ECS Tasks
awsApiRef: https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_Task.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# ecs-task — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `ecs-task`
- **Display name**: ECS Tasks
- **AWS API reference**: <https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_Task.html>
- **List API**: `ListTasks` + `DescribeTasks` (list-mode enumeration requires both; `ListTasks` returns ARNs only, `DescribeTasks` returns the full `Task` shape. The task list is scoped to a parent cluster — tasks are a child view under `ecs`/`ecs-svc`. `ListTasks` is asked twice per cluster, for desired status `RUNNING` (its default) and `STOPPED`, so a stopped task ECS still keeps is listed.)
- **Describe API (if any)**: `DescribeTasks` used for Wave 2 (same shape as list-mode; Wave 2 simply re-reads `StopCode` / container `ExitCode` on the already-fetched Task). `DescribeTaskDefinition` is required for related-panel pivots to `ecr`, `logs`, `role`, `secrets`, `ssm` (see §2).

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `alarm`, `ct-events`, `ec2`, `ecr`, `ecs`, `ecs-svc`, `eni`, `logs`, `role`, `secrets`, `sg`, `ssm`, `subnet`.

### `alarm`

- **Why related**: CloudWatch alarms scoped to `ClusterName` + `ServiceName` dimensions fire on task-level symptoms (CPU/memory saturation, task count deltas). The alarm entry is the fastest route from a broken task row to "what page is ringing right now?" — a9s-devops: an operator responding to a task failure almost always wants to see whether the on-call is already paged.
- **How discovered**: cross-reference the already-loaded `alarm` list by `Dimensions[].Name == "ClusterName"` matching `Task.ClusterArn` suffix and, when the task belongs to a service, `Dimensions[].Name == "ServiceName"` matching `Task.Group` (stripped of the `service:` prefix), in `AWS/ECS` — CPU and memory per `ClusterName`, `ServiceName` ([available-metrics](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/available-metrics.html)) — and `ECS/ContainerInsights`. No extra API call.
- **Count shown**: yes.

### `ct-events`

- **Why related**: Audit trail for task start/stop events — `RunTask`, `StartTask`, `StopTask`, and the `ecs.amazonaws.com` service principal actions that terminated or rescheduled the task.
- **How discovered**: universal pivot — applies to every registered type; see docs/related-resources.md §Policy.
- **Count shown**: unknown.

### `ec2`

- **Why related**: For EC2-launch-type tasks the container instance is a real EC2 host; terminating or rebooting the instance kills every task on it. The EC2 pivot answers "which box is this task on, and is that box healthy?".
- **How discovered**: call `ecs:DescribeContainerInstances(cluster=Task.ClusterArn, containerInstances=[Task.ContainerInstanceArn])` to resolve `Ec2InstanceId`, then look it up as an `ec2` row. An ID that does not start with `i-` is an ECS Anywhere instance, which is no EC2 instance. Only applies when `Task.LaunchType==EC2` and `Task.ContainerInstanceArn` is non-nil (Fargate tasks have no container instance) — a9s-devops: Fargate tasks omit this pivot cleanly; no empty row.
- **Count shown**: yes (0 or 1).

### `ecr`

- **Why related**: Containers pull images from ECR; when an image tag is moved or a repository deleted, subsequent task launches fail to pull. The ECR pivot lets the operator jump from a failing task to the repository that owns the image.
- **How discovered**: iterate `Task.Containers[].Image` (the fetcher already carries them) and match each against the loaded `ecr` rows' own `RepositoryUri`: registry host and repository path must both be equal, and the `:tag` or `@digest` after them names an image inside the repository. An image from another registry, another account or another region belongs to no local repository.
- **Count shown**: yes.

### `ecs`

- **Why related**: Parent cluster. Cluster state (`ACTIVE` vs `INACTIVE`) and capacity providers are the first context for any task issue.
- **How discovered**: read `Task.ClusterArn` on the resource; cross-reference the already-loaded `ecs` list by ARN.
- **Count shown**: yes (always 1).

### `ecs-svc`

- **Why related**: For service-managed tasks, the owning service holds the desired count, deployment state, and circuit breaker — most "why did my task stop?" answers live on the service, not the task.
- **How discovered**: read `Task.Group` on the resource; if it starts with `service:`, strip the prefix to get the service name and cross-reference the already-loaded `ecs-svc` list. Standalone tasks (Group does not start with `service:`) omit this pivot.
- **Count shown**: yes (0 or 1).

### `eni`

- **Why related**: `awsvpc` network-mode tasks (all Fargate, optional EC2) attach their own ENI; the ENI carries the private IP, flow logs, and any attached security groups. When networking is broken, the ENI is where the real evidence lives.
- **How discovered**: read `Task.Attachments[]` where `Type=="ElasticNetworkInterface"`, extract `Details[].Value` for the `Name=="networkInterfaceId"` entry, and cross-reference the already-loaded `eni` list by ID.
- **Count shown**: yes.

### `logs`

- **Why related**: awslogs-driver log groups receive the container's stdout/stderr — when a task died from `EssentialContainerExited` the next step is almost always "tail the log group".
- **How discovered**: call `ecs:DescribeTaskDefinition(taskDefinition=Task.TaskDefinitionArn)` and read each container's log group: `Options["awslogs-group"]` for the `awslogs` driver, and for `awsfirelens` the Fluent Bit CloudWatch output's `log_group_name` ([firelens-taskdef](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/firelens-taskdef.html), [Fluent Bit cloudwatch_logs](https://docs.fluentbit.io/manual/data-pipeline/outputs/cloudwatch)); cross-reference the already-loaded `logs` list by log-group name. A FireLens container routed by a config file or a `log_group_template` names no group in the definition, so the count is a lower bound. A definition that cannot be read (the call refused, or no ECS client) proves nothing either way, so the row falls back to the log groups whose name carries the family, as candidates without a count.
- **Count shown**: yes.

### `role`

- **Why related**: Task role (application IAM) and execution role (agent IAM — pulls images, writes logs, reads secrets) are the two principals the task acts as. An `AccessDenied` in the task logs usually resolves to one of these two roles.
- **How discovered**: call `ecs:DescribeTaskDefinition(taskDefinition=Task.TaskDefinitionArn)`, read `TaskRoleArn` and `ExecutionRoleArn`, and cross-reference the already-loaded `role` list by ARN.
- **Count shown**: yes (0, 1, or 2).

### `secrets`

- **Why related**: Task definitions inject Secrets Manager secrets as environment variables via `ContainerDefinitions[].Secrets[].ValueFrom`. When a task fails to start with "unable to pull secret", the secret itself is the next click — a9s-devops: secret-injection failures are a common Fargate startup failure mode, and the link is deterministic from the task definition.
- **How discovered**: Secrets Manager secrets the task definition references: container `secrets[].valueFrom` and `logConfiguration.secretOptions[].valueFrom` by ARN, a bare name there being an SSM parameter ([API_Secret](https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_Secret.html)), and `repositoryCredentials.credentialsParameter` by ARN or, in the task's Region, by name ([API_RepositoryCredentials](https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_RepositoryCredentials.html)).
- **Count shown**: yes.

### `sg`

- **Why related**: `awsvpc` task ENIs carry security groups that gate all ingress/egress for the task's containers — "connection refused" and "timeout" symptoms trace here first.
- **How discovered**: derive the task's ENI via `Task.Attachments[]` (see `eni` above), then cross-reference the already-loaded `eni` list to read `Groups[].GroupId` on that ENI, and cross-reference the already-loaded `sg` list by ID. No extra API call beyond what `eni` already consumes — a9s-devops: the SG membership is carried on the ENI, not the Task, so the chain is Task → ENI → SG.
- **Count shown**: yes.

### `ssm`

- **Why related**: Parallel to `secrets`, task definitions inject SSM Parameter Store values (including SecureString parameters) via `ContainerDefinitions[].Secrets[].ValueFrom`. Config drift from a parameter rotation is a frequent "worked yesterday, broken today" cause — a9s-devops: SSM-mediated config is cheaper than Secrets Manager and shows up especially in non-prod environments.
- **How discovered**: same call as `secrets` — `ecs:DescribeTaskDefinition`, iterate `ContainerDefinitions[].Secrets[]`, and resolve each `ValueFrom` that is an SSM parameter ARN or a bare parameter name against the already-loaded `ssm` list at check time, so a parameter ARN in another region or account never matches a local parameter of the same name ([API_Secret](https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_Secret.html)).
- **Count shown**: yes.

### `subnet`

- **Why related**: `awsvpc` task ENIs are placed in a specific subnet; the subnet's free-IP count, route table, and NAT attachment determine whether the task can reach the internet or a VPC endpoint.
- **How discovered**: read `Task.Attachments[]` where `Type=="ElasticNetworkInterface"`, extract `Details[].Value` for the `Name=="subnetId"` entry, and cross-reference the already-loaded `subnet` list by ID.
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeTasks](https://docs.aws.amazon.com/AmazonECS/latest/APIReference/API_DescribeTasks.html)

Transcribed from `docs/attention-signals.md § Signals § COMPUTE` row `ecs-task`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

- **Signal**: none of the termination verdict — a task's failure is one Wave 2 finding (§3.2), never a Wave 1 one beside it. The `ecs_tasks` child kind, which has no Wave 2 pass, states the same verdict as `stopped: <reason>`, the stop code as AWS wrote it (`stopped: TaskFailedToStart`); a verdict its fetch cannot decide marks the row not inspected with the read's cause, as the `ecs-task` row reads (§3.2).

- **Signal**: `lastStatus==STOPPED`, `StopCode==SpotInterruption`.
  - **State bucket**: Dim. Spot reclaims capacity it warned about; the task did not fail.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `lastStatus==STOPPED`, `StopCode==ServiceSchedulerInitiated`.
  - **State bucket**: Dim. The service replaces tasks on every deployment and scale-in.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `lastStatus==STOPPED`, `StopCode==TerminationNotice`.
  - **State bucket**: Dim. The instance underneath is going away, which is the platform working.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `lastStatus==STOPPED`, `StopCode==UserInitiated` or absent.
  - **State bucket**: Dim.
  - **How obtained**: `Task.LastStatus` and `Task.StopCode` (both on the `DescribeTasks` response; `StopCode` is one of `TaskFailedToStart`, `EssentialContainerExited`, `UserInitiated`, `ServiceSchedulerInitiated`, `SpotInterruption`, `TerminationNotice`).

- **Signal**: `healthStatus==UNHEALTHY`.
  - **State bucket**: Broken.
  - **How obtained**: `Task.HealthStatus` (enum `HEALTHY` / `UNHEALTHY` / `UNKNOWN`).

- **Signal**: `lastStatus == PROVISIONING`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `lastStatus == PENDING`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `lastStatus == ACTIVATING`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `lastStatus == DEACTIVATING`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `lastStatus == STOPPING`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `lastStatus == DEPROVISIONING`.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

A task `DescribeTasks` did not describe is KEPT with its id and cluster: `details denied` (Warning) when the call was refused for authorization, `details unavailable` (Warning) when it failed otherwise or left the task out. A task the call reports `MISSING` is dropped. A refused batch no longer fails the whole page. Wave 2 does not send `DescribeTasks` again for a kept task: its finding already states that call failed.

- **Signal**: `DescribeTasks` was denied for this task.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `DescribeTasks` did not answer for this task.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `lastStatus == DELETED`
  - **State bucket**: Dim. The task lifecycle documents DELETED as a state only the API shows; no posture is judged and Wave 2 does not read the task
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `lastStatus` is a value the ECS task lifecycle does not list
  - **State bucket**: Warning. The row is not shown clean; the value AWS sent is in the phrase
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal.

- **Signal**: the task's one termination verdict (`ecsTaskVerdict`, shared with the service task list), `task failed`, from its `StopCode` and the `ExitCode` of its essential containers. A routine stop code (`UserInitiated`, `ServiceSchedulerInitiated`, `SpotInterruption`, `TerminationNotice`) is no failure whatever the exit codes: ECS sends SIGTERM, then SIGKILL after `stopTimeout`, on every stop it initiates. `TaskFailedToStart` is a failure, and so is any other stop code that is not routine. `EssentialContainerExited` is a failure when an essential container exited non-zero or shows no exit code: AWS stops a task once an essential container exits for any reason, so a one-shot task whose essential containers all exit 0 completed and raises nothing. A container the task definition does not mark `essential=false` is essential. When the definition cannot be read, the verdict is still decided when every container exited 0 or every one did not; otherwise the task is not inspected, with the read's cause. The finding's rows name the stop code and each failed container's exit code.
  - **State bucket**: Broken.
  - **API call**: `DescribeTasks` (batched, 100 tasks a call), and the task definition, read once for the session by revision ARN and shared with the list load's join.
  - **Cost shape**: per-resource (batched), the definition per revision.

- **Signal**: any container `privileged` (task definition).
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: `networkMode == host` or `pidMode == host`.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: any container without `readonlyRootFilesystem`.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: any container without `logConfiguration`.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: credential in a container `environment[]`.
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: Cross-cluster outlier detection.

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `ecs-task`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `DescribeTasks` was denied for this task | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `details denied` |
| `DescribeTasks` did not answer for this task | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `details unavailable` |
| `lastStatus==STOPPED`, `StopCode==SpotInterruption` | 1 | Dim | n/a | S2, S4 | `stopped (task exited)` |
| `lastStatus==STOPPED`, `StopCode==ServiceSchedulerInitiated` | 1 | Dim | n/a | S2, S4 | `stopped (task exited)` |
| `lastStatus==STOPPED`, `StopCode==TerminationNotice` | 1 | Dim | n/a | S2, S4 | `stopped (task exited)` |
| `lastStatus==STOPPED`, `StopCode==UserInitiated` | 1 | Dim | n/a | S2, S4 | `stopped (task exited)` |
| `healthStatus==UNHEALTHY` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `unhealthy` |
| `lastStatus == PROVISIONING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `provisioning` |
| `lastStatus == PENDING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `pending` |
| `lastStatus == ACTIVATING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `activating` |
| `lastStatus == DEACTIVATING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `deactivating` |
| `lastStatus == STOPPING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `stopping` |
| `lastStatus == DEPROVISIONING` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `deprovisioning` |
| the termination verdict: `TaskFailedToStart`, a stop code that is not routine, or `EssentialContainerExited` with an essential container's `ExitCode != 0` or no exit code shown | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `task failed` |
| any container `privileged` (task definition) | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `privileged container` |
| `networkMode == host` or `pidMode == host` | 2 | Warning | `~` | S2, S3, S4, S5 | `shares the host network or process namespace` |
| any container without `readonlyRootFilesystem` | 2 | Warning | `~` | S2, S3, S4, S5 | `writable root filesystem` |
| any container without `logConfiguration` | 2 | Warning | `~` | S2, S3, S4, S5 | `container without log driver` |
| credential in a container `environment[]` | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `credential in container environment` |
| `lastStatus == DELETED` | 1 | Dim | n/a | S2, S4 | `deleted` |
| `lastStatus` is a value the ECS task lifecycle does not list | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<status> (unrecognised)` |

Rules for filling list and detail text:

- Banned words (internal jargon must never appear here): `Wave 1`, `Wave 2`, `Wave 3`, `finding`, `enrichment`, `probe`, `truncated`, `lower bound`, `bucket`, `severity`.
- A bare state keyword (`DORMANT`, `stopped`, `available`, `failed`) in the List text column is not acceptable. Pair it with the cause, or put the cause in the adjacent description column. Tests will assert the cause is present.
- For signals that legitimately have no operator-actionable cause (e.g. pure `Healthy`), you may omit the row from this table entirely; §3 still describes it.
- Keep the List text short enough to fit: ≤ 40 chars. The Detail cell quotes the finding's Detail constant verbatim, however long it is.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes for every non-healthy state: a red row reads `task failed` or `unhealthy` (the service's task drill states the failure as the stop reason in plain words), so the operator can triage from the list alone; detail is only needed when they want the specific container name and its `Reason` text. A task stopped for no fault greys out to `stopped (task exited)`, and the transitional words (`provisioning`, `pending`, `activating`, `deactivating`, `stopping`, `deprovisioning`) stand on their own — the implementation never shows a bare state word without its cause where a cause exists.

## 4.2 On-Demand Detail Enrichment

Opening the detail, YAML, or JSON view reads the task definition revision the task runs. List views are never affected.

- AWS API: `DescribeTaskDefinition` of `Task.TaskDefinitionArn`
- Payload: the container definitions (image, command, health check, ports, log configuration, environment as AWS returns it), the task role, the execution role and volumes (the task already states its own CPU and memory)
- Cache: one answer per revision per session, because a revision never changes. A refusal is not kept: the next open or Ctrl+R asks again
- Failure: a flash message; the rows of a refused read show `not read: <cause>`, and everything else that was read is shown

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above) — cross-cluster outlier detection.
- Container-level sub-views (per-container exit codes, network bindings) beyond the single enrichment line — the full `Task.Containers[]` list is already visible in the detail view via existing field rendering; no new panel.
- Execution-level CloudWatch metrics (CPU/memory per task) — Wave 3.
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").

## 6. Citations

One bullet per claim in §§2–4.1.

- AWS Go SDK v2 — `Task.LastStatus`, `Task.StopCode`, `Task.HealthStatus`, `Task.Containers[].ExitCode`, `Task.Attachments[]`, `Task.ClusterArn`, `Task.ContainerInstanceArn`, `Task.Group`, `Task.TaskDefinitionArn` — `AWS SDK Go v2 — ecs/types.Task § LastStatus, StopCode, HealthStatus, Containers, Attachments, ClusterArn, ContainerInstanceArn, Group, TaskDefinitionArn`.
- AWS Go SDK v2 — `StopCode` enum values — `AWS SDK Go v2 — ecs/types.TaskStopCode` (`TaskFailedToStart`, `EssentialContainerExited`, `UserInitiated`, `ServiceSchedulerInitiated`, `SpotInterruption`, `TerminationNotice`).
- AWS Go SDK v2 — `HealthStatus` enum values — `AWS SDK Go v2 — ecs/types.HealthStatus` (`HEALTHY`, `UNHEALTHY`, `UNKNOWN`).
- AWS Go SDK v2 — `Container.ExitCode`, `Container.Reason`, `Container.HealthStatus` — `AWS SDK Go v2 — ecs/types.Container § ExitCode, Reason, HealthStatus`.
- AWS Go SDK v2 — Attachment details carry `networkInterfaceId` and `subnetId` for ElasticNetworkInterface attachments — `AWS SDK Go v2 — ecs/types.Attachment § Details, Type`.
- AWS Go SDK v2 — TaskDefinition holds `ExecutionRoleArn`, `TaskRoleArn`, `ContainerDefinitions[].Image`, `ContainerDefinitions[].Secrets[].ValueFrom`, `ContainerDefinitions[].LogConfiguration.Options["awslogs-group"]` — `AWS SDK Go v2 — ecs/types.TaskDefinition § ExecutionRoleArn, TaskRoleArn, ContainerDefinitions`.
- a9s golden doc — the `ecs-task` signals — `docs/attention-signals.md § Signals § COMPUTE` row `ecs-task`; the deferred cross-cluster outlier detection — `docs/attention-signals.md § Not yet implemented`.
- a9s golden doc — related-panel contract for `ecs-task` (`alarm`, `ct-events`, `ec2`, `ecr`, `ecs`, `ecs-svc`, `eni`, `logs`, `role`, `secrets`, `sg`, `ssm`, `subnet`) — `docs/related-resources.md` § Per-type contract and § `ecs-task`.
- a9s golden doc — `ct-events` is a universal pivot — `docs/related-resources.md` § Policy item 4.
- a9s golden doc — `ecs-task → kms` is out of the contract — `docs/related-resources.md` § Explicitly excluded.
- a9s golden doc — read-only invariant cited in §5 — `docs/architecture.md` § "What is a9s?".
- a9s golden doc — `list-attention-coverage.md` grades `ecs-task` "A-" and recommends adding `Stop Code` / `Health Status` information to the list, satisfied here via S4 — `docs/historical/analysis/list-attention-coverage.md` § `ecs-task` row.
- a9s-devops persona (2026-04-20) — `alarm` pivot discovery via `ClusterName`/`ServiceName` alarm dimensions: possible=yes, worth=yes. Rationale: on-call uses CloudWatch alarm dimensions to scope cluster/service-level saturation alerts; the reverse join is zero-cost against the already-loaded alarm list. (Falling back to persona: agent dispatch unavailable in this session.)
- a9s-devops persona (2026-04-20) — `ec2` pivot requires `DescribeContainerInstances` and is skipped for Fargate: possible=yes, worth=yes. Rationale: EC2-launch-type tasks frequently die because the host went unhealthy; the pivot avoids a mode-switch into the EC2 list to find the host by ARN.
- a9s-devops persona (2026-04-20) — `ecr`, `logs`, `role`, `secrets`, `ssm` pivots require a `DescribeTaskDefinition` call: possible=yes, worth=yes. Rationale: these five pivots are the common "why did the task fail to start?" answers (image pull, log-group permission, IAM, secret rotation, parameter drift); one `DescribeTaskDefinition` per unique revision is a bounded cost and matches the Wave 2 budget already authorized for the `essential=true + ExitCode!=0` signal.
- a9s-devops persona (2026-04-20) — `sg` pivot is indirect via the ENI: possible=yes, worth=yes. Rationale: awsvpc tasks carry security groups on the ENI, not on the Task; once the ENI is loaded for the `eni` pivot, `sg` is a pure cross-reference with no additional call.
- a9s-devops persona (2026-04-20) — severity on Wave 2 `essential+ExitCode!=0` is `!` (counted) because the finding identifies a concrete container-level failure an on-call must address. Rationale: matches the existing `enrichment-visibility.md` example for ECS Tasks (`"task stopped: EssentialContainerExited"` with `!`).

<!-- BEGIN GENERATED: header -->
ecs-task — COMPUTE. Status key: `status` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| ecs-task.state.provisioning | provisioning | warn | wave1 | The task is waiting for its network interface and volumes before its containers start, so it is not serving yet. If it stays here, check the subnet's free addresses and the interface limit on the instance or account. |
| ecs-task.state.pending | pending | warn | wave1 | The task has been placed but its containers are not up, usually while an image is pulled. A long stay here points at a slow or failing image pull — check the registry credentials and the network path to it. |
| ecs-task.state.activating | activating | warn | wave1 | The containers are running but the task's supporting work — service discovery, sidecar startup, load balancer registration — has not finished, so it takes no traffic yet. Wait; if it stays here, read the container dependencies in the task definition. |
| ecs-task.state.deactivating | deactivating | warn | wave1 | The task is being taken out of service and deregistered from its targets, so it is shedding traffic. Confirm a replacement task is already healthy if this service has to stay available. |
| ecs-task.state.stopping | stopping | warn | wave1 | The task's containers are being shut down and will not come back, so anything in flight on them ends here. Check the stop reason once it settles to see whether a deployment, a scale-in or a failure caused it. |
| ecs-task.state.deprovisioning | deprovisioning | warn | wave1 | The containers have exited and AWS is releasing the task's network interface and volumes. Nothing to act on; the task disappears from this list shortly. |
| ecs-task.state.stopped | stopped (task exited) | dim | wave1 | — |
| ecs-task.state.deleted | deleted | dim | wave1 | — |
| ecs-task.state.unrecognised | <status> (unrecognised) | warn | wave1 | Amazon ECS reports a task status a9s does not recognise, so a9s cannot tell whether the task is running its containers. Check the task in the ECS console before relying on it. |
| ecs-task.health.unhealthy | unhealthy | broken | wave1 | The container health check inside this task is failing. A task run by a service is replaced by the scheduler under its deployment settings, and a load balancer stops routing to it only if its target group also marks it unhealthy; a task started on its own is neither replaced nor drained. Read the container logs from when the check started failing, and confirm the check command and its grace period suit the application's startup. |
| ecs-task.task-failed | task failed | broken | wave2 | This task ended in a failure rather than a clean stop, so the work it was doing did not complete. Read its containers' exit codes and stopped reasons to see which one went and why. |
| ecs-task.privileged | privileged container | broken | wave2 | A container in this task runs privileged, so it holds the host's full device and kernel-capability set and a container escape becomes a host compromise. Drop the privileged flag and grant only the specific Linux capabilities the workload needs. |
| ecs-task.host-namespace | shares the host network or process namespace | warn | wave2 | This task shares the host's network or process namespace, so its containers can see and reach every other process and loopback service on that instance. Switch the task definition to the awsvpc network mode and leave the process-namespace setting unset. |
| ecs-task.writable-root | writable root filesystem | warn | wave2 | A container in this task can write to its own root filesystem, so anything that lands code on it persists for the life of the task. Make the container's root filesystem read-only and mount a volume for the paths it genuinely writes. |
| ecs-task.no-logging | container without log driver | warn | wave2 | A container in this task has no log driver, so its stdout and stderr never leave where it runs: on Fargate they are not kept at all, and on EC2 they stay in the Docker daemon's default log on that instance until the task is cleaned up. Give the container a log driver pointing at awslogs or your log router. |
| ecs-task.env-secret | credential in container environment | broken | wave2 | A credential is stored as a plaintext environment variable in this task definition, readable by anyone who can call ecs:DescribeTaskDefinition. Move the value to Secrets Manager or Systems Manager Parameter Store and reference it through the container's `secrets` block. |
| ecs-task.warn.details_denied | details denied | warn | wave1 | The per-item describe call for this row was denied, so a9s can show its name and nothing about its posture — the row is unjudged, not healthy. Grant the read-only describe permission for this type to the role you browse with, then refresh. |
| ecs-task.warn.details_unavailable | details unavailable | warn | wave1 | The per-item describe call for this row failed, so a9s can show its name and nothing about its posture — the row is unjudged, not healthy. Retry the refresh; if it persists, check the service's health and whether the call is being throttled. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| ecs-svc | ECS Services | no |
| ecs | ECS Clusters | no |
| logs | Log Groups | yes |
| role | IAM Role | yes |
| alarm | CloudWatch Alarms | yes |
| ct-events | CloudTrail Events | no |
| ec2 | EC2 Instances | yes |
| ecr | ECR Repositories | yes |
| eni | Network Interfaces | no |
| secrets | Secrets | yes |
| sg | Security Groups | yes |
| ssm | SSM Parameters | yes |
| subnet | Subnets | no |
<!-- END GENERATED: related -->
