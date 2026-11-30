// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package resource

import "github.com/k2m30/a9s/v3/core/domain"

// S3ObjectColumns returns the column definitions used when browsing inside
// an S3 bucket (objects/prefixes), as opposed to the bucket list columns.
func S3ObjectColumns() []Column {
	return []Column{
		{Key: "key", Title: "Key", Width: 36},
		{Key: "size", Title: "Size", Width: 12, Kind: domain.KindBytes},
		{Key: "storage_class", Title: "Storage Class", Width: 16},
		{Key: "last_modified", Title: "Last Modified", Width: 22, Kind: domain.KindTime},
	}
}

// R53RecordColumns returns the column definitions used when browsing DNS records
// inside a Route53 hosted zone.
func R53RecordColumns() []Column {
	return []Column{
		{Key: "name", Title: "Name", Width: 40},
		{Key: "type", Title: "Type", Width: 8},
		{Key: "ttl", Title: "TTL", Width: 8},
		{Key: "values", Title: "Values", Width: 50},
	}
}

// LogStreamColumns returns the column definitions for log streams within a
// CloudWatch Log Group.
func LogStreamColumns() []Column {
	return []Column{
		{Key: "stream_name", Title: "Stream Name", Width: 48},
		{Key: "last_event", Title: "Last Event", Width: 22, Kind: domain.KindTime},
		{Key: "first_event", Title: "First Event", Width: 22, Kind: domain.KindTime},
	}
}

// LogEventColumns returns the column definitions for log events within a
// CloudWatch Log Stream.
func LogEventColumns() []Column {
	return []Column{
		{Key: "timestamp", Title: "Timestamp", Width: 22, Kind: domain.KindTime},
		{Key: "message", Title: "Message", Width: 120},
	}
}

// TargetHealthColumns returns the column definitions for target health entries
// within an ELBv2 Target Group.
func TargetHealthColumns() []Column {
	return []Column{
		{Key: "target_id", Title: "Target ID", Width: 24},
		{Key: "port", Title: "Port", Width: 8},
		{Key: "az", Title: "AZ", Width: 14},
		{Key: "health", Title: "Health", Width: 14},
		{Key: "reason_human", Title: "Reason", Width: 28},
		{Key: "description", Title: "Description", Width: 36},
	}
}

// LambdaInvocationColumns returns the column definitions for Lambda invocations
// within a Lambda function's log group.
func LambdaInvocationColumns() []Column {
	return []Column{
		{Key: "timestamp", Title: "Timestamp", Width: 22, Kind: domain.KindTime},
		{Key: "request_id", Title: "Request ID", Width: 38},
		{Key: "status", Title: "Status", Width: 10},
		{Key: "duration_ms", Title: "Duration", Width: 14, Kind: domain.KindDuration},
		{Key: "memory_used", Title: "Memory", Width: 16, Kind: domain.KindBytes},
		{Key: "cold_start", Title: "Cold Start", Width: 12},
	}
}

// LambdaInvocationLogColumns returns the column definitions for individual log
// lines within a Lambda invocation.
func LambdaInvocationLogColumns() []Column {
	return []Column{
		{Key: "timestamp", Title: "Timestamp", Width: 22, Kind: domain.KindTime},
		{Key: "message", Title: "Message", Width: 120},
	}
}

// EcsSvcEventColumns returns the column definitions for ECS service events.
func EcsSvcEventColumns() []Column {
	return []Column{
		{Key: "timestamp", Title: "Timestamp", Width: 22, Kind: domain.KindTime},
		{Key: "message", Title: "Message", Width: 120},
	}
}

// EcsSvcTaskColumns returns the column definitions for ECS service tasks.
func EcsSvcTaskColumns() []Column {
	return []Column{
		{Key: "task_id", Title: "Task ID", Width: 14},
		{Key: "status", Title: "Status", Width: 12},
		{Key: "health", Title: "Health", Width: 10},
		{Key: "task_def_short", Title: "Task Definition", Width: 28},
		{Key: "started_at", Title: "Started At", Width: 22, Kind: domain.KindTime},
		{Key: "stopped_reason", Title: "Stopped Reason", Width: 40},
	}
}

// EcsSvcLogColumns returns the column definitions for ECS service container logs.
func EcsSvcLogColumns() []Column {
	return []Column{
		{Key: "timestamp", Title: "Timestamp", Width: 22, Kind: domain.KindTime},
		{Key: "stream_short", Title: "Stream", Width: 20},
		{Key: "message", Title: "Message", Width: 120},
	}
}

// CfnEventColumns returns the column definitions for CloudFormation stack events.
func CfnEventColumns() []Column {
	return []Column{
		{Key: "timestamp", Title: "Timestamp", Width: 22, Kind: domain.KindTime},
		{Key: "logical_resource_id", Title: "Logical ID", Width: 28},
		{Key: "resource_type", Title: "Type", Width: 28},
		{Key: "resource_status", Title: "Status", Width: 24},
		{Key: "resource_status_reason", Title: "Reason", Width: 40},
	}
}

// CfnResourceColumns returns the column definitions for CloudFormation stack resources.
func CfnResourceColumns() []Column {
	return []Column{
		{Key: "logical_resource_id", Title: "Logical ID", Width: 28},
		{Key: "physical_resource_id", Title: "Physical ID", Width: 28},
		{Key: "resource_type", Title: "Type", Width: 28},
		{Key: "resource_status", Title: "Status", Width: 24},
		{Key: "drift_status", Title: "Drift", Width: 12},
		{Key: "last_updated", Title: "Updated", Width: 22, Kind: domain.KindTime},
	}
}

// AsgActivityColumns returns the column definitions for Auto Scaling Group
// scaling activities.
func AsgActivityColumns() []Column {
	return []Column{
		{Key: "start_time", Title: "Start Time", Width: 22, Kind: domain.KindTime},
		{Key: "status_code", Title: "Status", Width: 14},
		{Key: "description", Title: "Description", Width: 50},
		{Key: "cause", Title: "Cause", Width: 40},
	}
}

// AlarmHistoryColumns returns the column definitions for CloudWatch Alarm
// history items.
func AlarmHistoryColumns() []Column {
	return []Column{
		{Key: "timestamp", Title: "Timestamp", Width: 22, Kind: domain.KindTime},
		{Key: "history_item_type", Title: "Type", Width: 18},
		{Key: "history_summary", Title: "Summary", Width: 60},
	}
}

// SFNExecutionColumns returns the column definitions for SFN execution list items.
func SFNExecutionColumns() []Column {
	return []Column{
		{Key: "name", Title: "Name", Width: 36},
		{Key: "status", Title: "Status", Width: 12},
		{Key: "start_date", Title: "Start Date", Width: 22, Kind: domain.KindTime},
		{Key: "stop_date", Title: "Stop Date", Width: 22, Kind: domain.KindTime},
		{Key: "duration", Title: "Duration", Width: 12, Kind: domain.KindDuration},
	}
}

// SFNExecutionHistoryColumns returns the column definitions for SFN execution
// history events.
func SFNExecutionHistoryColumns() []Column {
	return []Column{
		{Key: "timestamp", Title: "Timestamp", Width: 22, Kind: domain.KindTime},
		{Key: "event_type_short", Title: "Event Type", Width: 24},
		{Key: "status", Title: "Status", Width: 12},
		{Key: "state_name", Title: "State", Width: 24},
		{Key: "event_detail", Title: "Detail", Width: 40},
	}
}

// ELBListenerColumns returns the column definitions for ELB listeners.
func ELBListenerColumns() []Column {
	return []Column{
		{Key: "port", Title: "Port", Width: 8},
		{Key: "protocol", Title: "Protocol", Width: 10},
		{Key: "default_action_type", Title: "Action", Width: 16},
		{Key: "default_action_target", Title: "Target", Width: 32},
		{Key: "ssl_policy", Title: "SSL Policy", Width: 24},
		{Key: "certificate_short", Title: "Certificate", Width: 32},
	}
}

// CBBuildColumns returns the column definitions for CodeBuild builds within
// a CodeBuild project.
func CBBuildColumns() []Column {
	return []Column{
		{Key: "build_number", Title: "Build #", Width: 10},
		{Key: "build_status", Title: "Status", Width: 14},
		{Key: "start_time", Title: "Start Time", Width: 22, Kind: domain.KindTime},
		{Key: "duration", Title: "Duration", Width: 12, Kind: domain.KindDuration},
		{Key: "source_version_short", Title: "Source Version", Width: 14},
		{Key: "initiator", Title: "Initiator", Width: 24},
	}
}

// CBBuildLogColumns returns the column definitions for CodeBuild build log
// events within a build.
func CBBuildLogColumns() []Column {
	return []Column{
		{Key: "timestamp", Title: "Timestamp", Width: 22, Kind: domain.KindTime},
		{Key: "message", Title: "Message", Width: 120},
	}
}

// PipelineStageColumns returns the column definitions for pipeline stage-action
// pairs within a CodePipeline pipeline's current state.
func PipelineStageColumns() []Column {
	return []Column{
		{Key: "stage_name", Title: "Stage", Width: 20},
		{Key: "stage_status", Title: "Stage Status", Width: 14},
		{Key: "action_name", Title: "Action", Width: 24},
		{Key: "action_status", Title: "Action Status", Width: 14},
		{Key: "last_change_time", Title: "Last Changed", Width: 22, Kind: domain.KindTime},
		{Key: "external_url", Title: "External URL", Width: 40},
	}
}

// ECRImageColumns returns the column definitions for ECR images within
// a repository.
func ECRImageColumns() []Column {
	return []Column{
		{Key: "image_tags", Title: "Tag(s)", Width: 24},
		{Key: "digest_short", Title: "Digest", Width: 16},
		{Key: "pushed_at", Title: "Pushed At", Width: 22, Kind: domain.KindTime},
		{Key: "image_size", Title: "Size", Width: 12, Kind: domain.KindBytes},
		{Key: "scan_status", Title: "Scan Status", Width: 14},
		{Key: "finding_counts", Title: "Findings", Width: 20},
	}
}

// RolePolicyColumns returns the column definitions for IAM role policies
// (both managed and inline).
func RolePolicyColumns() []Column {
	return []Column{
		{Key: "policy_name", Title: "Policy Name", Width: 40},
		{Key: "policy_arn", Title: "Policy ARN", Width: 56},
		{Key: "policy_type", Title: "Type", Width: 10},
	}
}

// IAMGroupMemberColumns returns the column definitions for IAM group members.
func IAMGroupMemberColumns() []Column {
	return []Column{
		{Key: "user_name", Title: "User Name", Width: 28},
		{Key: "user_id", Title: "User ID", Width: 24},
		{Key: "create_date", Title: "Created", Width: 22, Kind: domain.KindTime},
		{Key: "password_last_used", Title: "Password Last Used", Width: 22, Kind: domain.KindTime},
	}
}

// DbiEventColumns returns the column definitions for RDS DB instance events.
func DbiEventColumns() []Column {
	return []Column{
		{Key: "timestamp", Title: "Timestamp", Width: 22, Kind: domain.KindTime},
		{Key: "event_categories", Title: "Category", Width: 18},
		{Key: "message", Title: "Message", Width: 60},
	}
}

// SnsSubscriptionColumns returns the column definitions for SNS topic
// subscriptions (child of SNS Topics).
func SnsSubscriptionColumns() []Column {
	return []Column{
		{Key: "protocol", Title: "Protocol", Width: 10},
		{Key: "endpoint", Title: "Endpoint", Width: 48},
		{Key: "confirmation_status", Title: "Status", Width: 18},
		{Key: "owner", Title: "Owner", Width: 14},
	}
}

// EbRuleTargetColumns returns the column definitions for EventBridge rule targets.
func EbRuleTargetColumns() []Column {
	return []Column{
		{Key: "target_id", Title: "Target ID", Width: 20},
		{Key: "target_arn", Title: "Target ARN", Width: 48},
		{Key: "resource_type_name", Title: "Resource", Width: 28},
		{Key: "input_summary", Title: "Input", Width: 36},
	}
}

// GlueRunColumns returns the column definitions for Glue Job Runs.
func GlueRunColumns() []Column {
	return []Column{
		{Key: "run_id_short", Title: "Run ID", Width: 12},
		{Key: "job_run_state", Title: "State", Width: 12},
		{Key: "started_on", Title: "Started", Width: 22, Kind: domain.KindTime},
		{Key: "execution_time", Title: "Execution Time", Width: 14, Kind: domain.KindDuration},
		{Key: "error_message", Title: "Error Message", Width: 44},
		{Key: "dpu_hours", Title: "DPU Hours", Width: 10},
	}
}

// ELBListenerRuleColumns returns the column definitions for ELB listener rules.
func ELBListenerRuleColumns() []Column {
	return []Column{
		{Key: "priority", Title: "Priority", Width: 10},
		{Key: "conditions_summary", Title: "Conditions", Width: 36},
		{Key: "action_type", Title: "Action", Width: 16},
		{Key: "action_target", Title: "Target", Width: 32},
	}
}
