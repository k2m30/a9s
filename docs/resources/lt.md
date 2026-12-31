---
shortName: lt
name: Launch Templates
awsApiRef: https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_ResponseLaunchTemplateData.html
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
  - docs/historical/analysis/enrichment-visibility.md
---

# lt — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column, glyphs, and detail view should look like — the should-be, not the is. Implementation conforms to this doc; tests assert against it. When code and this doc disagree, the code is wrong.

## 1. Identity

- **shortName**: `lt` (aliases: `launch-template`, `launchtemplate`, `launch-templates`, `lts`)
- **Display name**: Launch Templates
- **AWS API reference**: <https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_ResponseLaunchTemplateData.html>
- **List API**: `DescribeLaunchTemplates` (paginated; carries NO `LaunchTemplateData` — identity/version-number/creator facts only)
- **Describe API (if any)**: `DescribeLaunchTemplateVersions(Versions=["$Default"])`, one call per template — the single extra call that funds ALL §2 data pivots AND all §3.2 signals. `$Default` (not `$Latest`) is what `asg`/`ng`/`ec2` actually resolve at launch; `$Latest` is staging.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` § Per-type contract: `ami`, `asg`, `ec2`, `kms`, `ng`, `sg`, `subnet`, `ct-events`.

### `ami`

- **Why related**: `LaunchTemplateData.ImageId` — the image new instances boot from; "what exactly does this template launch".
- **How discovered**: read field on the `$Default` version; pivot ONLY when the value matches `ami-` (a `resolve:ssm:` reference is a display fact, not a pivot).
- **Count shown**: yes.

### `asg`

- **Why related**: "which fleets launch from this template" — the blast radius of a bad default-version bump.
- **How discovered**: cross-reference the already-loaded `asg` list by `AutoScalingGroup.LaunchTemplate`, `MixedInstancesPolicy.LaunchTemplate.LaunchTemplateSpecification`, and per-`Overrides[]` specifications. A specification carries a `LaunchTemplateId` or a `LaunchTemplateName` — the API requires either — and both name the template. Zero extra API calls.
- **Count shown**: yes.

### `ec2`

- **Why related**: instances actually running from this template — direct, ASG-launched, and NG-launched alike.
- **How discovered**: cross-reference the already-loaded `ec2` list by the AWS auto-tag `aws:ec2launchtemplate:id`. Degrades to unknown (`?`) when the ec2 cache is truncated — never a fake 0. No dedicated `DescribeInstances` call.
- **Count shown**: yes (unknown when the sibling cache is truncated).

### `kms`

- **Why related**: `BlockDeviceMappings[].Ebs.KmsKeyId` — which key encrypts the volumes this template provisions.
- **How discovered**: read field on the `$Default` version; key-id/ARN forms only (alias forms are detail-only). Zero counts are the normal case.
- **Count shown**: yes.

### `ng`

- **Why related**: EKS node groups pinning this template — the other fleet consumer.
- **How discovered**: cross-reference the already-loaded `ng` list by `Nodegroup.LaunchTemplate.Id`/`Name`. Zero extra API calls.
- **Count shown**: yes.

### `sg`

- **Why related**: the security groups every launched instance lands in — first stop for "will this instance be reachable".
- **How discovered**: union of `LaunchTemplateData.SecurityGroupIds` ∪ `NetworkInterfaces[].Groups` (mutually exclusive by API design). `SecurityGroups` (names, EC2-Classic legacy) are detail-only.
- **Count shown**: yes.

### `subnet`

- **Why related**: `NetworkInterfaces[].SubnetId` — a template that pins a subnet pins instance placement.
- **How discovered**: read field on the `$Default` version; usually empty by design (the subnet normally comes from the ASG/NG side) — rendered only when non-empty.
- **Count shown**: yes.

### `ct-events`

- **Why related**: audit trail — "who bumped the default version" is the first incident question for a bad rollout. Universal pivot — applies to every registered type; see docs/related-resources.md §Policy.
- **How discovered**: CloudTrail LookupEvents by LaunchTemplateId.
- **Count shown**: yes.

Explicitly excluded: `role` and `eks` — `docs/related-resources.md` § `lt`.

## 3. Attention / Issues Algorithm

**Source API**: [DescribeLaunchTemplateVersions](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_DescribeLaunchTemplateVersions.html)

Transcribed from `docs/attention-signals.md § Signals § COMPUTE` row `lt`.

### 3.1 Wave 1 — zero extra API calls

`DescribeLaunchTemplates` returns no field an operator can act on, so the fetcher reads each template's default version before it builds the row. The signals below are computed from that response as the row is built, with no second pass.

Deliberately not Wave-1 signals (a9s-devops 2026-07-14): `DefaultVersionNumber != LatestVersionNumber` is DISPLAY ONLY (live-witnessed as the healthy steady state — a pending-rollout latest version is normal working practice; flagging it is alarm fatigue). "Who references this template" is answered by the related panel (`asg`/`ng`/`ec2` pivot counts, one detail keypress) — NOT a list column: a cross-cache computed column has no existing mechanism and an unreferenced template is not a problem worth flagging (templates are free and inert). `CreatedBy`/`CreateTime` are plain columns.

- **Signal**: per-template `DescribeLaunchTemplateVersions` denied — the row is KEPT with all its list fields (`details denied`, shared rich-degradation contract).
  - **State bucket**: Warning.
  - **API call**: the denial IS the response.
  - **Cost shape**: per-resource.

- **Signal**: `DescribeLaunchTemplateVersions` answered with nothing usable.
  - **State bucket**: Warning.
  - **How obtained**: read off what the fetcher already holds for the row, with no extra call.

### 3.2 Wave 2 — bounded extra API calls

The deprecated-AMI and user-data signals ride the fetcher's `DescribeLaunchTemplateVersions(Versions=["$Default"])` call, one per template; the IMDSv1 and deprecated-AMI signals share one batched `DescribeImages` read, and the encryption signal one `GetEbsEncryptionByDefault` read.

- **Signal**: any `BlockDeviceMappings[].Ebs.Encrypted == false` — explicitly disabled EBS encryption — while the Region does not encrypt new EBS volumes by default. With encryption by default on, "you cannot disable it for individual volumes or snapshots in that Region" (Amazon EBS User Guide, "Enable Amazon EBS encryption by default"), so the explicit `false` is overridden. `nil` takes the Region default and is never flagged.
  - **State bucket**: Warning.
  - **API call**: `GetEbsEncryptionByDefault`, one per pass, made only when a template sets `Encrypted == false`. A failed read leaves those templates not inspected.
  - **Cost shape**: per-account.

- **Signal**: the `ImageId`'s `DeprecationTime` is past — new launches use a deprecated image. The `ami` list holds the images the account owns, so an image it holds is judged from it. An image absent from the complete list (shared, or from the Marketplace) is resolved by ID: one `DescribeImages(image-id=…, IncludeDeprecated=true)` for the pass, the walk the IMDSv1 signal reads too, judges it; an image that read does not return reads not inspected under `AMI not returned by DescribeImages`, and a refused read under `DescribeImages`. On an unloaded or truncated list an absent AMI may sit on an unread page, so the row reads not inspected under the list's cause and no image is read for it. `resolve:ssm:` references are skipped.
  - **State bucket**: Warning.
  - **API call**: none for an owned image; `DescribeImages` by ID, one batched read per pass, for the images the complete list does not hold.
  - **Cost shape**: per-account.

- **Signal**: `MetadataOptions.HttpTokens != "required"` — IMDSv1 allowed. Each setting follows the EC2 order of precedence: the value the template sets, then the Region's account-level default (`GetInstanceMetadataDefaults`), then, for `HttpTokens` alone, the AMI's `ImdsSupport` (`v2.0` requires IMDSv2; absent allows IMDSv1). An account with `HttpTokensEnforced = enabled` fails every launch that resolves to `optional`, so no signal. A disabled endpoint, set on the template or by the account default, is NOT a risk and produces no signal. A failed account-defaults read, an AMI `DescribeImages` does not return, or one chosen at launch (a `resolve:ssm:` reference, or no `ImageId`) leaves the row not inspected.
  - **State bucket**: Warning.
  - **API call**: `GetInstanceMetadataDefaults`, read once for the session and shared with the asg pass, and the pass's one `DescribeImages` walk (`image-id` filter, up to 200 values per request) for every AMI of a template only its image can decide: one that leaves `HttpTokens` unset where the Region's defaults neither enforce IMDSv2, require tokens nor disable the endpoint; none when every template or the defaults decide it.
  - **Cost shape**: per-page batch.

- **Signal**: credential in the `$Default` version's `UserData`.
  - **State bucket**: Broken.
  - **How obtained**: read on the type's bounded Wave 2 pass, which the catalog registers for this type.

### 3.3 Wave 3 — OUT OF SCOPE

- OUT OF SCOPE: version diffing (`$Default` vs `$Latest` — N calls; "read the diff" drill-down).
- OUT OF SCOPE: `IamInstanceProfile`→role resolution (`iam:GetInstanceProfile`).
- OUT OF SCOPE: `ssm:GetParameter` AMI-reference resolution.
- OUT OF SCOPE: dedicated `DescribeInstances`-by-tag sweep.
- OUT OF SCOPE: spot/CPU/placement deep-config analysis.

### 3.4 Detail

The detail, YAML and JSON views show `UserData`, the `$Default` version's user data decoded (base64, then gzip when it is compressed), from the list read. No extra call.

## 4. Issue Visualization

Surfaces S1–S5 per `docs/attention-signals.md § Visualization Surfaces`; wave→surface mapping as standard. Every signal is color-bearing — the fleet color invariant ("color derives from findings", the conformance-gate owner rule) applies to the enricher-borne deprecated-AMI check too: its row renders Warning-colored like any other finding. Its `~` class affects only the S1 aggregation (no badge bump — the badge counts state rows and `!`-class checks) and S5 ordering.

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) |
|---|---|---|---|---|---|
| EBS encryption off explicitly, Region EBS encryption by default off | 2 | Warning | `~` | S2, S3, S4, S5 | `EBS encryption disabled` |
| `DescribeLaunchTemplateVersions` denied | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `details denied` |
| `DescribeLaunchTemplateVersions` answered with nothing usable | 1 | Warning | `~` | S1, S2, S3, S4, S5 | `details unavailable` |
| IMDSv1 allowed | 2 | Warning | `~` | S2, S3, S4, S5 | `IMDSv1 allowed` |
| deprecated AMI | 2 | Warning | `~` | S2, S3, S4, S5 | `deprecated AMI` |
| credential in the `$Default` version's `UserData` | 2 | Broken | `!` | S1, S2, S3, S4, S5 | `credential in user data` |

Notes:

- No raw AWS enum reaches a rendered surface.
- Multiple findings stack with the framework `(+N)` suffix; S5 enumerates each.
- AccessDenied on `ec2:DescribeLaunchTemplates`: menu row shows the error state, never `0`.
- Healthy templates (IMDSv2 required, no explicit-off encryption, current AMI) render green with a blank Status — the normal case for a well-run account is a silent list.
- The deprecated-AMI check does not bump the `issues:N` badge (S1 counts urgent findings only) — the template still launches; the Warning-colored row plus the Status phrase flag it for the next maintenance window.
- `DescribeLaunchTemplateVersions` denied: an authorization failure renders `details denied`; a non-authorization describe failure (nil body, transient error, no `$Default` version in the response) renders the neutral `details unavailable`.

## 4.1 UX review (two sentences)

Every problem row names its cause in the Status column (`IMDSv1 allowed`, `EBS encryption disabled`, `deprecated AMI`), so the 3am operator triages without opening detail. The blast-radius question — which fleets and instances launch from this template — is answered by the `asg`/`ng`/`ec2` pivot counts one detail keypress away.

## 5. Out of Scope

- All §3.3 Wave 3 items.
- `role`/`eks` pivots (§2 exclusions with citations).
- Flagging `DefaultVersionNumber != LatestVersionNumber` or unreferenced templates (§3.1 — deliberate non-signals).
- Any UI element not in S1–S5; any write operation (`architecture.md` §"What is a9s?").

## 6. Citations

- Pivot set and exclusions — `docs/related-resources.md` § `lt`; one-call `$Default` budget noted there.
- List shape carries no data fields — `AWS SDK Go v2 — ec2/types.LaunchTemplate` (identity, `DefaultVersionNumber`/`LatestVersionNumber`, `CreatedBy`, `CreateTime`, `Tags` only).
- IMDSv1 signal — `AWS SDK Go v2 — ec2/types.LaunchTemplateInstanceMetadataOptions § HttpTokens` ("optional — … you receive the IMDSv1 role credentials"); order of precedence — `Amazon EC2 User Guide — Configure the Instance Metadata Service options § Order of precedence for instance metadata options` ("Precedence 1: Instance configuration at launch … Precedence 2: Account settings – If a value is not specified at instance launch, then it is determined by the account-level settings … Precedence 3: AMI configuration – If a value is not specified at instance launch or at the account level, then it is determined by the AMI configuration. This applies only to `HttpTokens` and `HttpPutResponseHopLimit`."); `AWS SDK Go v2 — ec2/types.Image § ImdsSupport` ("Instances launched from this AMI will have HttpTokens automatically set to required"); `a9s-devops (2026-07-14): possible=yes, worth=yes. dbi-PubliclyAccessible class; SSRF/credential-theft precedent.`
- Encryption signal — `AWS SDK Go v2 — ec2/types.LaunchTemplateEbsBlockDevice § Encrypted, § KmsKeyId`; nil-is-unknown rule — `a9s-devops (2026-07-14): possible=yes, worth=yes. Default-encryption accounts make nil legitimate; flagging nil is a false positive.`
- Deprecated-AMI signal — `docs/attention-signals.md § Signals § COMPUTE` row `ami`; `a9s-devops (2026-07-14): possible=yes, worth=yes. Not-in-cache ≠ deregistered — public/marketplace AMIs legitimately absent.`
- `$Default`-not-`$Latest` read — `a9s-devops (2026-07-14): $Default is what asg/ng/ec2 resolve at launch; $Latest is staging.`
- default≠latest display-only, no unused-flag — `a9s-devops (2026-07-14): possible=yes, worth=no. Healthy steady state; alarm fatigue; templates free+inert.`
- references answered by the related panel, not a list column — `user (2026-07-14): reuse common techniques fit to current infrastructure, no resource-specific machinery. A cross-cache computed list column has no house mechanism; the asg/ng/ec2 pivots already carry the counts.`
- sg union discovery — `AWS SDK Go v2 — ec2/types.ResponseLaunchTemplateData § SecurityGroupIds, § SecurityGroups, § NetworkInterfaces` (ids vs legacy names vs per-ENI groups).
- ec2 cross-ref by auto-tag — `a9s-devops (2026-07-14): aws:ec2launchtemplate:id auto-tag catches direct+ASG+NG launches; degrade to unknown on truncated cache, never fake 0.`
- role exclusion — `a9s-devops (2026-07-14): IamInstanceProfile is a profile, not a role; second call or dishonest heuristic required.`
- Degraded-row contract — shared rich degradation (fleet contract since v3.50.0, rich form since transfer).
- Read-only invariant — `docs/architecture.md` § "What is a9s?".

<!-- BEGIN GENERATED: header -->
lt — COMPUTE. Status key: `status` — the column naming it is the status column, and no fetcher writes it, so the cell is the finding phrase.
<!-- END GENERATED: header -->

<!-- BEGIN GENERATED: findings -->
| Code | Phrase | Severity | Source | Detail |
| --- | --- | --- | --- | --- |
| lt.warn.imdsv1 | IMDSv1 allowed | warn | wave2 | Instances launched from this template answer metadata requests without a session token, so a request-forgery bug in anything they run can read the attached role's credentials. Set the template's metadata options to require tokens, then launch a new version. |
| lt.warn.unencrypted | EBS encryption disabled | warn | wave2 | A block device in this template sets encryption off explicitly and the Region does not encrypt new EBS volumes by default, so every instance launched from it gets an unencrypted volume. Remove the override or set it to encrypted and publish a new template version, or turn on EBS encryption by default for the Region. |
| lt.warn.deprecated_ami | deprecated AMI | warn | wave2 | The template's default version launches an image AWS has deprecated, so every instance this template creates starts from something no longer maintained. Update the default version to a current image before the next scale-out uses it. |
| lt.user-data-secret | credential in user data | broken | wave2 | A credential is pasted into the default version's user data, so it is readable by anyone who can call ec2:DescribeLaunchTemplateVersions and lands on every instance launched from this template. Move the value to Secrets Manager or Systems Manager Parameter Store and rotate it. |
| lt.warn.details_denied | details denied | warn | wave1 | Reading this template's default version was denied, so its metadata, block-device and image settings are unjudged rather than clean. Grant the role you browse with permission to read launch template versions, then refresh. |
| lt.warn.details_unavailable | details unavailable | warn | wave1 | The per-item describe call for this row failed, so a9s can show its name and nothing about its posture — the row is unjudged, not healthy. Retry the refresh; if it persists, check the service's health and whether the call is being throttled. |
<!-- END GENERATED: findings -->

<!-- BEGIN GENERATED: related -->
| Target Type | Display Name | Truncated? |
| --- | --- | --- |
| ami | AMI | no |
| asg | Auto Scaling Groups | yes |
| ec2 | EC2 Instances | yes |
| kms | KMS Key | no |
| ng | EKS Node Groups | yes |
| sg | Security Groups | no |
| subnet | Subnets | no |
| ct-events | CloudTrail Events | no |
<!-- END GENERATED: related -->
