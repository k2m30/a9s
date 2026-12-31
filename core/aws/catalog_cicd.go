// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"net/url"
	"reflect"
	"strings"

	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/consolelink"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"

	cwlogstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	codeartifacttypes "github.com/aws/aws-sdk-go-v2/service/codeartifact/types"
	cbtypes "github.com/aws/aws-sdk-go-v2/service/codebuild/types"
	cptypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
)

func colorPipeline(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

func colorCB(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

func colorECR(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

func colorCodeArtifact(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

var cicdTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:           "CloudFormation Stacks",
		ShortName:      "cfn",
		RowTypes:       []reflect.Type{reflect.TypeFor[cfntypes.Stack]()},
		RefToID:        cfnRefToID,
		HumanizeFields: []string{"status"},
		Aliases:        []string{"cfn", "cloudformation", "stacks"},
		Category:       "CI/CD",
		CloudTrailKey:  "ResourceName:ID",
		LifecycleKey:   "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			arn := r.Fields["arn"]
			if arn == "" {
				return ""
			}
			return consolelink.Regional(region, "cloudformation/home?region="+region+"#/stacks/stackinfo?stackId="+arn)
		},
		FieldKinds: map[string]domain.Kind{
			"creation_time": domain.KindTime,
			"last_updated":  domain.KindTime,
			"output_secret": domain.KindBool,
		},
		Columns: []domain.Column{
			{Key: "stack_name", Title: "Stack Name", Width: 36},
			{Key: "status", Title: "Status", Width: 24},
			{Key: "drift_status", Title: "Drift", Width: 14},
			{Title: "Reason", Path: "StackStatusReason", Width: 32},
			{Key: "creation_time", Title: "Created", Width: 22},
			{Key: "last_updated", Title: "Updated", Width: 22},
			{Key: "description", Title: "Description", Width: 30},
		},
		Children: []domain.ChildViewDef{
			{ChildType: "cfn_events", Key: "enter", ContextKeys: map[string]string{"stack_name": "ID"}, DisplayNameKey: "Name"},
			{ChildType: "cfn_resources", Key: "R", ContextKeys: map[string]string{"stack_name": "ID", "stack_arn": "arn"}, DisplayNameKey: "Name"},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[cfntypes.StackStatus](),
		NormalStates:   []string{string(cfntypes.StackStatusCreateComplete), string(cfntypes.StackStatusUpdateComplete), string(cfntypes.StackStatusImportComplete)},
		UnknownState:   CodeCFNStackUnrecognised,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.CloudFormation} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchCloudFormationStacksPage(ctx, c.CloudFormation, continuationToken)
		}),
		Wave2:     IssueEnricher{Priority: 100, Signals: cfnSignals},
		FieldKeys: []string{"stack_name", "status", "creation_time", "last_updated", "description", "arn", "output_secret", "termination_protection"},
		Related: []domain.RelatedDef{
			{TargetType: "role", DisplayName: "IAM Roles", Checker: checkCfnRole},
			{TargetType: "cfn", DisplayName: "Related Stacks", Checker: checkCFNCFN, NeedsTargetCache: true, Truncated: true},
			{TargetType: "sns", DisplayName: "SNS Topics", Checker: checkCfnSNS},
			{TargetType: "s3", DisplayName: "S3 (stack resources)", Checker: checkCfnS3, Truncated: true, Distinct: "the buckets this stack manages, from ListStackResources"},
			{TargetType: "eb-rule", DisplayName: "EventBridge Rules", Checker: checkCfnEBRule, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("cfn")},
		},
		ComputedDetailPaths: []string{"TemplateBody"},
		DetailEnrich:        enrichCfn,
		Navigable: []domain.NavigableField{
			{FieldPath: "RoleARN", TargetType: "role"},
			{FieldPath: "NotificationARNs", TargetType: "sns"},
		},
		IssueEnricherFieldKeys: signalFields(cfnSignals...),
		Findings: []catalog.FindingDef{
			{Code: CodeCFNStackFailed, Phrase: "<failure status, in words>", Severity: domain.SevBroken, Source: "wave1", Detail: "The stack's last operation failed and the stack is now in a state that decides what you may do next. Read the exact status and the failure options the operation ran under, then choose between retrying, continuing the rollback, updating with a corrected template, or deleting; a stack left in a failed rollback needs the rollback continued before anything else is accepted.", States: []string{string(cfntypes.StackStatusCreateFailed), string(cfntypes.StackStatusUpdateFailed)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeCFNStackRollback, Phrase: "<rollback status, in words>", Severity: domain.SevBroken, Source: "wave1", Detail: "CloudFormation attempted to undo the last change. A completed rollback means the previous template is what is deployed and the update delivered nothing; a rollback that itself failed means the stack is stuck part-way and needs the rollback continued before it will accept another operation. Read the events for the resource that started it either way.", States: []string{string(cfntypes.StackStatusRollbackComplete), string(cfntypes.StackStatusRollbackFailed), string(cfntypes.StackStatusUpdateRollbackComplete), string(cfntypes.StackStatusUpdateRollbackFailed), string(cfntypes.StackStatusImportRollbackComplete), string(cfntypes.StackStatusImportRollbackFailed)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeCFNStackInProgress, Phrase: "<in-progress status, in words>", Severity: domain.SevWarn, Source: "wave1", Detail: "An operation is running against this stack right now, so its resources are being created, replaced or removed and no other change will be accepted until it ends. Watch the stack events until a terminal status appears.", States: []string{string(cfntypes.StackStatusCreateInProgress), string(cfntypes.StackStatusRollbackInProgress), string(cfntypes.StackStatusUpdateInProgress), string(cfntypes.StackStatusUpdateCompleteCleanupInProgress), string(cfntypes.StackStatusUpdateRollbackInProgress), string(cfntypes.StackStatusUpdateRollbackCompleteCleanupInProgress), string(cfntypes.StackStatusImportInProgress), string(cfntypes.StackStatusImportRollbackInProgress), string(cfntypes.StackStatusReviewInProgress)}, Class: catalog.LifecycleTransitional},
			{Code: CodeCFNStackDeleting, Phrase: "delete in progress", Severity: domain.SevWarn, Source: "wave1", Detail: "CloudFormation is removing this stack and every resource it owns that has no retain policy. If the deletion was not intended, the resources already gone cannot be brought back by the stack; check the events for what is left.", States: []string{string(cfntypes.StackStatusDeleteInProgress)}, Class: catalog.LifecycleTearingDown},
			{Code: CodeCFNStackDeleteFailed, Phrase: "delete failed", Severity: domain.SevBroken, Source: "wave1", Detail: "The stack could not be deleted, so some of its resources may still be running and billing, and the stack accepts no update. Read the events for the resource that blocked the deletion, clear the cause, and delete the stack again.", States: []string{string(cfntypes.StackStatusDeleteFailed)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeCFNStackDeleted, Phrase: "delete complete", Severity: domain.SevDim, Source: "wave1", States: []string{string(cfntypes.StackStatusDeleteComplete)}, Class: catalog.LifecycleEnded},
			unrecognisedStateDef(CodeCFNStackUnrecognised, "<status>", "wave1", "CloudFormation reports a stack status a9s does not recognise, so a9s cannot tell whether an operation is running or the stack is settled. Read the stack events before deploying to it."),
			{Code: cfnCodeRecentResourceFailure, Phrase: "recent resource failure", Severity: domain.SevBroken, Source: "wave2", Detail: "At least one resource in this stack reported a failure during its most recent operation, so what is deployed is not what the template describes. Open the failing resource in the events list and fix the cause before the next deployment repeats it."},
			{Code: cfnCodeStackDrifted, Phrase: "stack drifted from template", Severity: domain.SevWarn, Source: "wave2", Detail: "The live resources no longer match the template CloudFormation last applied, so the next stack update may overwrite a change somebody made by hand, or fail outright. Run a drift detail report, then either fold the manual change into the template or revert it."},
			{Code: CodeCFNTerminationProtectionOff, Phrase: "termination protection off", Severity: domain.SevWarn, Source: "wave1", Detail: "A single delete call removes this stack and every resource it owns, with no second step to stop an accidental or scripted deletion. Turn on termination protection so the stack must be unprotected deliberately before it can be deleted.", AppliesInStates: cfnBuiltStates()},
			{Code: CodeCFNOutputSecret, Phrase: "credential in stack outputs", Severity: domain.SevBroken, Source: "wave1", Detail: "A stack output holds what looks like a credential, and outputs are readable by anyone who can describe the stack and importable by any other stack in the account. Move the value into Secrets Manager, export only its name, and rotate the exposed credential."},
		},
	},
	{
		Name:           "CodePipelines",
		ShortName:      "pipeline",
		RowTypes:       []reflect.Type{reflect.TypeFor[cptypes.PipelineSummary]()},
		RefToID:        pipelineRefToID,
		LifecycleKey:   "last_status",
		HumanizeFields: []string{"pipeline_type"},
		Aliases:        []string{"pipeline", "codepipeline", "pipelines"},
		Category:       "CI/CD",
		CloudTrailKey:  "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "codesuite/codepipeline/pipelines/"+url.PathEscape(r.ID)+"/view?region="+region)
		},
		FieldKinds: map[string]domain.Kind{
			"created": domain.KindTime,
			"updated": domain.KindTime,
			"version": domain.KindCount,
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Pipeline Name", Width: 30},
			{Key: "pipeline_type", Title: "Type", Width: 6},
			{Key: "last_status", Title: "Status", Width: 18},
			{Key: "version", Title: "Version", Width: 9},
			{Key: "created", Title: "Created", Width: 22},
			{Key: "updated", Title: "Updated", Width: 22},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "pipeline_stages",
			Key:            "enter",
			ContextKeys:    map[string]string{"pipeline_name": "ID"},
			DisplayNameKey: "Name",
		}},
		Color:                  colorPipeline,
		FetcherClients:         clientsOf(func(c *ServiceClients) []any { return []any{c.CodePipeline} }),
		Fetcher:                fetcherWithClients(FetchCodePipelinesPageWithClients),
		Wave2:                  IssueEnricher{Priority: 10, Signals: pipelineSignals},
		FieldKeys:              []string{"name", "pipeline_type", "version", "created", "updated", "arn"},
		IssueEnricherFieldKeys: signalFields(pipelineSignals...),
		ComputedDetailPaths:    []string{"RoleArn", "ArtifactStore", "ArtifactStores", "Triggers", "Variables", "Stages"},
		DetailEnrich:           enrichPipeline,
		Related: []domain.RelatedDef{
			{TargetType: "cb", DisplayName: "CodeBuild Projects", Checker: checkPipelineCB, NeedsTargetCache: false, Mirror: true},
			{TargetType: "role", DisplayName: "IAM Roles", Checker: checkPipelineRole, NeedsTargetCache: false},
			{TargetType: "cfn", DisplayName: "CloudFormation", Checker: checkPipelineCFN, NeedsTargetCache: false},
			{TargetType: "eb-rule", DisplayName: "EventBridge Rules", Checker: checkPipelineEbRule, NeedsTargetCache: false, Truncated: true},
			{TargetType: "ecr", DisplayName: "ECR Repositories", Checker: checkPipelineECR, NeedsTargetCache: false, Mirror: true},
			{TargetType: "ecs-svc", DisplayName: "ECS Services", Checker: checkPipelineECSSvc, NeedsTargetCache: false},
			{TargetType: "kms", DisplayName: "KMS Key", Checker: checkPipelineKMS, NeedsTargetCache: false},
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkPipelineLambda, NeedsTargetCache: false},
			{TargetType: "s3", DisplayName: "S3 Buckets (artifacts)", Checker: checkPipelineS3, NeedsTargetCache: false},
			{TargetType: "sns", DisplayName: "SNS Topics", Checker: checkPipelineSNS, NeedsTargetCache: false},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("pipeline"), NeedsTargetCache: false},
		},
		Findings: []catalog.FindingDef{
			{Code: pipelineCodeStageFailed, Phrase: "stage failed", Severity: domain.SevBroken, Source: "wave2", Detail: "A stage in this pipeline failed, so nothing after it ran and the change it carries never reached the environments downstream. Open the failed action for its error output, fix the build or deployment it names, then release the change again."},
		},
	},
	{
		Name:           "CodeBuild Projects",
		ShortName:      "cb",
		RowTypes:       []reflect.Type{reflect.TypeFor[cbtypes.Project]()},
		RefToID:        cbRefToID,
		LifecycleKey:   "last_build",
		HumanizeFields: []string{"source_type"},
		Aliases:        []string{"cb", "codebuild"},
		Category:       "CI/CD",
		CloudTrailKey:  "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, accountID string) string {
			acct := consolelink.AccountFromARN(r.Fields["arn"])
			if acct == "" {
				acct = accountID
			}
			if acct == "" {
				return ""
			}
			return consolelink.Regional(region, "codesuite/codebuild/"+acct+"/projects/"+url.PathEscape(r.ID))
		},
		FieldKinds: map[string]domain.Kind{
			"last_modified": domain.KindTime,
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Project Name", Width: 32},
			{Key: "source_type", Title: "Source Type", Width: 14},
			{Key: "last_build", Title: "Status", Width: 18},
			{Key: "description", Title: "Description", Width: 36},
			{Key: "last_modified", Title: "Last Modified", Width: 22},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "cb_builds",
			Key:            "enter",
			ContextKeys:    map[string]string{"project_name": "ID"},
			DisplayNameKey: "project_name",
		}},
		Color:          colorCB,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.CodeBuild} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchCodeBuildProjectsPage(ctx, c.CodeBuild, c.CodeBuild, continuationToken)
		}),
		Wave2:                  IssueEnricher{Priority: 10, Signals: cbSignals},
		FieldKeys:              []string{"name", "source_type", "description", "last_modified", "arn", "degraded_finding"},
		IssueEnricherFieldKeys: signalFields(cbSignals...),
		Related: []domain.RelatedDef{
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkCbLogs, Truncated: true},
			{TargetType: "role", DisplayName: "IAM Roles", Checker: checkCbRole},
			{TargetType: "pipeline", DisplayName: "CodePipelines", Checker: checkCbPipeline, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "sg", DisplayName: "Security Groups", Checker: checkCbSG},
			{TargetType: "subnet", DisplayName: "Subnets", Checker: checkCbSubnet, NeedsTargetCache: false},
			{TargetType: "vpc", DisplayName: "VPC", Checker: checkCbVPC},
			{TargetType: "kms", DisplayName: "KMS Key", Checker: checkCbKMS},
			{TargetType: "alarm", DisplayName: "CloudWatch Alarms", Checker: checkCbAlarm, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ecr", DisplayName: "ECR Repositories", Checker: checkCbECR, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "s3", DisplayName: "S3 Buckets", Checker: checkCbS3, Truncated: true},
			{TargetType: "secrets", DisplayName: "Secrets Manager", Checker: checkCbSecrets, NeedsTargetCache: false, Mirror: true},
			{TargetType: "ssm", DisplayName: "SSM Parameters", Checker: checkCbSSM, NeedsTargetCache: false},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("cb"), NeedsTargetCache: false},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "ServiceRole", TargetType: "role"},
			{FieldPath: "EncryptionKey", TargetType: "kms"},
			{FieldPath: "VpcConfig.VpcId", TargetType: "vpc"},
			{FieldPath: "VpcConfig.Subnets", TargetType: "subnet"},
			{FieldPath: "VpcConfig.SecurityGroupIds", TargetType: "sg"},
		},
		Findings: append([]catalog.FindingDef{
			{Code: cbLatestBuild.failed(), Phrase: "latest build <status>", Severity: domain.SevBroken, Source: "wave2", Detail: "The most recent build of this project did not succeed, so whatever artifact the pipelines behind it consume is stale. Open the build's phase list and logs to find which phase broke, then fix the buildspec, the source, or the missing dependency it names."},
			{Code: CodeCBPublicBuilds, Phrase: "build results publicly visible", Severity: domain.SevBroken, Source: "wave1", Detail: "Build logs, environment variables and artifacts for this project are readable by anyone on the internet without an AWS account, so any credential or internal hostname a build prints is public. Set the project's visibility back to private and rotate anything the logs have already exposed."},
			{Code: CodeCBBuildspecFromSource, Phrase: "buildspec taken from the source repository", Severity: domain.SevWarn, Source: "wave1", Detail: "The build instructions come from a file in the source repository, so anyone who can open a pull request can change what runs inside the build role. Move the buildspec inline into the project definition, or restrict who can trigger builds from unmerged branches."},
			{Code: CodeCBSourceURLCredential, Phrase: "credential in the source repository address", Severity: domain.SevBroken, Source: "wave1", Detail: "The source repository address embeds a username and password or token, which is stored in the project definition and printed in build logs in clear text. Move the credential into a CodeBuild source credential or Secrets Manager entry and rotate it, because it must be assumed leaked."},
			{Code: CodeCBEnvSecret, Phrase: "credential in environment variables", Severity: domain.SevBroken, Source: "wave1", Detail: "A plaintext environment variable on this project holds what looks like a credential; every build log and anyone who can read the project definition sees its value. Move it to Secrets Manager or Parameter Store, reference it by type, and rotate the exposed value."},
			DetailsDeniedFindingDef("cb", ""),
			DetailsUnavailableFindingDef("cb"),
		}, cbLatestBuild.defs("build")...),
	},
	{
		Name:           "ECR Repositories",
		ShortName:      "ecr",
		RowTypes:       []reflect.Type{reflect.TypeFor[ecrtypes.Repository]()},
		RefToID:        ecrRefToID,
		HumanizeFields: []string{"tag_mutability"},
		Aliases:        []string{"ecr", "container-registry"},
		Category:       "CI/CD",
		CloudTrailKey:  "ResourceName:Fields.arn",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "ecr/repositories/"+url.PathEscape(r.ID)+"/?region="+region)
		},
		FieldKinds: map[string]domain.Kind{
			"created_at":     domain.KindTime,
			"scan_on_push":   domain.KindBool,
			"critical_vulns": domain.KindCount,
			"high_vulns":     domain.KindCount,
			"images_scanned": domain.KindCount,
		},
		Columns: []domain.Column{
			{Key: "repository_name", Title: "Repository", Width: 36},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "uri", Title: "URI", Width: 60},
			{Key: "tag_mutability", Title: "Tag Mutability", Width: 16},
			{Key: "scanning", Title: "Scan", Width: 12},
			{Key: "critical_vulns", Title: "Critical", Width: 8},
			{Key: "high_vulns", Title: "High", Width: 6},
			{Key: "images_scanned", Title: "Scanned", Width: 8},
			{Key: "created_at", Title: "Created", Width: 22},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "ecr_images",
			Key:            "enter",
			ContextKeys:    map[string]string{"repository_name": "ID", "repository_uri": "uri"},
			DisplayNameKey: "repository_name",
		}},
		ComputedDetailPaths: []string{"LifecyclePolicy", "RepositoryPolicy"},
		DetailEnrich:        enrichECR,
		Color:               colorECR,
		FetcherClients:      clientsOf(func(c *ServiceClients) []any { return []any{c.ECR} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchECRRepositoriesPage(ctx, c.ECR, continuationToken)
		}),
		Wave2: IssueEnricher{Priority: 100, Signals: ecrSignals},
		FieldKeys: []string{
			"repository_name", "arn", "uri", "tag_mutability", "scan_on_push", "created_at",
		},
		IssueEnricherFieldKeys: signalFields(ecrSignals...),
		Related: []domain.RelatedDef{
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkECRLambda, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "cb", DisplayName: "CodeBuild Projects", Checker: checkECRCodeBuild, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "cfn", DisplayName: "CloudFormation Stacks", Checker: checkECRCFN, Truncated: true},
			{TargetType: "kms", DisplayName: "KMS Key", Checker: checkECRKMS},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("ecr")},
			{TargetType: "eb-rule", DisplayName: "EventBridge Rules", Checker: checkECREbRule, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ecs-task", DisplayName: "ECS Tasks", Checker: checkECRECSTask, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "pipeline", DisplayName: "CodePipelines", Checker: checkECRPipeline, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "role", DisplayName: "IAM Roles", Checker: checkECRRole, Truncated: true},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "EncryptionConfiguration.KmsKey", TargetType: "kms"},
		},
		Findings: []catalog.FindingDef{
			{Code: ecrCodeVulnerabilities, Phrase: "<N> critical, <M> high vulnerabilities", Severity: domain.SevBroken, Source: "wave2", Detail: "Images in this repository carry findings at critical severity, and anything deployed from them is running that code today. Rebuild on a patched base image, push it, and roll the deployments that reference the affected tags forward."},
			{Code: ecrCodeHighVulnerabilities, Phrase: "<N> high vulnerabilities", Severity: domain.SevWarn, Source: "wave2", Detail: "Scanning found high-severity findings in this repository's images, so the workloads running them carry known, already-published weaknesses. Rebuild on an updated base image and move the tags forward as part of the next routine deployment."},
			{Code: ecrCodeNoLifecyclePolicy, Phrase: "no lifecycle policy", Severity: domain.SevWarn, Source: "wave2", Detail: "No lifecycle policy is set, so every image ever pushed is kept forever: storage cost grows without limit and long-superseded, vulnerable images stay pullable by tag or digest. Add a lifecycle policy that expires untagged images and caps how many versions of each tag are retained."},
			{Code: CodeECRScanOnPushOff, Phrase: "pushed images not scanned", Severity: domain.SevWarn, Source: "wave2", Detail: "No registry scanning rule matches this repository; once the registry has rules, a repository no rule matches is not scanned on push whatever its own setting says, and without rules its own scan on push is off. An image is not scanned as it arrives, so a known vulnerability in a base layer can reach production without anyone being told. Add a scan-on-push or continuous rule whose filter matches this repository to the registry's scanning configuration."},
			{Code: CodeECRMutableTags, Phrase: "tags are mutable", Severity: domain.SevWarn, Source: "wave1", Detail: "An existing tag in this repository can be moved to different image content, so the digest behind a deployed tag can change without any deployment. Set the repository to immutable tags so a tag always names the image it was built from."},
		},
		// GetRepositoryPolicy answers a repository with no policy with
		// RepositoryPolicyNotFoundException (Amazon ECR API Reference).
		Policy: &catalog.PolicyDecl{Noun: "repository", Subject: "repository", Public: ecrCodePublicPolicy, Cross: ecrCodeCrossAccountPolicy, PublicSeverity: domain.SevBroken, Source: "wave2", Required: true},
	},
	{
		Name:      "CodeArtifact Repos",
		ShortName: "codeartifact",
		FieldKinds: map[string]domain.Kind{
			"created_time":  domain.KindTime,
			"package_count": domain.KindCount,
		},
		RowTypes:      []reflect.Type{reflect.TypeFor[codeartifacttypes.RepositorySummary]()},
		RefToID:       codeartifactRefToID,
		Aliases:       []string{"codeartifact", "artifact", "ca"},
		Category:      "CI/CD",
		CloudTrailKey: "ResourceName:Fields.repo_name",
		CloudTrailQualifier: catalog.CloudTrailQualifier{
			ParentField: "domain_name",
			EventPaths:  []string{"requestParameters.domain"},
		},
		// A package-manager request is recorded as ReadFromRepository with the
		// repository only in requestParameters (domainName, repositoryName),
		// and no resources entry a ResourceName lookup could find.
		// https://docs.aws.amazon.com/codeartifact/latest/ug/codeartifact-information-in-cloudtrail.html
		CloudTrailAlso: catalog.CloudTrailAlso{
			Key: "EventName:=ReadFromRepository",
			Where: []catalog.CloudTrailMatch{
				{Path: "requestParameters.domainName", Value: "Fields.domain_name"},
				{Path: "requestParameters.repositoryName", Value: "Fields.repo_name"},
			},
		},
		ConsoleURL: func(r domain.Resource, region, accountID string) string {
			acct := r.Fields["domain_owner"]
			if acct == "" {
				acct = consolelink.AccountFromARN(r.Fields["arn"])
			}
			if acct == "" {
				acct = accountID
			}
			domainName := r.Fields["domain_name"]
			repoName := r.Fields["repo_name"]
			if acct == "" || domainName == "" || repoName == "" {
				return ""
			}
			return consolelink.Regional(region, "codesuite/codeartifact/d/"+acct+"/"+url.PathEscape(domainName)+"/r/"+url.PathEscape(repoName))
		},
		Columns: []domain.Column{
			{Key: "repo_name", Title: "Repository", Width: 28},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "domain_name", Title: "Domain", Width: 24},
			{Key: "package_count", Title: "Packages", Width: 8},
			{Key: "description", Title: "Description", Width: 30},
			{Key: "domain_owner", Title: "Owner", Width: 14},
		},
		ComputedDetailPaths: []string{"Upstreams", "ExternalConnections", "PermissionsPolicy"},
		DetailEnrich:        enrichCodeArtifact,
		Color:               colorCodeArtifact,
		FetcherClients:      clientsOf(func(c *ServiceClients) []any { return []any{c.CodeArtifact} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchCodeArtifactReposPage(ctx, c.CodeArtifact, continuationToken)
		}),
		Wave2:                  IssueEnricher{Priority: 100, Signals: codeartifactSignals},
		FieldKeys:              []string{"repo_name", "domain_name", "description", "domain_owner", "arn", "admin_account", "created_time"},
		IssueEnricherFieldKeys: signalFields(codeartifactSignals...),
		Related: []domain.RelatedDef{
			{TargetType: "kms", DisplayName: "KMS Key", Checker: checkCodeartifactKMS, NeedsTargetCache: false},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("codeartifact"), NeedsTargetCache: false},
		},
		Findings: []catalog.FindingDef{
			{Code: codeartifactCodeNoPermissionsPolicy, Phrase: "no permissions policy", Severity: domain.SevWarn, Source: "wave2", Detail: "The repository has no resource policy, so who may read and publish depends entirely on the IAM policies attached to each caller and there is no single place to see or restrict it. Attach a repository policy naming the accounts and roles allowed to pull, and the smaller set allowed to publish."},
		},
		// GetRepositoryPermissionsPolicy answers a repository with no policy
		// with ResourceNotFoundException (CodeArtifact API Reference).
		Policy: &catalog.PolicyDecl{Noun: "repository", Subject: "repository", Public: codeartifactCodePublicAccessPolicy, Cross: codeartifactCodeCrossAccountPolicy, PublicSeverity: domain.SevBroken, Source: "wave2", Required: true},
	},
}

// cicdChildTypes is the declarative child-type catalog for the CI/CD category.
// Each per-category `<cat>ChildTypes` slice is appended into allChildTypes()
// in install.go.
//
// Each entry carries Name/ShortName/Columns/CopyField plus FieldKeys and a
// ChildFetcher closure.
var cicdChildTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:         "CodeBuild Builds",
		ShortName:    "cb_builds",
		RowTypes:     []reflect.Type{reflect.TypeFor[cbtypes.Build]()},
		LifecycleKey: "build_status",
		ConsoleURL: func(r domain.Resource, region, accountID string) string {
			buildID := r.Fields["build_id"]
			if buildID == "" {
				return ""
			}
			proj, _, ok := strings.Cut(buildID, ":")
			if !ok || proj == "" {
				return ""
			}
			acct := consolelink.AccountFromARN(r.Fields["build_arn"])
			if acct == "" {
				acct = accountID
			}
			if acct == "" {
				return ""
			}
			return consolelink.Regional(region, "codesuite/codebuild/"+acct+"/projects/"+url.PathEscape(proj)+"/build/"+url.PathEscape(buildID))
		},
		FieldKinds: map[string]domain.Kind{
			"start_time":   domain.KindTime,
			"duration":     domain.KindDuration,
			"end_time":     domain.KindTime,
			"build_number": domain.KindCount,
		},
		Columns:      resource.CBBuildColumns(),
		CopyField:    "build_id",
		Color:        colorAnyFindingOrHealthy,
		StateEnum:    enumValues[cbtypes.StatusType](),
		NormalStates: []string{string(cbtypes.StatusTypeSucceeded)},
		UnknownState: CodeCBBuildUnrecognised,
		FieldKeys: []string{
			"build_number", "build_status", "start_time", "end_time",
			"duration", "source_version_short", "initiator", "build_id",
			"build_arn", "current_phase", "source_version",
			"resolved_source_version", "log_group_name", "log_stream_name",
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "cb_build_logs",
			Key:            "enter",
			ContextKeys:    map[string]string{"log_group_name": "log_group_name", "log_stream_name": "log_stream_name", "build_number": "build_number"},
			DisplayNameKey: "build_number",
			DrillCondition: func(r domain.Resource) bool {
				// A build that never reached provisioning has a group but no
				// stream, and GetLogEvents refuses an empty stream name.
				return r.Fields["log_group_name"] != "" && r.Fields["log_stream_name"] != ""
			},
			DrillBlockMessage: "Build logs not available in CloudWatch",
		}},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchCBBuilds(ctx, c.CodeBuild, c.CodeBuild, parentCtx, continuationToken)
		}),
		Findings: []catalog.FindingDef{
			{Code: CodeCBBuildFailed, Phrase: "failed", Severity: domain.SevBroken, Source: "wave1", Detail: "The build did not succeed, so nothing it produced has been proven. Artifacts may still have been uploaded, because the upload phase runs even after the build phase fails, and a stale or partial artifact in the usual place is worse than none. Open the failing phase in the logs, and treat any output as unpublished until it has been rebuilt.", States: []string{string(cbtypes.StatusTypeFailed)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeCBBuildFault, Phrase: "fault", Severity: domain.SevBroken, Source: "wave1", Detail: "The build stopped because of an error inside the build service rather than in your commands, so the failure says nothing about the code. Retry it, and if it repeats check the compute type, the build image, and the VPC configuration the project uses.", States: []string{string(cbtypes.StatusTypeFault)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeCBBuildTimedOut, Phrase: "timed out", Severity: domain.SevBroken, Source: "wave1", Detail: "The build hit the project's timeout and was killed part-way, so its artifacts are incomplete or absent. Find the phase that was still running when it was cut off — a hung test or a slow dependency fetch is typical — or raise the project's timeout if the build genuinely needs longer.", States: []string{string(cbtypes.StatusTypeTimedOut)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeCBBuildInProgress, Phrase: "in progress", Severity: domain.SevWarn, Source: "wave1", Detail: "This build is still running, so its outcome is not known and any artifact it will publish does not exist yet. Wait for it to finish before treating the tag or artifact it targets as available.", States: []string{string(cbtypes.StatusTypeInProgress)}, Class: catalog.LifecycleTransitional},
			{Code: CodeCBBuildStopped, Phrase: "stopped (cancelled)", Severity: domain.SevDim, Source: "wave1", States: []string{string(cbtypes.StatusTypeStopped)}, Class: catalog.LifecyclePaused},
			unrecognisedStateDef(CodeCBBuildUnrecognised, "<status>", "wave1", "CodeBuild reports a build status a9s does not recognise, so a9s cannot tell whether the build is running, succeeded or failed. Open the build in the CodeBuild console before relying on its artifacts."),
			DetailsDeniedFindingDef("cb_builds", ""),
			DetailsUnavailableFindingDef("cb_builds"),
		},
	},
	{
		Name:         "Build Logs",
		ShortName:    "cb_build_logs",
		RowTypes:     []reflect.Type{reflect.TypeFor[cwlogstypes.OutputLogEvent]()},
		TitleOmitsID: true,
		ConsoleURL:   logEventConsoleURL,
		FieldKinds: map[string]domain.Kind{
			"timestamp":      domain.KindTime,
			"ingestion_time": domain.KindTime,
		},
		Columns:   resource.CBBuildLogColumns(),
		CopyField: "message",
		FieldKeys: []string{"timestamp", "message", "ingestion_time", "event_id", "log_group", "log_stream", "status"},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchCBBuildLogs(ctx, c.CloudWatchLogs, parentCtx["log_group_name"], parentCtx["log_stream_name"], continuationToken)
		}),
	},
	{
		Name:      "Pipeline Stages",
		ShortName: "pipeline_stages",
		RowTypes:  []reflect.Type{reflect.TypeFor[PipelineStageRow]()},
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			name := r.Fields["pipeline_name"]
			if name == "" {
				return ""
			}
			return consolelink.Regional(region, "codesuite/codepipeline/pipelines/"+url.PathEscape(name)+"/view?region="+region)
		},
		FieldKinds: map[string]domain.Kind{
			"last_change_time": domain.KindTime,
		},
		Columns:      resource.PipelineStageColumns(),
		CopyField:    "external_url",
		Color:        colorAnyFindingOrHealthy,
		LifecycleKey: "action_status",
		StateEnum:    enumValues[cptypes.ActionExecutionStatus](),
		NormalStates: []string{string(cptypes.ActionExecutionStatusSucceeded)},
		UnknownState: CodePipelineActionUnrecognised,
		FieldKeys: []string{
			"stage_name", "stage_status", "action_name", "action_status",
			"last_change_time", "external_url", "action_token",
			"action_error_details", "revision_id", "revision_summary", "pipeline_name",
		},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchPipelineStages(ctx, c.CodePipeline, parentCtx, continuationToken)
		}),
		Findings: []catalog.FindingDef{
			{Code: CodePipelineActionFailed, Phrase: "failed", Severity: domain.SevBroken, Source: "wave1", Detail: "This action failed, so the pipeline stopped here and the change never reached the stages after it. Open the action's execution details for the provider error it returned, fix that, then retry the stage.", States: []string{string(cptypes.ActionExecutionStatusFailed)}, Class: catalog.LifecycleFailedLive},
			{Code: CodePipelineActionInProgress, Phrase: "in progress", Severity: domain.SevWarn, Source: "wave1", Detail: "This action is running now, so the change it carries has not reached the stages after it yet. Wait for it to finish before treating the release as deployed.", States: []string{string(cptypes.ActionExecutionStatusInProgress)}, Class: catalog.LifecycleTransitional},
			{Code: CodePipelineActionAbandoned, Phrase: "abandoned", Severity: domain.SevDim, Source: "wave1", States: []string{string(cptypes.ActionExecutionStatusAbandoned)}, Class: catalog.LifecyclePaused},
			unrecognisedStateDef(CodePipelineActionUnrecognised, "<status>", "wave1", "CodePipeline reports an action status a9s does not recognise, so a9s cannot tell whether the action ran, failed or is still running. Open the pipeline execution in the CodePipeline console before relying on this stage."),
		},
	},
}
