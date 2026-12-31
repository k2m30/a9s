---
shortName: ecr
name: ECR Repositories
awsApiRef: https://docs.aws.amazon.com/AmazonECR/latest/APIReference/API_Repository.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# ecr — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `ecr`
- **Display name**: ECR Repositories
- **AWS API reference**: <https://docs.aws.amazon.com/AmazonECR/latest/APIReference/API_Repository.html>
- **List API**: `DescribeRepositories` (returns `Repository` objects with `RepositoryName`, `RepositoryArn`, `RepositoryUri`, `RegistryId`, `CreatedAt`, `ImageTagMutability`, `ImageScanningConfiguration`, `EncryptionConfiguration` — no runtime state field; a repo is always "available" once created).
- **Describe API (if any)**: `DescribeImages` (per repository, every page, used in Wave 2 to find the newest image) and `DescribeImageScanFindings` (for that image, every page, for its severity counts — Basic Scanning leaves `imageScanFindingsSummary` and `imageScanStatus` empty on `DescribeImages`).

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `cb`, `cfn`, `eb-rule`, `ecs-task`, `kms`, `lambda`, `pipeline`, `role`, `ct-events`.

### `cb`

- **Why related**: CodeBuild projects are the primary mechanism that pushes images into this repo — when an image is stale or a scan fails, operator hops to the build that produced it.
- **How discovered**: Reverse-scan the already-loaded `cb` list — for each project, match `Environment.Image` against this repository's own `RepositoryUri`, registry host and repository path both equal. — a9s-devops: the project's environment image is the cheapest deterministic link; `buildspec` scanning would require artifact reads and is out of scope.
- **Count shown**: yes.

### `cfn`

- **Why related**: The CloudFormation stack that provisioned the repo is the fastest route to the template, parameters, and stack events — critical for governance and change history.
- **How discovered**: Call `ecr:ListTagsForResource` for this repo and read the `aws:cloudformation:stack-name` tag (set automatically on CFN-managed resources); look the stack up in the already-loaded `cfn` list. — a9s-devops: the tag is the canonical CFN-managed marker; no tag → not CFN-managed (skip).
- **Count shown**: yes.

### `eb-rule`

- **Why related**: EventBridge rules fire on ECR image-scan and image-action events — operator chasing a scan-to-alert pipeline starts here.
- **How discovered**: Reverse-scan the already-loaded `eb-rule` list for the rules whose `EventPattern` matches an event ECR emits about this repository — `detail."repository-name"` on every one, `resources` `[<repository ARN>]` on scan, pull-through-cache and replication events ([ecr-eventbridge](https://docs.aws.amazon.com/AmazonECR/latest/userguide/ecr-eventbridge.html)); the pattern is read the way EventBridge reads one — literal lists and every content filter it documents (`prefix`, `suffix`, `anything-but`, `equals-ignore-case`, `exists`, `numeric`, `cidr`, `wildcard`, `""`, `null`, `$or`) ([eb-event-patterns](https://docs.aws.amazon.com/eventbridge/latest/userguide/eb-event-patterns.html), [eb-create-pattern-operators](https://docs.aws.amazon.com/eventbridge/latest/userguide/eb-create-pattern-operators.html)); a pattern it cannot read (an undocumented operator, a malformed filter), a field the events do not carry, or one naming no resource (the source alone) makes the count a lower bound rather than a match.
- **Count shown**: yes.

### `ecs-task`

- **Why related**: ECS task definitions pull container images from this repo — the central "who runs this image?" pivot during deploys and incidents.
- **How discovered**: Reverse-scan the already-loaded `ecs-task` list — for each task definition, inspect `ContainerDefinitions[].Image` and match the registry/repo portion against `<RegistryId>.dkr.ecr.<region>.amazonaws.com/<RepositoryName>[:tag|@digest]`. — a9s-devops: `ContainerDefinitions[].Image` is the canonical field; parsing the URI is trivial and covers both tag- and digest-pinned images.
- **Count shown**: yes.

### `kms`

- **Why related**: Repository may be encrypted at rest with a customer-managed KMS key — operator wants to confirm the key is enabled before declaring the repo usable.
- **How discovered**: Read `Repository.EncryptionConfiguration.KmsKey` (set when `EncryptionType==KMS` or `KMS_DSSE`) and look the key ARN up in the already-loaded `kms` list. AWS-managed `aws/ecr` default keys surface as a standard alias — show as "managed default". — AWS SDK Go v2 cite: `ecr/types.EncryptionConfiguration § KmsKey`.
- **Count shown**: yes.

### `lambda`

- **Why related**: Container-image Lambda functions pull from this repo — debugging a cold-start or deployment failure starts at the image source.
- **How discovered**: Reverse-scan the already-loaded `lambda` list — for each function with `PackageType==Image`, one `lambda:GetFunction` call reads `Code.ImageUri` (`ListFunctions` does not carry it), matched against this repository's own `RepositoryUri`. — a9s-devops: `Code.ImageUri` is the canonical pointer for container-image Lambdas; functions where `PackageType==Zip` are skipped and cost no call.
- **Count shown**: yes.

### `pipeline`

- **Why related**: CodePipelines push images to this repo (ECR as destination) or pull from it (ECR as source) — the deployment-path pivot.
- **How discovered**: Reverse-scan the already-loaded `pipeline` list — for each pipeline, walk `Stages[].Actions[]` and match any action where `ActionTypeId.Provider==ECR` and `Configuration.RepositoryName==<this RepositoryName>`. — a9s-devops: ECR source-provider action is the only first-class pipeline→ECR linkage; push-to-ECR via CodeBuild actions is already covered by the `cb` pivot.
- **Count shown**: yes.

### `role`

- **Why related**: IAM roles with pull/push permissions on this repo — operator auditing access or triaging a "denied" error wants the principals trusted by this repo's policy.
- **How discovered**: Call `ecr:GetRepositoryPolicy` for this repo (a single per-repo call) and parse the policy document — extract `Statement[].Principal.AWS` ARNs and match them against the already-loaded `role` list. If the repo has no explicit policy (default behavior), IAM-level grants govern access and this pivot is empty. — a9s-devops: repository policy is the authoritative per-repo principal source; walking the full role cache with `GetRolePolicy` per role is Wave 3. Principals are those the policy's Allow statements grant, less any an unconditional Deny takes away; another account's principal is never matched against a local row, and a policy that does not parse leaves the pivot unknown.
- **Count shown**: yes.

### `ct-events`

- **Why related**: CloudTrail audit trail for image push/pull, repository policy changes, and lifecycle-policy edits.
- **How discovered**: Universal pivot — applies to every registered type; see `docs/related-resources.md` §Policy.
- **Count shown**: yes.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeImages](https://docs.aws.amazon.com/AmazonECR/latest/APIReference/API_DescribeImages.html)

Transcribed from `docs/attention-signals.md § Signals § CI/CD` row `ecr`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

- **Signal**: `ImageTagMutability == MUTABLE` or `MUTABLE_WITH_EXCLUSION`. `MUTABLE_WITH_EXCLUSION` leaves every tag but the excluded ones movable; `IMMUTABLE_WITH_EXCLUSION` pins every tag but the excluded ones and produces no signal.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal.

- **Signal**: images pushed to the repository are not scanned as they arrive. No registry scanning rule with `scanFrequency` `SCAN_ON_PUSH` or `CONTINUOUS_SCAN` has a `repositoryFilters` entry matching the repository name — a filter without `*` matches every name that contains it, and in one with `*` the wildcard stands for zero or more characters (Amazon ECR User Guide, "Filters to choose which repositories are scanned"), and either the registry has scanning rules, or its `scanType` is `ENHANCED`, or the repository's own `ImageScanningConfiguration` is absent or `ScanOnPush == false`. The repository setting counts only in a basic registry with no rules. Under enhanced scanning it does not count: "repositories matching the scan filters are scanned using enhanced scanning only. Any repositories that don't match a filter will have an `Off` scan frequency and won't be scanned" (Amazon ECR User Guide — Scan images for OS and programming language package vulnerabilities § Considerations for enhanced scanning). Under basic scanning "any repositories that don't match a scan on push filter are set to the manual scan frequency" (Amazon ECR User Guide — Scan images for OS vulnerabilities in Amazon ECR). A `MANUAL` rule scans nothing on its own. The enhanced case carries the row `Registry scanning: enhanced, no rule matches this repository`, and the basic case with rules the row `Registry scanning: basic, no scan-on-push filter matches this repository`. A failed registry read leaves every repository not inspected.
  - **State bucket**: Warning.
  - **API call**: `GetRegistryScanningConfiguration`, once per enrichment for the whole registry.
  - **Cost shape**: per-account.

- **Signal**: the newest image (largest `imagePushedAt`) has a CRITICAL finding → CRITICAL vulnerabilities present.
  - **State bucket**: Broken.
  - **API call**: `DescribeImages` over every page — it documents no order and cannot sort, so the newest image is found by comparing `imagePushedAt` — then `DescribeImageScanFindings` for that image over every page. The severities are counted from `findings[]` and `enhancedFindings[]`: [API_ImageScanFindings](https://docs.aws.amazon.com/AmazonECR/latest/APIReference/API_ImageScanFindings.html) does not say whether `findingSeverityCounts` covers the scan or the page.
  - **Cost shape**: per-resource.

- **Signal**: the same counts show `HIGH>0` (and `CRITICAL==0`) → HIGH-severity vulnerabilities present.
  - **State bucket**: Warning.
  - **API call**: the same `DescribeImageScanFindings` answers as above — no extra call.
  - **Cost shape**: per-resource.
  - Note: only a scan with findings is counted: `COMPLETE` (basic scanning) or `ACTIVE` (enhanced scanning, which Amazon Inspector sets once it has scanned the image). A newest image never scanned (`ScanNotFoundException`) or whose scan is in any other `ImageScanStatus` state (`FAILED`, `IN_PROGRESS`, `PENDING`, `UNSUPPORTED_IMAGE`, `SCAN_ELIGIBILITY_EXPIRED`, …) leaves the repository with no count and not inspected, naming the status. So does an image list or scan result that could not be read in full — never a proven 0. A repository with no images counts 0.

- **Signal**: the repository policy grants a wildcard principal.
  - **Explicit Deny**: a Deny statement that takes the grant from every caller on every granted resource clears the signal, and so do Deny statements that together fence both AWS service principals and every other caller to an account, organisation, VPC endpoint, address range or the principals a NotPrincipal block names. A conditional Deny that spares AWS service principals, or that names only part of the granted resources, does not clear it and is shown in the `Deny when` row. A condition that holds for a request without the key (a `ForAllValues:` operator), or that names the resource being called (`aws:ResourceAccount`, `aws:ResourceOrgID`, `aws:ResourceOrgPaths`, `s3:ResourceAccount`), scopes nobody. A policy that does not parse leaves the row not inspected, never flagged.
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: the repository policy admits another account — names a principal in it, or a condition on a `*` or service-principal grant names it.
  - **Own account**: principals of the owning account are not foreign, and AWS service principals are never counted. When STS cannot name the session's account, the owning account is the one the repository's ARN names; only when neither does is the row marked not inspected.
  - **Explicit Deny**: an account an unconditional Deny takes every granted action from is not counted.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

- **Signal**: `GetLifecyclePolicy` reports no policy.
  - **State bucket**: Warning.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: the per-finding list `DescribeImageScanFindings` returns (`imageScanFindings.findings`), beyond its severity counts.
- OUT OF SCOPE: `GetLifecyclePolicy` per repo (lifecycle policy inspection for cost/retention audit).

### 3.4 On-Demand Detail Enrichment (`ecr_images`)

Opening the detail, YAML, or JSON view of an image reads its scan findings. List views are never affected.

- AWS API: `DescribeImageScanFindings`, pages of 1000 up to the page cap, through the reader the image list uses
- Payload: `ImageScanStatus`, the severity counts in `ImageScanFindingsSummary` and `ScanFindings`, all from the one walk; a scan read in part shows no counts. `ScanFindings` is the 50 worst by severity, each with its severity and what AWS names it by: CVE, link and package attributes under basic scanning; CVE, title, fix availability and vulnerable packages under enhanced. `MoreFindings` counts the rest, with a `+` when the walk stopped at its page cap, and Attention says so
- Cache: none — a rescan changes the answer
- Failure: a flash message; the rows show `not read: <cause>`. An image never scanned shows neither row

### 3.5 On-Demand Detail Enrichment (`ecr`)

Opening the detail, YAML, or JSON view reads the repository's two policy documents. List views are never affected.

- AWS API: `GetLifecyclePolicy`, `GetRepositoryPolicy`
- Payload: the lifecycle policy and the repository policy, as AWS returns them. A repository with none shows `-`
- Cache: none — each document can be changed at any time
- Failure: a flash message; the row shows `not read: <cause>`

## 4. Issue Visualization

Every signal from §3 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives.

<!-- BEGIN GENERATED: badge -->
Badge aggregation for `ecr`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher.
<!-- END GENERATED: badge -->

Note on baseline state: the ECR Repository object carries no runtime status field — a repo is always "available" once created. The list row starts green by default and is repainted by the signals below.

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| `ImageTagMutability == MUTABLE` or `MUTABLE_WITH_EXCLUSION` | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `tags are mutable` |
| No registry rule covers the repository, and the registry has rules, uses enhanced scanning, or `ScanOnPush == false` | 2 | Warning | `~` | S2, S3, S4, S5 | `pushed images not scanned` |
| latest image `CRITICAL>0` | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `<N> critical, <M> high vulnerabilities` |
| latest image `HIGH>0` (no CRITICAL) | 2 | Warning | `~` | S2, S3, S4, S5 | `<N> high vulnerabilities` |
| the repository policy grants a wildcard principal | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `repository policy open to anyone` |
| the repository policy admits another account — names a principal in it, or a condition on a `*` or service-principal grant names it | 2 | Warning | `~` | S2, S3, S4, S5 | `repository policy grants another account` |
| `GetLifecyclePolicy` reports no policy | 2 | Warning | `~` | S2, S3, S4, S5 | `no lifecycle policy` |

Rules applied:

- A repository whose pushed images are not scanned (no registry rule covers it, and the registry has rules, uses enhanced scanning, or `scanOnPush==false`) is a Wave 2 Warning and paints the row yellow; S4 carries the cause, and the Attention section carries `~` and the sentence like any other Warning finding.
- The `Scan` column states the scanning the same Wave 2 decision found: `continuous` when a continuous rule matches the repository (ECR applies it over a scan-on-push rule), `on push` when a scan-on-push rule matches or, in a basic registry with no rules, the repository's own `ScanOnPush` is on, and `off` otherwise. It is empty until the Wave 2 pass has read the registry, and stays empty on a repository that pass could not inspect.
- `CRITICAL>0` is a Wave 2 Broken finding; the row is repainted red and the full cause appears in S4/S5. S1 counts this `!` finding.
- `CRITICAL>0` and `HIGH>0` are two findings, because they are two tiers and a code declares one severity: `ecr.vulnerabilities` is Broken and counts both severities, `ecr.vulnerabilities-high` is a Warning naming the high count alone. Both reach the menu count.
- When multiple signals fire on the same repo, the highest-severity bucket wins the row color (Broken > Warning) and S4 shows the Broken cause; secondary causes go to S5.

A policy document that does not parse, or a policy read that answers without a document, says nothing about who may call: the row reads `not inspected` instead of a verdict, and its detail names the reason, `policy does not parse` or `no policy document returned`.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? Yes — every §4 row pairs the state with a concrete cause in the Status column (`pushed images not scanned`, `<N> critical, <M> high vulnerabilities`, `repository policy open to anyone`), so the operator can triage which repo to block without opening detail. The detail view adds the push date and finding count so the follow-up "how bad, how old?" question is one keypress away.

## 5. Out of Scope

- All §3.3 Wave 3 signals (lifecycle policies).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- `ecs` as a related target — `docs/related-resources.md` § Explicitly excluded.
- `eks` as a related target — image resolution lives in Kubernetes, not the EKS API; `ecr` → `ecs-task` covers ECS workloads, and EKS image usage is Wave 3.
- Any write operation. a9s is read-only by design (`docs/architecture.md` §"What is a9s?").

## 6. Citations

One bullet per claim in §§2–4.1.

- shortName + display name — `docs/attention-signals.md § Signals § CI/CD` row `ecr`.
- AWS API URL — `docs/related-resources.md` §Per-type contract, `ecr` row.
- List API `DescribeRepositories` and Repository shape — `AWS SDK Go v2 — ecr/types.Repository § RepositoryName, RepositoryArn, RepositoryUri, EncryptionConfiguration, ImageScanningConfiguration`.
- Wave 2 API `DescribeImages` — `core/aws/ecr_issue_enrichment.go`.
- `cb` related target — `docs/related-resources.md` §`ecr` — "CodeBuild projects that push images."
- `cb` discovery via `Environment.Image` — `a9s-devops (2026-04-20): possible=yes, worth=yes. Project environment image URI is the cheapest deterministic link;`buildspec`scanning needs artifact reads and is out of scope.`
- `cfn` related target — `docs/related-resources.md` §`ecr` — "CloudFormation stack that created the repo."
- `cfn` discovery via tag — `a9s-devops (2026-04-20): possible=yes, worth=yes. The`aws:cloudformation:stack-name` tag is the canonical CFN-managed marker; requires `ecr:ListTagsForResource`per repo.`
- `ct-events` universal pivot — `docs/related-resources.md` §Policy #4.
- `eb-rule` related target — `docs/related-resources.md` §`ecr` — "Image-scan EventBridge events."
- `eb-rule` discovery via `aws.ecr` event pattern — `a9s-devops (2026-04-20): possible=yes, worth=yes. Event source`aws.ecr`(Image Scan / Image Action) with repository-name filter is the definitive reverse-scan link.`
- `ecs-task` related target — `docs/related-resources.md` §`ecr` — "Task defs pull from repo."
- `ecs-task` discovery via `ContainerDefinitions[].Image` — `a9s-devops (2026-04-20): possible=yes, worth=yes. Image URI on container definition is the central "who runs this image?" pivot.`
- `kms` related target and field — `docs/related-resources.md` §`ecr` — "EncryptionConfiguration.KmsKey."
- `kms` discovery — `AWS SDK Go v2 — ecr/types.EncryptionConfiguration § KmsKey, EncryptionType`.
- `lambda` related target — `docs/related-resources.md` §`ecr` — "Lambda functions using container image from this repo."
- `lambda` discovery via `Code.ImageUri` with `PackageType==Image` — `a9s-devops (2026-04-20): possible=yes, worth=yes. Container-image Lambda pointer is on FunctionConfiguration; skip zip-packaged functions.`
- `pipeline` related target — `docs/related-resources.md` §`ecr` — "Pipelines pushing to this repo."
- `pipeline` discovery via `ActionTypeId.Provider==ECR` — `a9s-devops (2026-04-20): possible=yes, worth=yes. ECR source-provider action is the only first-class pipeline→ECR linkage; push-via-CodeBuild is covered by the`cb`pivot.`
- `role` related target — `docs/related-resources.md` §`ecr` — "Pull/push IAM roles."
- `role` discovery via `GetRepositoryPolicy` — `a9s-devops (2026-04-20): possible=yes, worth=yes. Repository policy is the authoritative per-repo principal source; walking the role cache with per-role calls is Wave 3.`
- Wave 2 signal pushed images not scanned — `docs/attention-signals.md § Signals § CI/CD` row `ecr`; registry rules — `AWS SDK Go v2 — ecr/types.RegistryScanningRule § ScanFrequency, § RepositoryFilters`, `ecr/types.RegistryScanningConfiguration § ScanType`; enhanced scanning ignores the repository setting — `Amazon ECR User Guide — Considerations for enhanced scanning`.
- `ScanOnPush` field location — `AWS SDK Go v2 — ecr/types.ImageScanningConfiguration § ScanOnPush`.
- Wave 2 signals `CRITICAL>0` / `HIGH>0` — `docs/attention-signals.md § Signals § CI/CD` row `ecr`.
- `imageScanFindings.findingSeverityCounts` shape — `AWS SDK Go v2 — ecr/types.ImageScanFindings § FindingSeverityCounts`; `DescribeImages` leaves `ImageScanFindingsSummary` and `ImageScanStatus` empty under the current Basic Scanning — `AWS SDK Go v2 — ecr.DescribeImages` operation doc.
- Severity mapping (`!` for Broken, `~` for Warning on Healthy-baseline row) — `.claude/skills/a9s-resource-spec/SKILL.md` §"Mapping rules for §4".
- Wave 3 exclusions (the per-finding list, lifecycle policy rule content) — `docs/attention-signals.md § Not yet implemented`.
- Non-matches (`ecr → ecs`, `ecr → eks`) — `docs/related-resources.md` § Explicitly excluded.
- Read-only invariant — `docs/architecture.md` §"What is a9s?".
- Removed stale `ecs` bullet from detailed `ecr` section — `a9s-resource-spec amendment (2026-04-20): contradicted per-type contract and Non-matches section; reason in HTML comment inline.`

<!-- BEGIN GENERATED: header -->
ecr — CI/CD. Status key: `state` — the column naming it is the status column, and no fetcher writes it, so the cell is the finding phrase.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| ecr.vulnerabilities | <N> critical, <M> high vulnerabilities | broken | wave2 | Images in this repository carry findings at critical severity, and anything deployed from them is running that code today. Rebuild on a patched base image, push it, and roll the deployments that reference the affected tags forward. |
| ecr.vulnerabilities-high | <N> high vulnerabilities | warn | wave2 | Scanning found high-severity findings in this repository's images, so the workloads running them carry known, already-published weaknesses. Rebuild on an updated base image and move the tags forward as part of the next routine deployment. |
| ecr.no-lifecycle-policy | no lifecycle policy | warn | wave2 | No lifecycle policy is set, so every image ever pushed is kept forever: storage cost grows without limit and long-superseded, vulnerable images stay pullable by tag or digest. Add a lifecycle policy that expires untagged images and caps how many versions of each tag are retained. |
| ecr.scan-on-push-off | pushed images not scanned | warn | wave2 | No registry scanning rule matches this repository; once the registry has rules, a repository no rule matches is not scanned on push whatever its own setting says, and without rules its own scan on push is off. An image is not scanned as it arrives, so a known vulnerability in a base layer can reach production without anyone being told. Add a scan-on-push or continuous rule whose filter matches this repository to the registry's scanning configuration. |
| ecr.mutable-tags | tags are mutable | warn | wave1 | An existing tag in this repository can be moved to different image content, so the digest behind a deployed tag can change without any deployment. Set the repository to immutable tags so a tag always names the image it was built from. |
| ecr.public-policy | repository policy open to anyone | broken | wave2 | The repository policy allows any principal, so anyone can use this repository, depending on the actions allowed. Replace the wildcard principal with the accounts or roles that need it, or add a condition that requires the caller's account or ARN to equal one you expect; a condition that only says whether a key is set scopes nothing. |
| ecr.cross-account-policy | repository policy grants another account | warn | wave2 | The repository policy admits a caller from another AWS account, so that account can use this repository, depending on the actions allowed. Confirm each account belongs to a partner you meant to share with, and remove the rest from the repository policy. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| lambda | Lambda Functions | yes |
| cb | CodeBuild Projects | yes |
| cfn | CloudFormation Stacks | yes |
| kms | KMS Key | no |
| ct-events | CloudTrail Events | no |
| eb-rule | EventBridge Rules | yes |
| ecs-task | ECS Tasks | yes |
| pipeline | CodePipelines | yes |
| role | IAM Roles | yes |
<!-- END GENERATED: related -->
