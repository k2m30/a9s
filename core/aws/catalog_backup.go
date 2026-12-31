// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"reflect"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/consolelink"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"

	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
)

// colorBackup classifies a Backup plan. All signals come from
// EnrichBackupJobs (backup_issue_enrichment.go, Source: "wave2:backup").
func colorBackup(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

var backupTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:          "Backup Plans",
		ShortName:     "backup",
		RowTypes:      []reflect.Type{reflect.TypeFor[BackupPlanRow]()},
		LifecycleKey:  "status",
		Aliases:       []string{"backup", "backup-plans"},
		Category:      "BACKUP",
		CloudTrailKey: "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "backup/home?region="+region+"#/backupplan/details/"+r.ID)
		},
		FieldKinds: map[string]domain.Kind{
			"creation_date":  domain.KindTime,
			"last_execution": domain.KindTime,
		},
		ComputedDetailPaths: []string{"Rules"},
		DetailEnrich:        enrichBackupPlan,
		Columns: []domain.Column{
			{Key: "plan_name", Title: "Plan Name", Width: 32},
			{Key: "status", Title: "Status", Width: 40},
			{Key: "plan_id", Title: "Plan ID", Width: 38},
			{Key: "creation_date", Title: "Created", Width: 22},
			{Key: "last_execution", Title: "Last Execution", Width: 22},
		},
		// Wave 2 enricher surfaces plans whose recent backup jobs have
		// failed — Wave 1 list is declarative config.
		Color:          colorBackup,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.Backup} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchBackupPlansPage(ctx, c.Backup, continuationToken)
		}),
		Wave2:     IssueEnricher{Priority: 100, Signals: backupSignals},
		FieldKeys: []string{"plan_name", "plan_id", "creation_date", "last_execution"},
		Related: []domain.RelatedDef{
			{TargetType: "role", DisplayName: "IAM Roles", Checker: checkBackupRole, Truncated: true},
			{TargetType: "kms", DisplayName: "KMS Keys", Checker: checkBackupKMS},
			{TargetType: "sns", DisplayName: "SNS Topics", Checker: checkBackupSNS, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("backup")},
		},
		IssueEnricherFieldKeys: signalFields(backupSignals...),
		Findings: []catalog.FindingDef{
			{Code: backupCodeJobFailed, Phrase: "<N job(s)> failed in last <N>h", Severity: domain.SevBroken, Source: "wave2", Detail: "A backup job for this plan did not complete in the last day, so the recovery points you expect for that window do not exist. Open the job for its status message: an IAM permission, a resource deleted mid-job, or a vault lock rule are the usual causes. A plan cannot be rerun, so once it is fixed either start an on-demand backup for each resource that was missed or wait for the next scheduled run."},
			{Code: backupCodeJobPartial, Phrase: "partial: <N> of <M job(s)>", Severity: domain.SevWarn, Source: "wave2", Detail: "Some of this plan's backup jobs in the last day ended as partial, which AWS Backup reports for a job that did not back up everything it was asked to, so the recovery point of that job may be incomplete. Open each partial job for its status message, and check the backup role's permissions on what the job was asked to back up."},
		},
	},
}

var backupChildTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:         "Stack Events",
		ShortName:    "cfn_events",
		RowTypes:     []reflect.Type{reflect.TypeFor[cfntypes.StackEvent]()},
		LifecycleKey: "resource_status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			arn := r.Fields["stack_arn"]
			if arn == "" {
				return ""
			}
			return consolelink.Regional(region, "cloudformation/home?region="+region+"#/stacks/events?stackId="+arn)
		},
		FieldKinds: map[string]domain.Kind{
			"timestamp": domain.KindTime,
		},
		Columns:      resource.CfnEventColumns(),
		Color:        colorAnyFindingOrHealthy,
		StateEnum:    cfnEventStatuses(),
		NormalStates: cfnResourceNormal,
		UnknownState: CodeCfnEventUnrecognised,
		FieldKeys: []string{
			"timestamp", "logical_resource_id", "resource_type",
			"resource_status", "resource_status_reason", "stack_arn",
		},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchCfnEvents(ctx, c.CloudFormation, parentCtx["stack_name"], continuationToken)
		}),
		Findings: []catalog.FindingDef{
			{Code: CodeCfnEventFailed, Phrase: "<failure status, lowercased>", Severity: domain.SevBroken, Source: "wave1", Detail: "This resource operation failed. What happens next depends on the stack's failure options and on what else depended on this resource: CloudFormation may roll the stack back, keep the resources that already succeeded, or carry on with independent ones. Read this event's status reason and then the stack's terminal status before acting.", States: cfnResourceFailed, Class: catalog.LifecycleFailedLive},
			{Code: CodeCfnEventRollback, Phrase: "<rollback status, lowercased>", Severity: domain.SevBroken, Source: "wave1", Detail: "CloudFormation finished undoing a change here, so what is deployed is the previous configuration and the change the operation carried is not in place. Read the failed event before this one for what started the rollback.", States: cfnResourceRollback, Class: catalog.LifecycleFailedLive},
			{Code: CodeCfnEventInProgress, Phrase: "<in-progress status, lowercased>", Severity: domain.SevWarn, Source: "wave1", Detail: "The step is still running, so the stack is mid-change and its resources may be replaced or briefly unavailable until it finishes. Wait for the matching completion event rather than starting another operation on the stack.", States: cfnEventInProgress, Class: catalog.LifecycleTransitional},
			{Code: CodeCfnEventDeleting, Phrase: "delete in progress", Severity: domain.SevWarn, Source: "wave1", Detail: "CloudFormation is deleting this resource as part of the stack operation; once it finishes, the resource and its data are gone unless a retain policy keeps them. Wait for the matching completion event before acting on the stack.", States: stateValues(cfntypes.ResourceStatusDeleteInProgress), Class: catalog.LifecycleTearingDown},
			{Code: CodeCfnEventDeleted, Phrase: "deleted", Severity: domain.SevDim, Source: "wave1", States: stateValues(cfntypes.ResourceStatusDeleteComplete), Class: catalog.LifecycleEnded},
			unrecognisedStateDef(CodeCfnEventUnrecognised, "<status>", "wave1", "CloudFormation reports an event status a9s does not recognise, so a9s cannot tell whether this step succeeded, failed or is still running. Read the event's status reason before acting on the stack."),
		},
	},
	{
		Name:         "Stack Resources",
		ShortName:    "cfn_resources",
		RowTypes:     []reflect.Type{reflect.TypeFor[cfntypes.StackResourceSummary]()},
		LifecycleKey: "resource_status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			arn := r.Fields["stack_arn"]
			if arn == "" {
				return ""
			}
			return consolelink.Regional(region, "cloudformation/home?region="+region+"#/stacks/resources?stackId="+arn)
		},
		FieldKinds: map[string]domain.Kind{
			"last_updated": domain.KindTime,
		},
		Columns:       resource.CfnResourceColumns(),
		Color:         colorAnyFindingOrHealthy,
		StateEnum:     enumValues[cfntypes.ResourceStatus](),
		NormalStates:  cfnResourceNormal,
		UnknownState:  CodeCfnResourceUnrecognised,
		StateRequired: true,
		FieldKeys: []string{
			"logical_resource_id", "physical_resource_id", "resource_type",
			"resource_status", "drift_status", "last_updated", "stack_arn",
		},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			result, err := FetchCfnResources(ctx, c.CloudFormation, parentCtx["stack_name"], continuationToken)
			if err != nil {
				return result, err
			}
			// StackResourceSummary carries no stack ARN of its own (unlike
			// StackEvent's StackId), so it's stamped on from parentCtx here
			// rather than threaded through FetchCfnResources' own signature.
			for i := range result.Resources {
				result.Resources[i].Fields["stack_arn"] = parentCtx["stack_arn"]
			}
			return result, nil
		}),
		Findings: []catalog.FindingDef{
			{Code: CodeCfnResourceFailed, Phrase: "<failure status, lowercased>", Severity: domain.SevBroken, Source: "wave1", Detail: "CloudFormation could not create, update or delete this resource, so the stack no longer matches its template and a rollback may have left the resource behind. Read the status reason, fix the underlying cause, then retry the stack operation or import the resource back.", States: cfnResourceFailed, Class: catalog.LifecycleFailedLive},
			{Code: CodeCfnResourceRollback, Phrase: "<rollback status, lowercased>", Severity: domain.SevBroken, Source: "wave1", Detail: "The resource was returned to its previous configuration after a stack operation failed, so the change the template asked for is not deployed. Read the stack events for the failure that started the rollback.", States: cfnResourceRollback, Class: catalog.LifecycleFailedLive},
			{Code: CodeCfnResourceInProgress, Phrase: "<in-progress status, lowercased>", Severity: domain.SevWarn, Source: "wave1", Detail: "The resource is mid-operation, so its live configuration matches neither the old template nor the new one yet. Wait for it to settle before reading its attributes or starting another stack change.", States: cfnResourceInProgress, Class: catalog.LifecycleTransitional},
			{Code: CodeCfnResourceDeleting, Phrase: "delete in progress", Severity: domain.SevWarn, Source: "wave1", Detail: "CloudFormation is deleting this resource; once it finishes, the resource and its data are gone unless a retain policy keeps them. Do not start another change on the stack until it settles.", States: stateValues(cfntypes.ResourceStatusDeleteInProgress), Class: catalog.LifecycleTearingDown},
			{Code: CodeCfnResourceDeleted, Phrase: "deleted", Severity: domain.SevDim, Source: "wave1", States: stateValues(cfntypes.ResourceStatusDeleteComplete), Class: catalog.LifecycleEnded},
			unrecognisedStateDef(CodeCfnResourceUnrecognised, "<status>", "wave1", "CloudFormation reports a resource status a9s does not recognise, so a9s cannot tell whether the resource is deployed as the template describes. Read the stack events for it before acting on the stack."),
		},
	},
}
