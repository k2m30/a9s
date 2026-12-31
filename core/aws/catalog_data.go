// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"net/url"
	"reflect"
	"strings"

	athenatypes "github.com/aws/aws-sdk-go-v2/service/athena/types"
	mwaatypes "github.com/aws/aws-sdk-go-v2/service/mwaa/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/consolelink"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"

	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// colorGlue prefers colorFromAnyFinding so real fetched resources (Findings
// populated by EnrichGlueJobStatus, Source: "wave2") color from their own
// Finding; glue jobs carry no other structural signal at fetch time, so
// there is no raw-field fallback to keep.
func colorGlue(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

var dataTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:          "Glue Jobs",
		ShortName:     "glue",
		RowTypes:      []reflect.Type{reflect.TypeFor[gluetypes.Job]()},
		Aliases:       []string{"glue", "glue-jobs"},
		Category:      "DATA & ANALYTICS",
		CloudTrailKey: "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "gluestudio/home?region="+region+"#/editor/job/"+url.PathEscape(r.ID))
		},
		FieldKinds: map[string]domain.Kind{
			"last_modified": domain.KindTime,
			"created_on":    domain.KindTime,
			"num_workers":   domain.KindCount,
		},
		Columns: []domain.Column{
			{Key: "job_name", Title: "Job Name", Width: 32},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "last_run", Title: "Last Run", Width: 14},
			{Key: "glue_version", Title: "Version", Width: 10},
			{Key: "worker_type", Title: "Worker Type", Width: 14},
			{Key: "num_workers", Title: "Workers", Width: 9},
			{Key: "last_modified", Title: "Last Modified", Width: 22},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "glue_runs",
			Key:            "enter",
			ContextKeys:    map[string]string{"job_name": "ID"},
			DisplayNameKey: "job_name",
		}},
		Kind:           glueKind,
		Kinds:          glueKinds,
		Color:          colorGlue,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.Glue} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchGlueJobsPage(ctx, c.Glue, continuationToken)
		}),
		Wave2:     IssueEnricher{Priority: 10, Signals: glueSignals},
		FieldKeys: []string{"job_name", "glue_version", "worker_type", "num_workers", "last_modified", "command", "created_on", "max_retries", "role"},
		Related: []domain.RelatedDef{
			{TargetType: "role", DisplayName: "IAM Roles", Checker: checkGlueRole, Mirror: true},
			{TargetType: "alarm", DisplayName: "CW Alarms", Checker: checkGlueAlarms, NeedsTargetCache: true, Truncated: true},
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkGlueLogs, NeedsTargetCache: true, Truncated: true},
			{TargetType: "cfn", DisplayName: "CloudFormation Stacks", Checker: checkGlueCFN, Truncated: true},
			{TargetType: "s3", DisplayName: "S3 (script bucket)", Checker: checkGlueS3, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "kms", DisplayName: "KMS Key", Checker: checkGlueKMS},
			{TargetType: "secrets", DisplayName: "Secrets Manager", Checker: checkGlueSecrets, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("glue")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "Role", TargetType: "role"},
		},
		IssueEnricherFieldKeys: signalFields(glueSignals...),
		Findings: append([]catalog.FindingDef{
			{Code: glueLatestRun.failed(), Phrase: "latest run <status>", Severity: domain.SevBroken, Source: "wave2", Detail: "The job's most recent run did not finish, so whatever it feeds has been stale since then. Check the run's error message and CloudWatch logs for the cause, then rerun the job."},
			{Code: CodeGlueNoSecurityConfiguration, Phrase: "no security configuration", Severity: domain.SevWarn, Source: "wave1", NotKinds: []string{glueKindRay}, Detail: "This job names no security configuration, so its S3 output and its CloudWatch log stream are not encrypted with a key you control — they get only the storage defaults AWS applies. Create a security configuration with a KMS key and attach it to the job."},
			{Code: glueCodeSecurityConfigEncryptionOff, Phrase: "security configuration leaves encryption off", Severity: domain.SevWarn, Source: "wave2", NotKinds: []string{glueKindRay}, Rows: []catalog.RowDecl{{Label: glueRowJobBookmarks, OnlyKinds: glueBookmarkKinds}}, Detail: "The security configuration this job names turns off encryption for the targets listed below, so those are not encrypted with a key you control. Set each of them to a KMS-backed mode in the security configuration; every job naming it picks the change up."},
			{Code: CodeGlueContinuousLoggingOff, Phrase: "continuous logging off", Severity: domain.SevWarn, Source: "wave1", OnlyKinds: []string{glueKindSparkETL, glueKindSparkStreaming}, Detail: "Continuous logging is off, so driver and executor output only appears after the run ends and is lost entirely when a run is killed, leaving failures with no diagnostics. Add the continuous CloudWatch logging argument to the job's default arguments."},
			{Code: CodeGlueArgumentSecret, Phrase: "credential in job arguments", Severity: domain.SevBroken, Source: "wave1", Detail: "A default argument on this job holds what looks like a credential, and default arguments are readable by anyone who can describe the job and are echoed into run history. Move the value into Secrets Manager, pass its name instead, and rotate the exposed credential."},
		}, glueLatestRun.defs("run")...),
	},
	{
		Name:           "Athena Workgroups",
		ShortName:      "athena",
		RowTypes:       []reflect.Type{reflect.TypeFor[AthenaWorkGroupRow]()},
		HumanizeFields: []string{"state"},
		Aliases:        []string{"athena", "workgroups"},
		Category:       "DATA & ANALYTICS",
		CloudTrailKey:  "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "athena/home?region="+region+"#/workgroups/details/"+url.PathEscape(r.ID))
		},
		FieldKinds: map[string]domain.Kind{
			"cost_cap":             domain.KindBytes,
			"result_config_unread": domain.KindBool,
			"creation_time":        domain.KindTime,
		},
		Columns: []domain.Column{
			{Key: "workgroup_name", Title: "Workgroup", Width: 28},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "cost_cap", Title: "Cost Cap", Width: 12},
			{Key: "description", Title: "Description", Width: 30},
			{Key: "engine_version", Title: "Engine", Width: 28},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[athenatypes.WorkGroupState](),
		NormalStates:   []string{string(athenatypes.WorkGroupStateEnabled)},
		UnknownState:   athenaCodeUnrecognisedState,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.Athena} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchAthenaWorkgroupsPage(ctx, c.Athena, continuationToken)
		}),
		Wave2:     IssueEnricher{Priority: 100, Signals: athenaSignals},
		FieldKeys: []string{"workgroup_name", "state", "description", "engine_version", "result_output_location", "creation_time", "cost_cap", "degraded_finding", "result_config_unread"},
		Related: []domain.RelatedDef{
			{TargetType: "s3", DisplayName: "S3 Buckets (results)", Checker: checkAthenaS3, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "kms", DisplayName: "KMS Keys", Checker: checkAthenaKMS, Truncated: true},
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkAthenaLogs, NeedsTargetCache: true, Truncated: true},
			{TargetType: "role", DisplayName: "IAM Roles", Checker: checkAthenaRole},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("athena")},
		},
		Findings: []catalog.FindingDef{
			{Code: athenaCodeWorkgroupDisabled, Phrase: "disabled", Severity: domain.SevWarn, Source: "wave1", Detail: "Every query submitted to this workgroup is rejected, so whatever schedules work through it is failing rather than running slowly. Re-enable the workgroup if that was not deliberate, or repoint the callers at a workgroup that is accepting queries.", States: []string{string(athenatypes.WorkGroupStateDisabled)}, Class: catalog.LifecyclePaused, SeverityDeviates: true},
			unrecognisedStateDef(athenaCodeUnrecognisedState, "<state>", "wave1", "Athena reports a workgroup state a9s does not recognise, so a9s cannot tell whether the workgroup accepts queries. Check it in the Athena console before relying on it."),
			DetailsDeniedFindingDef("athena", "Reading this workgroup's configuration was denied, so its result location and per-query scan cap are unknown rather than unset. Grant the role you browse with permission to read the workgroup, then refresh."),
			DetailsUnavailableFindingDef("athena"),
			{Code: athenaCodeSettingsNotEnforced, Phrase: "settings can be overridden per query", Severity: domain.SevWarn, Source: "wave2", Detail: "Every query submitted to this workgroup may override the settings it defines, so the result location and encryption configured here are advisory rather than binding. Turn on the workgroup's configuration enforcement so its settings apply to every query."},
			{Code: athenaCodeResultsUnencrypted, Phrase: "result encryption not set", Severity: domain.SevWarn, Source: "wave2", Detail: "The workgroup sets no encryption for query results, so they take whatever default the results bucket applies (S3-managed keys at minimum), a key the workgroup neither chooses nor controls access through. Set an encryption option on the workgroup's result configuration so every result is encrypted the way the workgroup requires."},
		},
	},
	{
		Name:           "Managed Airflow",
		ShortName:      "mwaa",
		RowTypes:       []reflect.Type{reflect.TypeFor[*mwaatypes.Environment]()},
		HumanizeFields: []string{"webserver_access_mode", "endpoint_management", "last_update_status", "Status"},
		Aliases:        []string{"mwaa", "airflow"},
		Category:       "DATA & ANALYTICS",
		CloudTrailKey:  "ResourceName:ID",
		LifecycleKey:   "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "mwaa/home?region="+region+"#environments/"+url.PathEscape(r.ID))
		},
		FieldKinds: map[string]domain.Kind{
			"created_at":  domain.KindTime,
			"max_workers": domain.KindCount,
			"schedulers":  domain.KindCount,
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 32},
			{Key: "status", Title: "Status", Width: 32},
			{Key: "airflow_version", Title: "Airflow", Width: 10},
			{Key: "environment_class", Title: "Class", Width: 14},
			{Key: "max_workers", Title: "Workers", Width: 9},
			{Key: "schedulers", Title: "Schedulers", Width: 10},
			{Key: "webserver_access_mode", Title: "Access", Width: 16},
			{Key: "created_at", Title: "Created", Width: 22},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[mwaatypes.EnvironmentStatus](),
		NormalStates:   []string{string(mwaatypes.EnvironmentStatusAvailable)},
		UnknownState:   mwaaCodeUnrecognised,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.MWAA} }),
		Fetcher:        fetcherWithClients(FetchMWAAEnvironmentsPage),
		FieldKeys: []string{
			"name", "status", "degraded_finding", "airflow_version", "environment_class",
			"min_workers", "max_workers", "schedulers", "min_webservers", "max_webservers",
			"webserver_access_mode", "endpoint_management", "weekly_maintenance_window",
			"webserver_url", "arn", "source_bucket_arn", "dag_s3_path", "kms_key",
			"execution_role_arn", "service_role_arn", "celery_executor_queue",
			"security_group_ids", "subnet_ids",
			"dag_processing_log_group", "scheduler_log_group", "webserver_log_group",
			"worker_log_group", "task_log_group",
			"created_at", "last_update_status", "last_update_error",
		},
		Related: []domain.RelatedDef{
			{TargetType: "alarm", DisplayName: "CW Alarms", Checker: checkMWAAAlarms, NeedsTargetCache: true, Truncated: true},
			{TargetType: "kms", DisplayName: "KMS Key", Checker: checkMWAAKMS},
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkMWAALogs, NeedsTargetCache: true, Truncated: true},
			{TargetType: "role", DisplayName: "IAM Roles", Checker: checkMWAARole},
			{TargetType: "s3", DisplayName: "S3 Buckets", Checker: checkMWAAS3, NeedsTargetCache: true, Truncated: true},
			{TargetType: "sg", DisplayName: "Security Groups", Checker: checkMWAASG, NeedsTargetCache: true, Truncated: true},
			{TargetType: "subnet", DisplayName: "Subnets", Checker: checkMWAASubnet, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("mwaa")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "ExecutionRoleArn", TargetType: "role"},
			{FieldPath: "KmsKey", TargetType: "kms"},
			{FieldPath: "SourceBucketArn", TargetType: "s3"},
		},
		Findings: []catalog.FindingDef{
			{Code: mwaaCodeCreating, Phrase: "creating", Severity: domain.SevWarn, Source: "wave1", Detail: "The environment is still being provisioned, so Airflow is not reachable and nothing it schedules is running yet. Wait for it to become available; provisioning takes tens of minutes and a much longer wait points at the VPC endpoints or the execution role.", States: []string{string(mwaatypes.EnvironmentStatusCreating)}, Class: catalog.LifecycleTransitional},
			{Code: mwaaCodeCreatingSnapshot, Phrase: "creating snapshot", Severity: domain.SevWarn, Source: "wave1", Detail: "The metadata database is being snapshotted before an update, so the environment is briefly read-only and scheduling is paused. Nothing to do; let it finish before starting another change.", States: []string{string(mwaatypes.EnvironmentStatusCreatingSnapshot)}, Class: catalog.LifecycleTransitional},
			{Code: mwaaCodePending, Phrase: "pending: awaiting VPC endpoints", Severity: domain.SevWarn, Source: "wave1", Detail: "Creation is waiting for the VPC endpoints the environment needs, so it will sit here indefinitely until they exist. Create the required interface endpoints in the environment's VPC, or let AWS create them by using a VPC with the right access mode.", States: []string{string(mwaatypes.EnvironmentStatusPending)}, Class: catalog.LifecycleTransitional},
			{Code: mwaaCodeUpdating, Phrase: "updating", Severity: domain.SevWarn, Source: "wave1", Detail: "An update is being applied, so workers and the web server are being replaced and a task can be interrupted and retried. Confirm your pipelines tolerate a retry, and wait for the environment to become available before starting another change.", States: []string{string(mwaatypes.EnvironmentStatusUpdating)}, Class: catalog.LifecycleTransitional},
			{Code: mwaaCodeRollingBack, Phrase: "rolling back: update failed", Severity: domain.SevWarn, Source: "wave1", Detail: "An update failed and the environment is restoring its previous metadata snapshot, so scheduling is stopped until it finishes. Wait for it to come back, then read the logs for what the update tripped on before retrying.", States: []string{string(mwaatypes.EnvironmentStatusRollingBack)}, Class: catalog.LifecycleTransitional},
			{Code: mwaaCodeMaintenance, Phrase: "maintenance in progress", Severity: domain.SevWarn, Source: "wave1", Detail: "AWS is applying scheduled maintenance, so the environment can be briefly unavailable and a task running across the window may be retried. Nothing to fix; move the maintenance window if it keeps landing on your peak.", States: []string{string(mwaatypes.EnvironmentStatusMaintenance)}, Class: catalog.LifecycleTransitional},
			{Code: mwaaCodeCreateFailed, Phrase: "create failed", Severity: domain.SevBroken, Source: "wave1", Detail: "The environment never came up, so no Airflow scheduler, web server or worker exists and every scheduled pipeline behind it has stopped. Read the environment's CloudWatch logs for the failing step, usually the execution role or the VPC endpoints, then delete it and create it again.", States: []string{string(mwaatypes.EnvironmentStatusCreateFailed)}, Class: catalog.LifecycleFailedLive},
			{Code: mwaaCodeUpdateFailed, Phrase: "update failed: rolled back", Severity: domain.SevBroken, Source: "wave1", Detail: "The update did not take and the environment was rolled back, so it is running and serving on its previous configuration while the change you asked for is not applied. Read the logs for what the update tripped on before retrying it.", States: []string{string(mwaatypes.EnvironmentStatusUpdateFailed)}, Class: catalog.LifecycleFailedLive},
			{Code: mwaaCodeUnavailable, Phrase: "unavailable: not stable", Severity: domain.SevBroken, Source: "wave1", Detail: "The environment failed and did not recover on its own, so it is neither serving nor going to. Open a support case; an environment in this state cannot be repaired from the console and recreating it is the usual outcome.", States: []string{string(mwaatypes.EnvironmentStatusUnavailable)}, Class: catalog.LifecycleFailedLive},
			{Code: mwaaCodeDeleting, Phrase: "deleting — environment teardown", Severity: domain.SevDim, Source: "wave1", States: []string{string(mwaatypes.EnvironmentStatusDeleting)}, Class: catalog.LifecycleTearingDown, SeverityDeviates: true},
			{Code: mwaaCodeDeleted, Phrase: "deleted", Severity: domain.SevDim, Source: "wave1", States: []string{string(mwaatypes.EnvironmentStatusDeleted)}, Class: catalog.LifecycleEnded},
			unrecognisedStateDef(mwaaCodeUnrecognised, "<status>", "wave1", "Amazon MWAA reports an environment status a9s does not recognise, so a9s cannot tell whether Airflow is scheduling. Check the environment in the MWAA console before relying on it."),
			{Code: mwaaCodeLastUpdateFailed, Phrase: "last update failed", Severity: domain.SevWarn, Source: "wave1", Detail: "The last update to this environment failed, so it is still running its previous configuration; the error code and message are listed below. Fix the cause and update again."},
			{Code: mwaaCodeWebserverPublic, Phrase: "webserver public", Severity: domain.SevWarn, Source: "wave1", Detail: "The Airflow web server answers from the public internet, so its login page is reachable by anyone; the access mode is listed below. Switch the environment to private-only access from your VPC."},
			DetailsDeniedFindingDef("mwaa", "Reading this environment was denied, so its configuration and health are unjudged rather than clean. Grant the role you browse with permission to read the environment, then refresh."),
			DetailsUnavailableFindingDef("mwaa"),
		},
	},
}

var dataChildTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:         "Job Runs",
		ShortName:    "glue_runs",
		RowTypes:     []reflect.Type{reflect.TypeFor[gluetypes.JobRun]()},
		LifecycleKey: "job_run_state",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			job := r.Fields["job_name"]
			if job == "" {
				return ""
			}
			return consolelink.Regional(region, "gluestudio/home?region="+region+"#/editor/job/"+url.PathEscape(job))
		},
		FieldKinds: map[string]domain.Kind{
			"started_on":     domain.KindTime,
			"execution_time": domain.KindDuration,
		},
		Columns:      resource.GlueRunColumns(),
		CopyField:    "error_message",
		Color:        colorAnyFindingOrHealthy,
		StateEnum:    enumValues[gluetypes.JobRunState](),
		NormalStates: []string{string(gluetypes.JobRunStateSucceeded)},
		UnknownState: CodeGlueRunUnrecognised,
		FieldKeys: []string{
			"run_id_short", "job_run_state", "started_on",
			"execution_time", "error_message", "dpu_hours",
			"run_id", "job_name",
		},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchGlueJobRuns(ctx, c.Glue, parentCtx["job_name"], continuationToken)
		}),
		Findings: []catalog.FindingDef{
			{Code: CodeGlueRunFailed, Phrase: "failed", Severity: domain.SevBroken, Source: "wave1", Detail: "The job run stopped with an error, so the data it was meant to produce for this window is missing and anything downstream is reading stale partitions. Read the run's error message and the driver logs, fix the cause, then rerun the job for the same window.", States: []string{string(gluetypes.JobRunStateFailed)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeGlueRunTimeout, Phrase: "timeout", Severity: domain.SevBroken, Source: "wave1", Detail: "The run hit the job's timeout and was killed part-way, which usually leaves a partial write behind. Check the output location for incomplete data, then either raise the timeout or split the workload before rerunning.", States: []string{string(gluetypes.JobRunStateTimeout)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeGlueRunError, Phrase: "error", Severity: domain.SevBroken, Source: "wave1", Detail: "The run ended in an error state, so its output for this window cannot be trusted. Open the run's error string and its CloudWatch logs to see whether the fault was in the script, the data, or the connection to a source.", States: []string{string(gluetypes.JobRunStateError)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeGlueRunExpired, Phrase: "expired", Severity: domain.SevBroken, Source: "wave1", Detail: "The run ended as expired rather than finishing or failing outright. For a streaming job this is routine maintenance, where Glue retires a run and starts a successor from its checkpoints; for anything else it means the run was ended before it completed. Read the run's state detail before treating the window as lost work.", States: []string{string(gluetypes.JobRunStateExpired)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeGlueRunRunning, Phrase: "running", Severity: domain.SevWarn, Source: "wave1", Detail: "The job is running now, so its output is being written and downstream readers may see a partial dataset. Wait for it to succeed before treating this window's data as complete.", States: []string{string(gluetypes.JobRunStateRunning)}, Class: catalog.LifecycleTransitional},
			{Code: CodeGlueRunStarting, Phrase: "starting", Severity: domain.SevWarn, Source: "wave1", Detail: "Glue is allocating workers for this run; the script has not begun processing yet. A long stay here means capacity is not available for the worker type the job asks for.", States: []string{string(gluetypes.JobRunStateStarting)}, Class: catalog.LifecycleTransitional},
			{Code: CodeGlueRunStopping, Phrase: "stopping", Severity: domain.SevWarn, Source: "wave1", Detail: "The run is being cancelled, so it will not finish this window and whatever it had already written stays behind. Clean up the partial output before rerunning.", States: []string{string(gluetypes.JobRunStateStopping)}, Class: catalog.LifecycleTransitional},
			{Code: CodeGlueRunWaiting, Phrase: "waiting", Severity: domain.SevWarn, Source: "wave1", Detail: "The run is queued and consuming no workers yet, held back by the job's own concurrency limit, an account quota, or capacity for the worker type it asks for. Read the run's state detail for which of those it is, and raise the job's concurrency only if that is the one named.", States: []string{string(gluetypes.JobRunStateWaiting)}, Class: catalog.LifecycleTransitional},
			{Code: CodeGlueRunStopped, Phrase: "stopped (cancelled)", Severity: domain.SevDim, Source: "wave1", States: []string{string(gluetypes.JobRunStateStopped)}, Class: catalog.LifecyclePaused},
			unrecognisedStateDef(CodeGlueRunUnrecognised, "<state>", "wave1", "Glue reports a job-run state a9s does not recognise, so a9s cannot tell whether the run is still going, finished or failed. Open the run in the Glue console before relying on the data it writes."),
		},
	},
	{
		Name:      "S3 Objects",
		ShortName: "s3_objects",
		RowTypes:  []reflect.Type{reflect.TypeFor[s3types.Object](), reflect.TypeFor[s3types.CommonPrefix]()},
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			bucket := r.Fields["bucket"]
			key := r.Fields["key"]
			if bucket == "" || key == "" {
				return ""
			}
			return consolelink.Global(region, "s3/object/"+url.PathEscape(bucket)+"?prefix="+url.QueryEscape(key))
		},
		FieldKinds: map[string]domain.Kind{
			"size":          domain.KindBytes,
			"last_modified": domain.KindTime,
		},
		Columns:   resource.S3ObjectColumns(),
		FieldKeys: []string{"key", "size", "last_modified", "storage_class", "kind", "bucket"},
		Children: []domain.ChildViewDef{{
			ChildType:      "s3_objects",
			Key:            "enter",
			ContextKeys:    map[string]string{"bucket": "@parent.bucket", "prefix": "ID"},
			DisplayNameKey: "bucket",
			DrillCondition: func(r domain.Resource) bool { return r.Fields["kind"] == "folder" },
		}},
		// RelatedContextFromIDs extracts the bucket name from related IDs encoded as
		// "bucket|key". Used when navigating to s3_objects from the related panel
		// (e.g., from a CloudTrail event detail view).
		RelatedContextFromIDs: func(relatedIDs []string) map[string]string {
			for _, id := range relatedIDs {
				parts := strings.SplitN(id, "|", 2)
				if len(parts) != 2 || parts[0] == "" {
					continue
				}
				bucket := parts[0]
				key := parts[1]
				// Derive the prefix (folder path) from the key so the child view
				// lands on the folder containing the object, not the bucket root.
				// Example: key="prod/config.json" → prefix="prod/"
				// Example: key="landing/2026/04/07/x.parquet" → prefix="landing/2026/04/07/"
				// Example: key="build-4821.tar.gz" → prefix=""
				prefix := ""
				if idx := strings.LastIndex(key, "/"); idx >= 0 {
					prefix = key[:idx+1]
				}
				return map[string]string{"bucket": bucket, "prefix": prefix}
			}
			return map[string]string{"bucket": "", "prefix": ""}
		},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchS3Objects(ctx, s3PerBucket{c}, parentCtx["bucket"], parentCtx["prefix"], continuationToken)
		}),
	},
}
