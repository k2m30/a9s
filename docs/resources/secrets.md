---
shortName: secrets
name: Secrets Manager
awsApiRef: https://docs.aws.amazon.com/secretsmanager/latest/apireference/API_SecretListEntry.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# secrets — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `secrets`
- **Display name**: Secrets Manager
- **AWS API reference**: <https://docs.aws.amazon.com/secretsmanager/latest/apireference/API_SecretListEntry.html>
- **List API**: `ListSecrets`
- **Describe API (if any)**: `DescribeSecret` (Wave 2 only — per-secret, to inspect `VersionIdsToStages` for stuck `AWSPENDING` versions)

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `cb`, `cfn`, `codeartifact`, `dbi`, `eb`, `ecs-task`, `kms`, `lambda`, `logs`, `role`, `sns`, `ct-events`.

### `cb`

- **Why related**: CodeBuild projects reference secrets as build-time environment variables — operators chasing a leaked/rotated secret need to find every build that consumes it.
- **How discovered**: Reverse-scan the already-loaded CodeBuild project list; match `Project.Environment.EnvironmentVariables[]` where `Type==SECRETS_MANAGER` AND `Value` equals this secret's ARN or name prefix.
- **Count shown**: yes.

### `cfn`

- **Why related**: Secrets created by CloudFormation carry the stack-name tag — operators want to jump to the stack that owns the secret.
- **How discovered**: Read `SecretListEntry.Tags["aws:cloudformation:stack-name"]` on the secret and match against the CFN stack cache.
- **Count shown**: yes.

### `codeartifact`

- **Why related**: CodeArtifact authorization tokens are commonly stashed in Secrets Manager; operators diagnosing package-pull failures want the linked repository.
- **How discovered**: Heuristic — secret `Name` or `Tags` contain the string `codeartifact` (no direct AWS cross-reference exists).
- **Count shown**: no — for a secret that names CodeArtifact the repositories are candidates (heuristic coverage), rendered as a blank, navigable row. A secret whose name, description and tags say nothing about CodeArtifact has none: the row is the dimmed `(0)` dead end.

### `dbi`

- **Why related**: An RDS instance's master credentials can be managed in Secrets Manager — when a DB login fails, operators jump from the secret to the instance to check rotation status.
- **How discovered**: Reverse-scan the already-loaded RDS instance list; match `DBInstance.MasterUserSecret.SecretArn == this.ARN`.
- **Count shown**: yes.

### `eb`

- **Why related**: Elastic Beanstalk environments inject secrets via configuration placeholders — operators want to find every environment whose runtime config references the secret.
- **How discovered**: Reverse-scan: elasticbeanstalk:DescribeConfigurationSettings OptionSettings[].Value of the deployed set contains `{{resolve:secretsmanager:<ARN>`, or an `aws:elasticbeanstalk:application:environmentsecrets` option names this secret ([AWSHowTo.secrets.env-vars](https://docs.aws.amazon.com/elasticbeanstalk/latest/dg/AWSHowTo.secrets.env-vars.html)).
- **Count shown**: yes.

### `ecs-task`

- **Why related**: ECS task definitions mount secrets as container environment variables or registry credentials — operators chasing a rotation impact need every task definition that pulls from this secret.
- **How discovered**: Reverse-scan: task definitions referencing this secret in container `secrets[].valueFrom`, `logConfiguration.secretOptions[].valueFrom` or `repositoryCredentials.credentialsParameter`, by ARN (a JSON-key or version suffix included) or by name ([secrets-envvar-secrets-manager](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/secrets-envvar-secrets-manager.html)).
- **Count shown**: yes.

### `kms`

- **Why related**: A secret is encrypted with a customer-managed KMS key (or the AWS-managed `aws/secretsmanager` key when `KmsKeyId` is absent). Operators investigating a key disable/deletion need the blast radius.
- **How discovered**: Read `SecretListEntry.KmsKeyId` on the secret; match UUID suffix against the KMS key cache.
- **Count shown**: yes.

### `lambda`

- **Why related**: Automatic rotation is performed by a Lambda function the operator may need to inspect (logs, config, failures).
- **How discovered**: Read `SecretListEntry.RotationLambdaARN`; match the function-name suffix against the Lambda cache.
- **Count shown**: yes.

### `logs`

- **Why related**: When rotation is broken, the first thing an operator opens is the rotation Lambda's log group.
- **How discovered**: Resolve `RotationLambdaARN` → `lambda:GetFunction` → `FunctionConfiguration.LoggingConfig.LogGroup`, or the default `/aws/lambda/<name>` when it is unset.
- **Count shown**: yes when the function's configuration was read; when `GetFunction` did not answer, the default group is a candidate (heuristic coverage) that counts only when it exists, and the refused call is reported.

### `role`

- **Why related**: Two role linkages matter: the IAM principals that can read the secret (resource policy) and the execution role of the rotation Lambda. Both appear during access-audit and rotation-debug workflows.
- **How discovered**: Call `secretsmanager:GetResourcePolicy` → parse `Statement[].Principal.AWS` for role ARNs; additionally resolve `RotationLambdaARN` → `lambda:GetFunction` → `FunctionConfiguration.Role`. Principals are those the policy's Allow statements grant, less any an unconditional Deny takes away; another account's principal is never matched against a local row, and a policy that does not parse leaves the pivot unknown.
- **Count shown**: yes.

### `sns`

- **Why related**: The rotation Lambda may post failures to an SNS topic via its Dead Letter Queue config — operators diagnosing "rotation silently failing" need that topic.
- **How discovered**: Resolve `RotationLambdaARN` → `lambda:GetFunction` → `FunctionConfiguration.DeadLetterConfig.TargetArn` when it is an SNS ARN.
- **Count shown**: yes.

### `ct-events`

- **Why related**: Audit trail for secret rotation events, `GetSecretValue` access, policy changes. Universal pivot — applies to every registered type; see `docs/related-resources.md` §Policy.
- **How discovered**: CloudTrail `LookupEvents` filtered on `resources[].ARN` matching the secret ARN.
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [ListSecrets](https://docs.aws.amazon.com/secretsmanager/latest/apireference/API_ListSecrets.html)

Transcribed from `docs/attention-signals.md § Signals § SECRETS & CONFIG` row `secrets`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. AWS field names from `SecretListEntry` are verbatim.

- **Signal**: `RotationEnabled==true && now > NextRotationDate` → rotation overdue.
  - **State bucket**: Warning.
  - **How obtained**: `SecretListEntry.RotationEnabled` and `SecretListEntry.NextRotationDate` on the `ListSecrets` response.

- **Signal**: `LastAccessedDate` older than 180 days → dormant.
  - **State bucket**: Warning.
  - **How obtained**: `SecretListEntry.LastAccessedDate` on the `ListSecrets` response. Caveat carried from the golden doc: the field is day-truncated and excludes access in the current call, so the "180d" threshold is truncated.

- **Signal**: `DeletedDate` set → scheduled for deletion.
  - **State bucket**: Broken.
  - **How obtained**: `SecretListEntry.DeletedDate` on the `ListSecrets` response; presence of a non-null value means the secret is inside its recovery window and will be permanently deleted at the end of it. `ListSecrets` has no status field, so the row's lifecycle field holds `active` (no `DeletedDate`: "Not present on active secrets") or `deleted`. A deleted secret is pending deletion: its rotation, staleness and resource-policy checks are not shown and get no Wave 2 read.

- **Signal**: `RotationEnabled` not true — no automatic rotation configured.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: the secret's value has not changed in over 365 days.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

- **Signal**: `RotationEnabled==true && (now - LastRotatedDate) > RotationRules.AutomaticallyAfterDays × 2` → rotation failing. — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06)
  - **State bucket**: Broken.
  - **How obtained**: `SecretListEntry.RotationEnabled`, `SecretListEntry.LastRotatedDate`, and `SecretListEntry.RotationRules.AutomaticallyAfterDays` on the `ListSecrets` response. Note: rotations scheduled via `RotationRules.ScheduleExpression` (cron/rate) leave `AutomaticallyAfterDays` null and this rule cannot fire on them — a9s-devops: possible=yes but not covered by the golden doc; worth=yes for operators using cron-based schedules, so flagged as a UX gap in §4.1.

- **Signal**: the lifecycle is neither active (no `DeletedDate`) nor deleted.
  - **State bucket**: Warning. The row shows the value a9s read.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal.

- **Signal**: Resource policy allows a wildcard principal with no restrictive condition.
  - **Explicit Deny**: a Deny statement that takes the grant from every caller on every granted resource clears the signal, and so do Deny statements that together fence both AWS service principals and every other caller to an account, organisation, VPC endpoint, address range or the principals a NotPrincipal block names. A conditional Deny that spares AWS service principals, or that names only part of the granted resources, does not clear it and is shown in the `Deny when` row. A condition that holds for a request without the key (a `ForAllValues:` operator), or that names the resource being called (`aws:ResourceAccount`, `aws:ResourceOrgID`, `aws:ResourceOrgPaths`, `s3:ResourceAccount`), scopes nobody. A policy that does not parse leaves the row not inspected, never flagged.
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: Resource policy admits another account — names a principal in it, or a condition on a `*` or service-principal grant names it.
  - **Own account**: principals of the owning account are not foreign. When STS cannot name the session's account, the owning account is the one the resource's ARN names; only when neither does is the row marked not inspected.
  - **Explicit Deny**: an account an unconditional Deny takes every granted action from is not counted.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: `VersionIdsToStages` stuck on `AWSPENDING` → rotation started but never finished. — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06)
  - **State bucket**: Broken.
  - **API call**: `DescribeSecret` — one call per secret.
  - **Cost shape**: per-resource.

### 3.3 Wave 3 — OUT OF SCOPE

`docs/attention-signals.md § Not yet implemented` lists the `DescribeSecret` stuck-`AWSPENDING` read for `secrets`. No further out-of-scope signals are defined for this resource.

### 3.4 On-Demand Detail Enrichment

Opening the detail, YAML, or JSON view reads who else may read the secret. The value is never read by it. List views are never affected.

- AWS API: `GetResourcePolicy`
- Payload: `ResourcePolicy`, as AWS returns it
- Cache: none — the operator changes a policy and looks again
- Failure: a flash message; the row shows `not read: <cause>`. A secret with no policy shows `-`

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `secrets`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `now > NextRotationDate` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `rotation overdue` |
| `LastAccessedDate > 180d` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `dormant` |
| `DeletedDate set` | 1 | Broken | `!` | S1, S2, S3, S4, S5 | `scheduled for deletion` |
| `RotationEnabled` not true — no automatic rotation configured | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `rotation not enabled` |
| the secret's value has not changed in over 365 days | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `value unchanged in over <N day(s)>` |
| Resource policy allows a wildcard principal with no restrictive condition | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `resource policy open to anyone` |
| Resource policy admits another account — names a principal in it, or a condition on a `*` or service-principal grant names it | 2 | Warning | `~` | S2, S3, S4, S5 | `resource policy grants another account` |
| rotation failing for more than two full intervals, `(now - LastRotatedDate) > AutomaticallyAfterDays × 2` — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06) | 1 | Broken | n/a | S2, S4 | `rotation failing: last ok 92d ago` |
| `AWSPENDING stuck` — NOT IMPLEMENTED (backlog; no emission in code as of 2026-07-06) | 2 | Broken | `!` | S1, S3, S4, S5 | `rotation stuck: AWSPENDING` |
| the lifecycle is neither active (no `DeletedDate`) nor deleted | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `<status> (unrecognised)` |

Formatting notes applied:

- No banned words appear in S4 / S5.
- No bare state keyword stands alone — every List text pairs a condition with a cause.
- Healthy rows are intentionally absent from the table.

A policy document that does not parse says nothing about who may call: the row reads `not inspected` instead of a verdict, and its detail names the reason, `policy does not parse`. An answer with no policy is no policy, and raises nothing.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Mostly yes — all five problem conditions name the specific fault and an actionable number (age, due date, countdown). Gap to flag for implementation: secrets whose rotation is scheduled via `RotationRules.ScheduleExpression` (cron/rate) never populate `AutomaticallyAfterDays`, so the "rotation failing" rule silently misses them — the fix is to fall back to `now > NextRotationDate` with a `LastRotatedDate` sanity check for that subset, and keep the S4 text identical.

## 5. Out of Scope

- All §3.3 Wave 3 signals (none defined for `secrets`).
- Any UI element not listed in §4 — no new columns, no banners, no row middle-dot markers, no "Background Check" header. The S1–S5 surfaces are exhaustive.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?"). In particular: no `RotateSecret`, `PutSecretValue`, `RestoreSecret`, `DeleteSecret`, `UpdateSecret`, `TagResource`, `UntagResource`.
- Reading the secret value itself. `GetSecretValue` returns plaintext credentials and is never called by a9s; only metadata (`ListSecrets`, `DescribeSecret`, `GetResourcePolicy`) is used.

## 6. Citations

- Display name — `docs/attention-signals.md § Signals § SECRETS & CONFIG` row `secrets`; list API `ListSecrets` — `core/aws/secrets.go`.
- AWS API reference URL — `docs/related-resources.md` § Per-type contract row `secrets` and § `secrets` subsection.
- Wave 1 signals (overdue, failing, dormant, deleted) — `docs/attention-signals.md § Signals § SECRETS & CONFIG` row `secrets`.
- Wave 2 `AWSPENDING` stuck via `DescribeSecret` — `docs/attention-signals.md § Signals § SECRETS & CONFIG` row `secrets`.
- The deferred stuck-`AWSPENDING` read — `docs/attention-signals.md § Not yet implemented`.
- Field names `RotationEnabled`, `NextRotationDate`, `LastRotatedDate`, `LastAccessedDate`, `DeletedDate`, `KmsKeyId`, `RotationLambdaARN`, `Tags`, `RotationRules.AutomaticallyAfterDays`, `RotationRules.ScheduleExpression` — `AWS SDK Go v2 — service/secretsmanager/types.SecretListEntry` and `AWS SDK Go v2 — service/secretsmanager/types.RotationRulesType`.
- Field name `VersionIdsToStages` on `DescribeSecret` (distinct from `SecretVersionsToStages` on `SecretListEntry`) — `AWS SDK Go v2 — service/secretsmanager.DescribeSecretOutput § VersionIdsToStages`.
- Related target `cb` discovery (reverse-scan of `Project.Environment.EnvironmentVariables` with `Type=SECRETS_MANAGER`) — `docs/related-resources.md` § `secrets`, `cb` bullet.
- Related target `cfn` discovery (`Tags["aws:cloudformation:stack-name"]`) — `docs/related-resources.md` § `secrets`, `cfn` bullet.
- Related target `codeartifact` heuristic (name/tag contains `codeartifact`) — `docs/related-resources.md` § `secrets`, `codeartifact` bullet.
- Related target `dbi` reverse-scan (`DBInstance.MasterUserSecret.SecretArn`) — `docs/related-resources.md` § `secrets`, `dbi` bullet.
- Related target `eb` reverse-scan (`{{resolve:secretsmanager:<ARN>` in OptionSettings) — `docs/related-resources.md` § `secrets`, `eb` bullet.
- Related target `ecs-task` reverse-scan (`Secrets[].ValueFrom`, `RepositoryCredentials.CredentialsParameter`) — `docs/related-resources.md` § `secrets`, `ecs-task` bullet.
- Related target `kms` discovery (`KmsKeyId`) — `docs/related-resources.md` § `secrets`, `kms` bullet.
- Related target `lambda` discovery (`RotationLambdaARN`) — `docs/related-resources.md` § `secrets`, `lambda` bullet.
- Related target `logs` discovery (rotation Lambda's `LoggingConfig.LogGroup`) — `docs/related-resources.md` § `secrets`, `logs` bullet.
- Related target `role` discovery (`GetResourcePolicy` principals + rotation Lambda execution role) — `docs/related-resources.md` § `secrets`, `role` bullet.
- Related target `sns` discovery (rotation Lambda DLQ) — `docs/related-resources.md` § `secrets`, `sns` bullet.
- `ct-events` as universal pivot — `docs/related-resources.md` §Policy bullet 4 ("Universal pivots").
- Read-only invariant (no write APIs) — `docs/architecture.md` §"What is a9s?".
- ScheduleExpression gap (Wave 1 "rotation failing" rule misses cron/rate schedules) — a9s-devops (2026-04-20): possible=yes, worth=yes. Rationale: `RotationRules.ScheduleExpression` is set instead of `AutomaticallyAfterDays` for cron/rate-based rotations (confirmed in `AWS SDK Go v2 — service/secretsmanager/types.RotationRulesType § ScheduleExpression`). Daily operators using cron schedules would see silent false-negatives; the fix is a `NextRotationDate`-based fallback, and it belongs as a §4.1 UX gap rather than a change to the golden doc.
- `DeletedDate set` classified as Warning rather than Dim — `docs/attention-signals.md § Signals § SECRETS & CONFIG` row `secrets`. The golden doc explicitly writes `Warning`; this spec honors the classification.

<!-- BEGIN GENERATED: header -->
secrets — SECRETS & CONFIG. Status key: `status` — the stored value the column sorts by and the detail shows; the column naming it is the status column, whose cell is the finding phrase or blank.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| secrets.state.deleted | scheduled for deletion | broken | wave1 | This secret is inside its recovery window and will be destroyed when the window ends, and applications reading it are failing already. Restore it now if anything still needs the value — once the window closes there is no way to get it back. |
| secrets.state.unrecognised | <status> (unrecognised) | warn | wave1 | The secret carries a lifecycle a9s does not recognise, so a9s cannot tell whether applications can still read it. Check it in the Secrets Manager console before relying on it. |
| secrets.state.rotation_overdue | rotation overdue | warn | wave1 | Rotation is configured but the secret is past the interval it should have rotated in, so either the rotation function is failing or it was never invoked. Check the rotation function's logs, and run a rotation by hand to prove it works. |
| secrets.state.dormant | dormant | warn | wave1 | Nothing has read this secret in a long time, so it is either unused or read by something you have lost track of. Confirm which through CloudTrail, then delete it or record its owner — a live credential nobody watches is the one that leaks unnoticed. |
| secrets.rotation.disabled | rotation not enabled | warn | wave1 | The value never changes on a schedule, so a leaked copy stays valid until somebody notices and rotates it by hand. Turn on rotation with a function that can change the credential at its source. |
| secrets.value.stale | value unchanged in over <N day(s)> | warn | wave1 | The value has not changed in over a year, so anyone who has ever held a copy still holds a working credential. Rotate it, and set up scheduled rotation so the next year does not look the same. |
| secrets.public-policy | resource policy open to anyone | broken | wave2 | The resource policy allows any principal, so anyone can use this secret, depending on the actions allowed. Replace the wildcard principal with the accounts or roles that need it, or add a condition that requires the caller's account or ARN to equal one you expect; a condition that only says whether a key is set scopes nothing. |
| secrets.cross-account-policy | resource policy grants another account | warn | wave2 | The resource policy admits a caller from another AWS account, so that account can use this secret, depending on the actions allowed. Confirm each account belongs to a partner you meant to share with, and remove the rest from the resource policy. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| kms | KMS Keys | yes |
| lambda | Lambda (rotation) | yes |
| cfn | CloudFormation | yes |
| dbi | RDS Instances | yes |
| cb | CodeBuild Projects | yes |
| codeartifact | CodeArtifact Repositories | no |
| eb | Elastic Beanstalk | yes |
| ecs-task | ECS Tasks | yes |
| logs | Log Groups | yes |
| role | IAM Roles | yes |
| sns | SNS Topics | no |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
