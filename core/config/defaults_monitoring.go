// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package config

func monitoringDefaultViews() map[string]ViewDef {
	return map[string]ViewDef{
		"alarm": {
			Detail: []DetailField{
				{Path: "AlarmName"}, {Path: "AlarmArn"}, {Path: "StateValue"}, {Path: "StateReason"},
				{Path: "StateUpdatedTimestamp"}, {Path: "StateTransitionedTimestamp"},
				{Path: "MetricName"}, {Path: "Namespace"}, {Path: "Statistic"}, {Path: "ExtendedStatistic"}, {Path: "Period"},
				{Path: "EvaluationPeriods"}, {Path: "DatapointsToAlarm"}, {Path: "Threshold"},
				{Path: "ComparisonOperator"}, {Path: "TreatMissingData"}, {Path: "Dimensions"}, {Path: "Metrics"},
				{Path: "AlarmDescription"}, {Path: "AlarmActions"}, {Path: "OKActions"},
				{Path: "InsufficientDataActions"}, {Path: "ActionsEnabled"},
			},
		},
		"logs": {
			Detail: []DetailField{
				{Path: "LogGroupName"}, {Path: "LogGroupArn"}, {Path: "LogGroupClass"},
				{Key: "stored_bytes", Label: "StoredBytes"}, {Key: "retention", Label: "Retention"}, {Path: "MetricFilterCount"},
				{Path: "DeletionProtectionEnabled"}, {Key: "creation_time", Label: "CreationTime"},
				{Path: "KmsKeyId"}, {Path: "DataProtectionStatus"},
			},
		},
		"trail": {
			Detail: []DetailField{
				{Path: "Name"}, {Path: "TrailARN"}, {Path: "S3BucketName"}, {Path: "HomeRegion"},
				{Path: "IsMultiRegionTrail"}, {Path: "IsOrganizationTrail"},
				{Path: "LogFileValidationEnabled"}, {Path: "IncludeGlobalServiceEvents"},
				{Path: "KmsKeyId"}, {Path: "CloudWatchLogsLogGroupArn"},
				{Path: "CloudWatchLogsRoleArn"}, {Path: "SnsTopicARN"},
				{Key: "is_logging", Label: "Logging"},
				{Key: "latest_delivery_time", Label: "Latest Delivery"},
				{Key: "latest_delivery_error", Label: "Latest Delivery Error"},
				{Path: "EventSelectors"}, {Path: "AdvancedEventSelectors"},
			},
		},
		"alarm_history": {
			Detail: []DetailField{
				{Path: "Timestamp"}, {Path: "HistoryItemType"}, {Path: "HistorySummary"},
				{Path: "HistoryData"}, {Path: "AlarmName"}, {Path: "AlarmType"},
			},
		},
		"log_streams": {
			Detail: []DetailField{
				{Path: "LogStreamName"}, {Path: "Arn"}, {Path: "CreationTime"},
				{Key: "first_event", Label: "FirstEventTimestamp"}, {Key: "last_event", Label: "LastEventTimestamp"},
				{Path: "LastIngestionTime"}, {Path: "UploadSequenceToken"},
			},
		},
		"log_events": {
			Detail: []DetailField{
				{Key: "timestamp", Label: "Timestamp"}, {Path: "Message"}, {Key: "ingestion_time", Label: "IngestionTime"},
				{Key: "event_id", Label: "Event ID"},
			},
		},
		"ct-events": {
			Detail: []DetailField{
				{Path: "EventId"}, {Path: "EventName"}, {Path: "EventTime"}, {Path: "EventSource"},
				{Path: "Username"}, {Path: "ReadOnly"}, {Path: "AccessKeyId"},
				{Path: "Resources"}, {Path: "CloudTrailEvent"},
			},
		},
	}
}
