// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"strings"

	ebtypes "github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk/types"
	eventbridgetypes "github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	kafkatypes "github.com/aws/aws-sdk-go-v2/service/kafka/types"
	kinesistypes "github.com/aws/aws-sdk-go-v2/service/kinesis/types"
	sesv2types "github.com/aws/aws-sdk-go-v2/service/sesv2/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/consolelink"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"

	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
)

// messagingChildTypes is the declarative child-type catalog for the MESSAGING
// category, appended to allChildTypes() in install.go alongside the other
// per-category child slices.
var messagingChildTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:      "EB Rule Targets",
		ShortName: "eb_rule_targets",
		RowTypes:  []reflect.Type{reflect.TypeFor[eventbridgetypes.Target]()},
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			rule := r.Fields["rule_name"]
			if rule == "" {
				return ""
			}
			bus := r.Fields["event_bus"]
			if bus == "" {
				bus = "default"
			}
			return consolelink.Regional(region, "events/home?region="+region+"#/eventbus/"+url.PathEscape(bus)+"/rules/"+url.PathEscape(rule))
		},
		Columns:   resource.EbRuleTargetColumns(),
		CopyField: "target_arn",
		Color:     colorAnyFindingOrHealthy,
		FieldKeys: []string{"target_id", "target_arn", "role_arn", "resource_type_name", "input_summary", "rule_name", "event_bus"},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchEventBridgeRuleTargets(ctx, c.EventBridge, parentCtx, continuationToken)
		}),
		Findings: []catalog.FindingDef{
			{Code: CodeEBRuleTargetNoDLQ, Phrase: "no DLQ configured", Severity: domain.SevWarn, Source: "wave1", Detail: "Events this target fails to accept are retried and then dropped with no record, so a downstream outage silently loses them. Attach a dead-letter queue to the target so failed events can be inspected and replayed."},
		},
	},
	{
		Name:         "SFN Executions",
		ShortName:    "sfn_executions",
		RowTypes:     []reflect.Type{reflect.TypeFor[sfntypes.ExecutionListItem]()},
		LifecycleKey: "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			arn := r.Fields["execution_arn"]
			if arn == "" {
				return ""
			}
			return consolelink.Regional(region, "states/home?region="+region+"#/executions/details/"+arn)
		},
		FieldKinds: map[string]domain.Kind{
			"start_date":   domain.KindTime,
			"stop_date":    domain.KindTime,
			"duration":     domain.KindDuration,
			"redrive_date": domain.KindTime,
		},
		Columns:       resource.SFNExecutionColumns(),
		CopyField:     "execution_arn",
		Color:         colorAnyFindingOrHealthy,
		StateEnum:     enumValues[sfntypes.ExecutionStatus](),
		NormalStates:  []string{string(sfntypes.ExecutionStatusSucceeded)},
		UnknownState:  CodeSFNExecutionUnrecognised,
		StateRequired: true,
		FieldKeys: []string{
			"execution_arn", "name", "status", "start_date", "stop_date",
			"duration", "state_machine_arn", "state_machine_alias_arn",
			"state_machine_version_arn", "map_run_arn", "item_count",
			"redrive_count", "redrive_date",
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "sfn_execution_history",
			Key:            "enter",
			ContextKeys:    map[string]string{"execution_arn": "execution_arn", "execution_name": "Name"},
			DisplayNameKey: "execution_name",
		}},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchSFNExecutions(ctx, c.SFN, parentCtx, continuationToken)
		}),
		ComputedDetailPaths: []string{"Error", "Cause", "Input", "Output", "RedriveStatus"},
		DetailEnrich:        enrichSfnExecution,
		Findings: []catalog.FindingDef{
			{Code: CodeSFNExecutionFailed, Phrase: "failed", Severity: domain.SevBroken, Source: "wave1", Detail: "The execution ended in a failure, so the workflow it represents did not complete and any compensating steps after the failing state never ran. Open the execution history for the state that threw, and its error and cause fields.", States: []string{string(sfntypes.ExecutionStatusFailed)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeSFNExecutionTimedOut, Phrase: "timed out", Severity: domain.SevBroken, Source: "wave1", Detail: "The execution exceeded its timeout and was ended part-way, leaving the workflow in whatever partial state it had reached. Find the state that hung — usually a task waiting on a service with no timeout of its own — and check whether the work it started needs undoing.", States: []string{string(sfntypes.ExecutionStatusTimedOut)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeSFNExecutionAborted, Phrase: "aborted", Severity: domain.SevDim, Source: "wave1", States: []string{string(sfntypes.ExecutionStatusAborted)}, Class: catalog.LifecyclePaused},
			{Code: CodeSFNExecutionRunning, Phrase: "running", Severity: domain.SevWarn, Source: "wave1", Detail: "The execution is still running, so the workflow has not reached its end and the work its later states do has not happened yet. Follow the execution history for the state it is in now.", States: []string{string(sfntypes.ExecutionStatusRunning)}, Class: catalog.LifecycleTransitional},
			{Code: CodeSFNExecutionPendingRedrive, Phrase: "pending redrive", Severity: domain.SevWarn, Source: "wave1", Detail: "A redrive of this execution was requested and has not started yet, so the states that failed before have not been run again. Wait for it to start running, then follow its history from the state it resumes at.", States: []string{string(sfntypes.ExecutionStatusPendingRedrive)}, Class: catalog.LifecycleTransitional},
			unrecognisedStateDef(CodeSFNExecutionUnrecognised, "<status>", "wave1", "Step Functions reports an execution status a9s does not recognise, so a9s cannot tell whether the workflow is running, finished or failed. Open the execution in the Step Functions console before relying on its result."),
		},
	},
	{
		Name:         "SFN Execution History",
		ShortName:    "sfn_execution_history",
		RowTypes:     []reflect.Type{reflect.TypeFor[sfntypes.HistoryEvent]()},
		LifecycleKey: "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			arn := r.Fields["execution_arn"]
			if arn == "" {
				return ""
			}
			return consolelink.Regional(region, "states/home?region="+region+"#/executions/details/"+arn)
		},
		FieldKinds: map[string]domain.Kind{
			"timestamp": domain.KindTime,
		},
		Columns:       resource.SFNExecutionHistoryColumns(),
		CopyField:     "event_detail",
		Color:         colorAnyFindingOrHealthy,
		StateEnum:     enumValues[sfntypes.HistoryEventType](),
		NormalStates:  sfnHistoryNormalEvents,
		UnknownState:  CodeSFNHistoryEventUnrecognised,
		StateRequired: true,
		FieldKeys: []string{
			"timestamp", "event_type", "event_type_short",
			"state_name", "event_detail", "event_id", "previous_event_id", "execution_arn",
			"status",
		},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchSFNExecutionHistory(ctx, c.SFN, parentCtx, continuationToken)
		}),
		Findings: []catalog.FindingDef{
			{Code: CodeSFNHistoryEventFailed, Phrase: "<failed event type>", Severity: domain.SevBroken, Source: "wave1", Detail: "This step of the workflow failed, and unless a catcher handled it everything after it was skipped. The event's error and cause fields name the service call that failed and what it returned.", States: sfnHistoryFailedEvents, Class: catalog.LifecycleFailedLive},
			{Code: CodeSFNHistoryEventAborted, Phrase: "<aborted event type>", Severity: domain.SevDim, Source: "wave1", States: sfnHistoryAbortedEvents, Class: catalog.LifecyclePaused},
			unrecognisedStateDef(CodeSFNHistoryEventUnrecognised, "<event type>", "wave1", "Step Functions reports a history event type a9s does not recognise, so a9s cannot tell whether this step succeeded or failed. Read the event's detail before relying on it."),
		},
	},
	{
		Name:         "SNS Subscriptions",
		ShortName:    "sns_subscriptions",
		RowTypes:     []reflect.Type{reflect.TypeFor[snstypes.Subscription]()},
		LifecycleKey: "confirmation_status",
		ConsoleURL:   snsSubscriptionConsoleURL,
		Columns:      resource.SnsSubscriptionColumns(),
		CopyField:    "endpoint",
		Color:        colorAnyFindingOrHealthy,
		FieldKinds:   map[string]domain.Kind{"RawMessageDelivery": domain.KindBool},
		FieldKeys: []string{
			"protocol", "endpoint", "confirmation_status", "owner", "subscription_arn", "topic_arn",
		},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchSNSTopicSubscriptions(ctx, c.SNS, parentCtx["topic_arn"], continuationToken)
		}),
		ComputedDetailPaths: []string{"FilterPolicy", "FilterPolicyScope", "RawMessageDelivery", "RedrivePolicy"},
		DetailEnrich:        enrichSnsSub,
		// Same codes the sns-sub top-level type registers (sns_sub.go) — a
		// subscription is pending/deleted regardless of whether it was
		// listed via ListSubscriptions or ListSubscriptionsByTopic.
		Findings: []catalog.FindingDef{
			{Code: CodeSNSSubPendingConfirmation, Phrase: "endpoint has not confirmed the subscription", Severity: domain.SevWarn, Source: "wave1", Detail: "The subscription exists but the endpoint never confirmed it, so it receives nothing while the topic looks correctly wired. Resend the confirmation and have the endpoint accept it, or delete the subscription if it was a mistake."},
			{Code: CodeSNSSubDeleted, Phrase: "endpoint deleted", Severity: domain.SevDim, Source: "wave1"},
			{Code: CodeSNSSubPlainHTTP, Phrase: "delivers over plain HTTP", Severity: domain.SevWarn, Source: "wave1", Detail: "The subscription delivers over plain HTTP, so every message crosses the network in the clear and anyone on the path can read or alter it before the endpoint sees it. Point the subscription at an HTTPS endpoint."},
		},
	},
}

func colorSQS(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

func colorSNS(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

func colorSFN(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

var messagingTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:      "SQS Queues",
		ShortName: "sqs",
		FieldKinds: map[string]domain.Kind{
			"dlq":                domain.KindBool,
			"approx_messages":    domain.KindCount,
			"approx_not_visible": domain.KindCount,
			"delay_seconds":      domain.KindCount,
		},
		RowTypes:      []reflect.Type{reflect.TypeFor[SQSQueueAttributesRow]()},
		RefToID:       sqsRefToID,
		Aliases:       []string{"sqs", "queues"},
		Category:      "MESSAGING",
		CloudTrailKey: "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			arn := r.Fields["arn"]
			if arn == "" {
				return ""
			}
			return consolelink.Regional(region, "sqs/v3/home?region="+region+"#/queues/"+arn)
		},
		Columns: []domain.Column{
			{Key: "queue_name", Title: "Queue Name", Width: 36},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "approx_messages", Title: "Messages", Width: 10},
			{Key: "approx_not_visible", Title: "In Flight", Width: 10},
			{Key: "dlq", Title: "DLQ", Width: 5},
			{Key: "delay_seconds", Title: "Delay", Width: 8},
			{Key: "queue_url", Title: "Queue URL", Width: 50},
		},
		Color:          colorSQS,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.SQS} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			listAPI, ok := c.SQS.(SQSListQueuesAPI)
			if !ok {
				return resource.FetchResult{}, fmt.Errorf("SQS client does not support ListQueues")
			}
			return FetchSQSQueuesPage(ctx, listAPI, c.SQS, continuationToken)
		}),
		Wave2:                  IssueEnricher{Priority: 100, Signals: sqsSignals, Reads: []string{"sqs", "lambda", "sns-sub", "eb-rule"}},
		FieldKeys:              []string{"queue_name", "queue_url", "arn", "approx_messages", "approx_not_visible", "delay_seconds", "kms_key_id", "degraded_finding", "name"},
		IssueEnricherFieldKeys: signalFields(sqsSignals...),
		Related: []domain.RelatedDef{
			{TargetType: "alarm", DisplayName: "CloudWatch Alarms", Checker: checkSQSAlarm, NeedsTargetCache: true, Truncated: true},
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkSQSLambda, NeedsTargetCache: false, Truncated: true, Mirror: true},
			{TargetType: "sqs", DisplayName: "Dead Letter Queues", Checker: checkSQSSQS, NeedsTargetCache: true, Truncated: true},
			{TargetType: "sns-sub", DisplayName: "SNS Subscriptions", Checker: checkSQSSNSSub, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "sns", DisplayName: "SNS Topics", Checker: checkSQSSNS, NeedsTargetCache: true, Truncated: true},
			{TargetType: "eb-rule", DisplayName: "EventBridge Rules", Checker: checkSQSEbRule, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "kms", DisplayName: "KMS Key", Checker: checkSQSKMS},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("sqs")},
		},
		Findings: []catalog.FindingDef{
			{Code: sqsCodeMissingDLQ, Phrase: "no DLQ configured", Severity: domain.SevWarn, Source: "wave2", Detail: "Messages this queue's consumers keep failing on are retried until they expire and are then thrown away, so a poison message is lost with no record of it. Set a redrive policy pointing at a dead-letter queue."},
			{Code: sqsCodeNoKMS, Phrase: "not encrypted with KMS", Severity: domain.SevWarn, Source: "wave2", Detail: "The queue has neither the AWS-managed queue encryption nor a KMS key, so message bodies are held without server-side encryption. Turn on the managed queue encryption, which costs nothing and needs no key policy, or attach a KMS key when you need to control and audit the key yourself."},
			DetailsDeniedFindingDef("sqs", ""),
			DetailsUnavailableFindingDef("sqs"),
		},
		// GetQueueAttributes returns the Policy attribute only when one is set.
		Policy: &catalog.PolicyDecl{Noun: "queue", Subject: "queue", Public: sqsCodePublicPolicy, Cross: sqsCodeCrossAccountPolicy, PublicSeverity: domain.SevBroken, Source: "wave2"},
	},
	{
		Name:      "SNS Topics",
		ShortName: "sns",
		FieldKinds: map[string]domain.Kind{
			"subs_count": domain.KindCount,
		},
		RowTypes: []reflect.Type{reflect.TypeFor[snstypes.Topic]()},
		// Attributes is the GetTopicAttributes map and lands on TopicEnriched
		// when the detail opens.
		ComputedDetailPaths: []string{"Attributes"},
		RefToID:             snsRefToID,
		Aliases:             []string{"sns", "topics"},
		Category:            "MESSAGING",
		CloudTrailKey:       "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "sns/v3/home?region="+region+"#/topic/"+r.ID)
		},
		Columns: []domain.Column{
			{Key: "display_name", Title: "Topic Name", Width: 40},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "subs_count", Title: "Subs", Width: 6},
			{Key: "topic_arn", Title: "Topic ARN", Width: 60},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "sns_subscriptions",
			Key:            "enter",
			ContextKeys:    map[string]string{"topic_arn": "ID"},
			DisplayNameKey: "display_name",
		}},
		Color:          colorSNS,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.SNS} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			topicsAPI, ok := c.SNS.(SNSListTopicsAPI)
			if !ok {
				return resource.FetchResult{}, fmt.Errorf("SNS client does not support ListTopics")
			}
			return FetchSNSTopicsPage(ctx, topicsAPI, continuationToken)
		}),
		Wave2:                  IssueEnricher{Priority: 100, Signals: snsSignals},
		FieldKeys:              []string{"topic_arn", "display_name"},
		IssueEnricherFieldKeys: signalFields(snsSignals...),
		Related: []domain.RelatedDef{
			{TargetType: "alarm", DisplayName: "CloudWatch Alarms", Checker: checkSNSAlarm, NeedsTargetCache: false, Truncated: true},
			{TargetType: "sns-sub", DisplayName: "Subscriptions", Checker: checkSNSSub, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "kms", DisplayName: "KMS Key", Checker: checkSNSKMS, NeedsTargetCache: false},
			{TargetType: "role", DisplayName: "IAM Role", Checker: checkSNSRole, NeedsTargetCache: false, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("sns")},
		},
		DetailEnrich: enrichSns,
		Findings: []catalog.FindingDef{
			{Code: snsCodeNoSubscribers, Phrase: "topic has no subscribers", Severity: domain.SevWarn, Source: "wave2", Detail: "Nothing is subscribed to this topic, so every message published to it is discarded on arrival. Either subscribe the endpoint that was meant to receive them, or delete the topic and whatever still publishes to it."},
			{Code: snsCodeAllPending, Phrase: "all pending confirmation", Severity: domain.SevWarn, Source: "wave2", Detail: "Every subscription on this topic is still waiting for its endpoint to confirm, so no message is being delivered to anyone. Confirm the subscriptions from their endpoints, or remove the ones that were never wanted."},
			{Code: snsCodeNoKMS, Phrase: "not encrypted with KMS", Severity: domain.SevWarn, Source: "wave2", Detail: "The topic has no key for server-side encryption, so message bodies are not encrypted with a key you control. The storage underneath is encrypted by AWS regardless, so this is about custody rather than about plaintext on a disk. Attach a KMS key when the messages carry data whose key access you need to grant, revoke and audit."},
		},
		Policy: &catalog.PolicyDecl{Noun: "topic", Subject: "topic", Public: snsCodePublicPolicy, Cross: snsCodeCrossAccountPolicy, PublicSeverity: domain.SevBroken, Source: "wave2"},
	},
	{
		Name:          "SNS Subscriptions",
		ShortName:     "sns-sub",
		RowTypes:      []reflect.Type{reflect.TypeFor[snstypes.Subscription]()},
		Aliases:       []string{"sns-sub", "sns-subscriptions", "subscriptions"},
		Category:      "MESSAGING",
		CloudTrailKey: "ResourceName:Fields.subscription_arn",
		ConsoleURL:    snsSubscriptionConsoleURL,
		FieldKinds:    map[string]domain.Kind{"confirmed": domain.KindBool, "RawMessageDelivery": domain.KindBool},
		Columns: []domain.Column{
			{Key: "topic_arn", Title: "Topic ARN", Width: 48},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "protocol", Title: "Protocol", Width: 10},
			{Key: "endpoint", Title: "Endpoint", Width: 48},
			{Key: "confirmed", Title: "Confirmed", Width: 12},
			{Key: "subscription_arn", Title: "Subscription ARN", Width: 60},
		},
		Color:          colorAnyFindingOrHealthy,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.SNS} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			subsAPI, ok := c.SNS.(SNSListSubscriptionsAPI)
			if !ok {
				return resource.FetchResult{}, fmt.Errorf("SNS client does not support ListSubscriptions")
			}
			return FetchSNSSubscriptionsPage(ctx, subsAPI, continuationToken)
		}),
		FieldKeys: []string{"topic_arn", "protocol", "endpoint", "subscription_arn", "confirmed"},
		Related: []domain.RelatedDef{
			{TargetType: "sns", DisplayName: "SNS Topic", Checker: checkSNSSubTopic, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "lambda", DisplayName: "Lambda Function", Checker: checkSNSSubLambda, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "sqs", DisplayName: "SQS Queue", Checker: checkSNSSubSQS, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("sns-sub")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "TopicArn", TargetType: "sns"},
		},
		ComputedDetailPaths: []string{"FilterPolicy", "FilterPolicyScope", "RawMessageDelivery", "RedrivePolicy"},
		DetailEnrich:        enrichSnsSub,
		Findings: []catalog.FindingDef{
			{Code: CodeSNSSubPendingConfirmation, Phrase: "endpoint has not confirmed the subscription", Severity: domain.SevWarn, Source: "wave1", Detail: "The subscription exists but the endpoint never confirmed it, so it receives nothing while the topic looks correctly wired. Resend the confirmation and have the endpoint accept it, or delete the subscription if it was a mistake."},
			{Code: CodeSNSSubDeleted, Phrase: "endpoint deleted", Severity: domain.SevDim, Source: "wave1"},
			{Code: CodeSNSSubPlainHTTP, Phrase: "delivers over plain HTTP", Severity: domain.SevWarn, Source: "wave1", Detail: "The subscription delivers over plain HTTP, so every message crosses the network in the clear and anyone on the path can read or alter it before the endpoint sees it. Point the subscription at an HTTPS endpoint."},
		},
	},
	{
		// Elastic Beanstalk lives in the MESSAGING category (not compute) so the
		// main menu's category grouping stays contiguous.
		Name:      "Elastic Beanstalk",
		ShortName: "eb",
		FieldKinds: map[string]domain.Kind{
			"date_created": domain.KindTime,
			"health":       domain.KindEnum,
		},
		RowTypes:       []reflect.Type{reflect.TypeFor[ebtypes.EnvironmentDescription]()},
		RefToID:        ebRefToID,
		HumanizeFields: []string{"Status"},
		Aliases:        []string{"eb", "beanstalk", "elastic-beanstalk"},
		Category:       "MESSAGING",
		CloudTrailKey:  "ResourceName:ID",
		LifecycleKey:   "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			res, _, _ := localARN(r.Fields["environment_arn"], domain.RefContext{}, "elasticbeanstalk")
			rest, ok := afterPrefix(res, "environment/")
			if !ok {
				return ""
			}
			appEnv := strings.SplitN(rest, "/", 2)
			if len(appEnv) != 2 || appEnv[0] == "" || appEnv[1] == "" {
				return ""
			}
			return consolelink.Regional(region, "elasticbeanstalk/home?region="+region+
				"#/environment/dashboard?applicationName="+url.QueryEscape(appEnv[0])+
				"&environmentName="+url.QueryEscape(appEnv[1]))
		},
		ComputedDetailPaths: []string{"OptionSettings"},
		DetailEnrich:        enrichEB,
		Columns: []domain.Column{
			{Key: "environment_name", Title: "Environment", Width: 28},
			{Key: "application_name", Title: "Application", Width: 24},
			{Key: "status", Title: "Status", Width: 12},
			{Key: "health", Title: "Health", Width: 10},
			{Key: "version_label", Title: "Version", Width: 16},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[ebtypes.EnvironmentStatus](),
		NormalStates:   []string{string(ebtypes.EnvironmentStatusReady)},
		UnknownState:   CodeEBUnrecognisedStatus,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.ElasticBeanstalk} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchEBEnvironmentsPage(ctx, c.ElasticBeanstalk, continuationToken)
		}),
		Wave2:     IssueEnricher{Priority: 100, Signals: ebSignals},
		FieldKeys: []string{"environment_name", "application_name", "status", "health", "version_label", "environment_arn", "date_created", "endpoint_url", "environment_id", "platform_arn", "solution_stack"},
		Related: []domain.RelatedDef{
			{TargetType: "cfn", DisplayName: "CloudFormation Stack", Checker: checkEbCFN, NeedsTargetCache: true, Truncated: true},
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkEbLogs, NeedsTargetCache: true, Truncated: true},
			{TargetType: "asg", DisplayName: "Auto Scaling Groups", Checker: checkEbASG, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ec2", DisplayName: "EC2 Instances", Checker: checkEbEC2, NeedsTargetCache: true, Truncated: true},
			{TargetType: "alarm", DisplayName: "CloudWatch Alarms", Checker: checkEbAlarm, NeedsTargetCache: true, Truncated: true},
			{TargetType: "elb", DisplayName: "Load Balancers", Checker: liveSource("eb", "elb", checkEbELB), NeedsTargetCache: true, Truncated: true},
			{TargetType: "tg", DisplayName: "Target Groups", Checker: liveSource("eb", "tg", checkEbTG), NeedsTargetCache: false, Truncated: true},
			{TargetType: "sg", DisplayName: "Security Groups", Checker: liveSource("eb", "sg", checkEbSG), NeedsTargetCache: true, Truncated: true},
			{TargetType: "role", DisplayName: "IAM Role", Checker: liveSource("eb", "role", checkEbRole), NeedsTargetCache: false, Truncated: true},
			{TargetType: "s3", DisplayName: "S3 Buckets", Checker: checkEbS3, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("eb")},
		},
		Findings: []catalog.FindingDef{
			{Code: CodeEBHealthRed, Phrase: "health: red", Severity: domain.SevBroken, Source: "wave1", Detail: "Elastic Beanstalk reports this environment as failing: instances are not passing checks or requests are erroring, so the application it hosts is degraded or down. Open the environment's health causes and its recent events for the failing instance or deployment.", AppliesIn: []catalog.LifecycleClass{catalog.LifecycleNormal, catalog.LifecycleTransitional}},
			{Code: CodeEBHealthYellow, Phrase: "health: yellow", Severity: domain.SevWarn, Source: "wave1", Detail: "Some requests in this environment are failing, or some instances are unhealthy, so it is serving but not cleanly. Read the health causes to see which instances or which responses are dragging it down before it goes red.", AppliesIn: []catalog.LifecycleClass{catalog.LifecycleNormal, catalog.LifecycleTransitional}},
			{Code: CodeEBHealthGrey, Phrase: "health: grey", Severity: domain.SevWarn, Source: "wave1", Detail: "Beanstalk cannot tell whether this environment is healthy, usually because it is mid-operation or its health agent is not reporting. Wait for an operation to finish; if it stays grey, check the health agent and the instance profile's permissions.", AppliesIn: []catalog.LifecycleClass{catalog.LifecycleNormal}},
			{Code: CodeEBTerminated, Phrase: "terminated", Severity: domain.SevDim, Source: "wave1", States: []string{"Terminated"}, Class: catalog.LifecycleEnded},
			{Code: CodeEBLaunching, Phrase: "launching", Severity: domain.SevWarn, Source: "wave1", Detail: "The environment is still creating its instances and load balancer, so it does not serve yet. Wait for it to reach a health state before deploying an application version onto it.", States: []string{"Launching", "Updating"}, Class: catalog.LifecycleTransitional},
			{Code: CodeEBTerminating, Phrase: "terminating", Severity: domain.SevDim, Source: "wave1", States: []string{"Terminating"}, Class: catalog.LifecycleTearingDown, SeverityDeviates: true},
			{Code: CodeEBTransitional, Phrase: "<status>", Severity: domain.SevWarn, Source: "wave1", Detail: "Elastic Beanstalk is aborting an update or linking this environment to another, and the environment settles on its own once that finishes. Wait for it before deploying another version onto it.", States: []string{"Aborting", "LinkingFrom", "LinkingTo"}, Class: catalog.LifecycleTransitional},
			unrecognisedStateDef(CodeEBUnrecognisedStatus, "<status>", "wave1", "Elastic Beanstalk reports an environment status a9s does not recognise, so a9s cannot tell whether the environment serves its application. Check the environment's events before relying on it."),
			{Code: ebCodeEnvironmentCauses, Phrase: "environment reports health causes", Severity: domain.SevWarn, Source: "wave2", Detail: "The environment is reporting specific health causes rather than a clean bill, so something is wrong even if requests are still being served. Read the causes list; each one names an instance or a deployment step to look at."},
			{Code: ebCodeManagedUpdatesOff, Phrase: "managed platform updates off", Severity: domain.SevWarn, Source: "wave2", Detail: "The environment never takes platform patches on its own, so it stays on whatever version it was launched with until someone updates it by hand. Turn managed platform updates on and pick a weekly maintenance window."},
			{Code: ebCodeEnhancedHealthOff, Phrase: "enhanced health reporting off", Severity: domain.SevWarn, Source: "wave2", Detail: "Health is reported from basic checks only, so the environment cannot tell you which instance or which request is failing, or why. Switch health reporting to enhanced."},
			{Code: ebCodeCWLogsOff, Phrase: "log streaming to CloudWatch off", Severity: domain.SevWarn, Source: "wave2", Detail: "Instance logs stay on the instances and disappear when those instances are replaced, so there is nothing left to read after a failure. Turn on log streaming to CloudWatch Logs."},
		},
	},
	{
		Name:      "EventBridge Rules",
		ShortName: "eb-rule",
		FieldKinds: map[string]domain.Kind{
			"target_count": domain.KindCount,
		},
		RowTypes:       []reflect.Type{reflect.TypeFor[eventbridgetypes.Rule]()},
		HumanizeFields: []string{"state"},
		Aliases:        []string{"eb-rule", "eventbridge"},
		Category:       "MESSAGING",
		RefToID:        ebRuleRefToID,
		CloudTrailKey:  "ResourceName:Fields.name",
		CloudTrailQualifier: catalog.CloudTrailQualifier{
			ParentField: "event_bus",
			EventPaths:  []string{"requestParameters.eventBusName"},
		},
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			bus := r.Fields["event_bus"]
			if bus == "" {
				bus = "default"
			}
			return consolelink.Regional(region, "events/home?region="+region+"#/eventbus/"+url.PathEscape(bus)+"/rules/"+url.PathEscape(r.Fields["name"]))
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Rule Name", Width: 28},
			{Key: "state", Title: "Status", Width: 10},
			{Key: "target_count", Title: "Targets", Width: 8},
			{Key: "event_bus", Title: "Event Bus", Width: 18},
			{Key: "schedule", Title: "Schedule", Width: 24},
			{Key: "description", Title: "Description", Width: 30},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "eb_rule_targets",
			Key:            "enter",
			ContextKeys:    map[string]string{"rule_name": "name", "event_bus": "event_bus"},
			DisplayNameKey: "rule_name",
		}},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[eventbridgetypes.RuleState](),
		NormalStates:   []string{string(eventbridgetypes.RuleStateEnabled), string(eventbridgetypes.RuleStateEnabledWithAllCloudtrailManagementEvents)},
		UnknownState:   CodeEBRuleUnrecognisedState,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.EventBridge} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchEventBridgeRulesPage(ctx, c.EventBridge, continuationToken)
		}),
		Wave2:                  IssueEnricher{Priority: 100, Signals: ebRuleSignals},
		FieldKeys:              []string{"name", "state", "event_bus", "schedule", "description", "event_pattern"},
		IssueEnricherFieldKeys: signalFields(ebRuleSignals...),
		Related: []domain.RelatedDef{
			{TargetType: "role", DisplayName: "IAM Role", Checker: checkEbRuleRole, NeedsTargetCache: false},
			{TargetType: "kinesis", DisplayName: "Kinesis (targets)", Checker: checkEbRuleKinesis, NeedsTargetCache: true, Truncated: true},
			{TargetType: "lambda", DisplayName: "Lambda (targets)", Checker: checkEbRuleLambda, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "logs", DisplayName: "Log Groups (targets)", Checker: checkEbRuleLogs, NeedsTargetCache: true, Truncated: true},
			{TargetType: "sfn", DisplayName: "Step Functions (targets)", Checker: checkEbRuleSFN, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "sns", DisplayName: "SNS (targets)", Checker: checkEbRuleSNS, NeedsTargetCache: true, Truncated: true},
			{TargetType: "sqs", DisplayName: "SQS (targets)", Checker: checkEbRuleSQS, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("eb-rule")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "RoleArn", TargetType: "role"},
		},
		Findings: []catalog.FindingDef{
			{Code: CodeEBRuleDisabled, Phrase: "disabled (rule off)", Severity: domain.SevDim, Source: "wave1", States: []string{string(eventbridgetypes.RuleStateDisabled)}, Class: catalog.LifecyclePaused},
			unrecognisedStateDef(CodeEBRuleUnrecognisedState, "<state>", "wave1", "EventBridge reports a rule state a9s does not recognise, so a9s cannot tell whether the rule still matches events and delivers them. Check the rule in the EventBridge console before relying on it."),
			{Code: ebRuleCodeNoTargets, Phrase: "enabled rule has no targets", Severity: domain.SevBroken, Source: "wave2", Detail: "This rule is enabled and its pattern still matches events, but it has no target to deliver them to, so every match is silently discarded. Attach the target it was created for, or disable the rule.", AppliesIn: []catalog.LifecycleClass{catalog.LifecycleNormal}},
			{Code: ebRuleCodeTargetIssue, Phrase: "target drift or no dead-letter config", Severity: domain.SevWarn, Source: "wave2", Detail: "This rule's targets are not configured the way the rule implies: a disabled rule still carries targets, or a target has no dead-letter queue, so a delivery that fails leaves no trace. Remove the stale targets, or attach a dead-letter queue to the ones that matter."},
		},
	},
	{
		Name:           "Kinesis Streams",
		ShortName:      "kinesis",
		RowTypes:       []reflect.Type{reflect.TypeFor[kinesistypes.StreamSummary]()},
		RefToID:        kinesisRefToID,
		HumanizeFields: []string{"stream_mode", "stream_status", "status"},
		Aliases:        []string{"kinesis", "streams"},
		Category:       "MESSAGING",
		CloudTrailKey:  "ResourceName:ID",
		LifecycleKey:   "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "kinesis/home?region="+region+"#/streams/details/"+url.PathEscape(r.ID)+"/monitoring")
		},
		FieldKinds: map[string]domain.Kind{
			"creation_time": domain.KindTime,
		},
		Columns: []domain.Column{
			{Key: "stream_name", Title: "Stream Name", Width: 36},
			{Key: "status", Title: "Status", Width: 12},
			{Key: "stream_mode", Title: "Mode", Width: 14},
			{Key: "creation_time", Title: "Created", Width: 22},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[kinesistypes.StreamStatus](),
		NormalStates:   []string{string(kinesistypes.StreamStatusActive)},
		UnknownState:   CodeKinesisUnrecognisedStatus,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.Kinesis} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchKinesisStreamsPage(ctx, c.Kinesis, continuationToken)
		}),
		Wave2:     IssueEnricher{Priority: 100, Signals: kinesisSignals},
		FieldKeys: []string{"stream_name", "status", "stream_mode", "creation_time", "stream_arn", "stream_status"},
		Related: []domain.RelatedDef{
			{TargetType: "alarm", DisplayName: "CW Alarms", Checker: checkKinesisAlarms, NeedsTargetCache: true, Truncated: true},
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkKinesisLambda, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "cfn", DisplayName: "CloudFormation", Checker: checkKinesisCFN, Truncated: true},
			{TargetType: "ddb", DisplayName: "DynamoDB Tables", Checker: checkKinesisDDB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "kms", DisplayName: "KMS Key", Checker: checkKinesisKMS},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("kinesis")},
		},
		Findings: []catalog.FindingDef{
			{Code: CodeKinesisCreating, Phrase: "creating", Severity: domain.SevWarn, Source: "wave1", Detail: "The stream is still being created and cannot take records or be read from yet. Wait for it to become active before starting producers and consumers.", States: []string{string(kinesistypes.StreamStatusCreating)}, Class: catalog.LifecycleTransitional},
			{Code: CodeKinesisUpdating, Phrase: "updating", Severity: domain.SevWarn, Source: "wave1", Detail: "A change to the stream is being applied. Only a resharding operation changes the shard list; a retention, encryption or capacity-mode change leaves it alone. Check which operation is running, and refresh shard discovery in any hand-written consumer if it is a reshard.", States: []string{string(kinesistypes.StreamStatusUpdating)}, Class: catalog.LifecycleTransitional},
			{Code: CodeKinesisDeleting, Phrase: "deleting", Severity: domain.SevWarn, Source: "wave1", Detail: "The stream is being removed, so producers start getting errors and any records still in it are lost. If this was not intended, stop the producers before they exhaust their retries, and check whether a replacement stream exists.", States: []string{string(kinesistypes.StreamStatusDeleting)}, Class: catalog.LifecycleTearingDown},
			unrecognisedStateDef(CodeKinesisUnrecognisedStatus, "<status>", "wave1", "Kinesis reports a stream status a9s does not recognise, so a9s cannot tell whether the stream takes and serves records. Check the stream in the Kinesis console before relying on it."),
			{Code: kinesisCodeUnencrypted, Phrase: "not encrypted at rest", Severity: domain.SevWarn, Source: "wave2", Detail: "Records sit unencrypted at rest, so anyone who reaches the backing storage reads whatever the stream carries. Turn on server-side encryption and point the stream at a KMS key."},
			{Code: kinesisCodeMinRetention, Phrase: "24h retention", Severity: domain.SevWarn, Source: "wave2", Detail: "The stream keeps only the default 24 hours of records, so a consumer that falls behind for a day, or an outage longer than one, loses data with no way to replay it. Raise the retention period to cover the longest replay you expect to need."},
		},
	},
	{
		Name:           "MSK Clusters",
		ShortName:      "msk",
		RowTypes:       []reflect.Type{reflect.TypeFor[kafkatypes.Cluster]()},
		RefToID:        mskRefToID,
		HumanizeFields: []string{"cluster_type", "state"},
		Aliases:        []string{"msk", "kafka"},
		Category:       "MESSAGING",
		CloudTrailKey:  "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			arn := r.Fields["cluster_arn"]
			if arn == "" {
				return ""
			}
			return consolelink.Regional(region, "msk/home?region="+region+"#/cluster/"+url.QueryEscape(arn)+"/view?tabId=details")
		},
		Columns: []domain.Column{
			{Key: "cluster_name", Title: "Cluster Name", Width: 28},
			{Key: "cluster_type", Title: "Type", Width: 14},
			{Key: "state", Title: "Status", Width: 14},
			{Key: "version", Title: "Version", Width: 14},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[kafkatypes.ClusterState](),
		NormalStates:   []string{string(kafkatypes.ClusterStateActive)},
		UnknownState:   CodeMSKUnrecognisedState,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.MSK} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchMSKClustersPage(ctx, c.MSK, continuationToken)
		}),
		Wave2:     IssueEnricher{Priority: 100, Signals: mskSignals},
		FieldKeys: []string{"cluster_name", "cluster_type", "state", "version", "cluster_arn"},
		Related: []domain.RelatedDef{
			{TargetType: "alarm", DisplayName: "CW Alarms", Checker: checkMSKAlarms, NeedsTargetCache: true, Truncated: true},
			{TargetType: "sg", DisplayName: "Security Groups", Checker: checkMSKSG, NeedsTargetCache: true, Truncated: true},
			{TargetType: "kms", DisplayName: "KMS Key", Checker: checkMSKKMS},
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkMSKLambda, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "cfn", DisplayName: "CloudFormation", Checker: checkMSKCFN, NeedsTargetCache: true, Truncated: true},
			{TargetType: "subnet", DisplayName: "Subnets", Checker: checkMSKSubnet, NeedsTargetCache: true, Truncated: true},
			{TargetType: "vpc", DisplayName: "VPC", Checker: checkMSKVPC, NeedsTargetCache: true},
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkMSKLogs, NeedsTargetCache: true, Truncated: true},
			{TargetType: "s3", DisplayName: "S3 (broker logs)", Checker: checkMSKS3, NeedsTargetCache: true, Truncated: true},
			{TargetType: "secrets", DisplayName: "Secrets Manager", Checker: checkMSKSecrets, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("msk")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "Provisioned.EncryptionInfo.EncryptionAtRest.DataVolumeKMSKeyId", TargetType: "kms"},
		},
		Findings: []catalog.FindingDef{
			{Code: CodeMSKCreating, Phrase: "creating", Severity: domain.SevWarn, Source: "wave1", Detail: "The cluster's brokers are still being provisioned, so there are no bootstrap endpoints to connect to yet. Wait for it to become active before pointing producers at it.", States: []string{string(kafkatypes.ClusterStateCreating)}, Class: catalog.LifecycleTransitional},
			{Code: CodeMSKUpdating, Phrase: "updating", Severity: domain.SevWarn, Source: "wave1", Detail: "A cluster change is in flight, and what it costs depends on the change. A configuration or version update rolls the brokers and restarts them one at a time; adding brokers or storage does not restart anything by itself. Confirm your topics are replicated widely enough to lose a broker before a rolling change starts.", States: []string{string(kafkatypes.ClusterStateUpdating)}, Class: catalog.LifecycleTransitional},
			{Code: CodeMSKMaintenance, Phrase: "maintenance", Severity: domain.SevWarn, Source: "wave1", Detail: "AWS is performing maintenance on this cluster, rolling brokers as it goes. Clients that retry and topics with a replication factor above one ride this out; single-replica topics see errors.", States: []string{string(kafkatypes.ClusterStateMaintenance)}, Class: catalog.LifecycleTransitional},
			{Code: CodeMSKRebootingBroker, Phrase: "rebooting broker", Severity: domain.SevWarn, Source: "wave1", Detail: "A broker is restarting, so the partitions it leads are moving and clients see brief errors on those partitions. Check that the affected topics have replicas on other brokers.", States: []string{string(kafkatypes.ClusterStateRebootingBroker)}, Class: catalog.LifecycleTransitional},
			{Code: CodeMSKHealing, Phrase: "healing", Severity: domain.SevWarn, Source: "wave1", Detail: "AWS is replacing or repairing a broker after a failure, so the cluster runs with reduced capacity until it finishes. Watch under-replicated partitions during this window.", States: []string{string(kafkatypes.ClusterStateHealing)}, Class: catalog.LifecycleTransitional},
			{Code: CodeMSKDeleting, Phrase: "deleting", Severity: domain.SevWarn, Source: "wave1", Detail: "The cluster is being torn down, and its brokers and their data go with it. Confirm the producers and consumers have moved before the endpoints stop answering.", States: []string{string(kafkatypes.ClusterStateDeleting)}, Class: catalog.LifecycleTearingDown},
			{Code: CodeMSKFailed, Phrase: "failed", Severity: domain.SevBroken, Source: "wave1", Detail: "The cluster is in a failed state and serves no Kafka traffic, so every producer and consumer behind it is stalled. Check the cluster's operations history for the failing step; a cluster in this state usually has to be recreated from a configuration you still hold.", States: []string{string(kafkatypes.ClusterStateFailed)}, Class: catalog.LifecycleFailedLive},
			unrecognisedStateDef(CodeMSKUnrecognisedState, "<state>", "wave1", "Amazon MSK reports a cluster state a9s does not recognise, so a9s cannot tell whether the brokers serve producers and consumers. Check the cluster's operations in the MSK console before relying on it."),
			{Code: mskCodeBrokerOutdated, Phrase: "broker software outdated", Severity: domain.SevWarn, Source: "wave2", Detail: "The brokers run a Kafka version AWS no longer treats as current, so fixes and features stay out of reach and support for it eventually ends. Plan a rolling version upgrade in a maintenance window — clients keep working across it if the topics are replicated."},
			{Code: mskCodeEncryptionNotTLS, Phrase: "encryption in transit not enforced", Severity: domain.SevWarn, Source: "wave2", Detail: "Traffic crosses the network in plaintext on the hop named below — client to broker, broker to broker, or both — so records and any credentials in the handshake are readable by anything on the path. Set client-broker encryption to TLS only and turn in-cluster encryption on; in-cluster encryption is chosen at cluster creation, so a cluster without it is replaced."},
			{Code: mskCodePublicAccess, Phrase: "brokers reachable from the internet", Severity: domain.SevBroken, Source: "wave2", Detail: "Kafka brokers are published to the internet with their own public addresses, so the cluster is reachable from anywhere its security groups allow rather than only from inside the VPC. Turn public access off and reach the brokers from within the VPC or over a peered network."},
			{Code: mskCodeUnauthenticated, Phrase: "unauthenticated access allowed", Severity: domain.SevBroken, Source: "wave2", Detail: "The cluster accepts Kafka clients that present no credentials at all, so anyone who can reach a broker can read and write every topic. Turn unauthenticated access off and require one of the cluster's authentication methods."},
		},
	},
	{
		Name:      "Step Functions",
		ShortName: "sfn",
		RowTypes:  []reflect.Type{reflect.TypeFor[sfntypes.StateMachineListItem]()},
		// Status and RoleArn are DescribeStateMachine fields and land on
		// StateMachineEnriched when the detail opens.
		ComputedDetailPaths: []string{"Status", "RoleArn"},
		RefToID:             sfnRefToID,
		HumanizeFields:      []string{"type"},
		Aliases:             []string{"sfn", "stepfunctions", "state-machines"},
		Category:            "MESSAGING",
		CloudTrailKey:       "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			arn := r.Fields["arn"]
			if arn == "" {
				return ""
			}
			return consolelink.Regional(region, "states/home?region="+region+"#/statemachines/view/"+arn)
		},
		FieldKinds: map[string]domain.Kind{
			"creation_date": domain.KindTime,
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 36},
			{Key: "type", Title: "Type", Width: 10},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "last_run", Title: "Last Run", Width: 18},
			{Key: "arn", Title: "ARN", Width: 60},
			{Key: "creation_date", Title: "Created", Width: 22},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "sfn_executions",
			Key:            "enter",
			ContextKeys:    map[string]string{"state_machine_arn": "arn", "state_machine_name": "Name"},
			DisplayNameKey: "state_machine_name",
			DrillCondition: func(r domain.Resource) bool {
				return r.Fields["type"] != "EXPRESS"
			},
			DrillBlockMessage: "Execution history is not available for Express state machines",
		}},
		Color:          colorSFN,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.SFN} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchStepFunctionsPage(ctx, c.SFN, continuationToken)
		}),
		Wave2:                  IssueEnricher{Priority: 10, Signals: sfnSignals},
		FieldKeys:              []string{"name", "type", "arn", "creation_date"},
		IssueEnricherFieldKeys: signalFields(sfnSignals...),
		Related: []domain.RelatedDef{
			{TargetType: "alarm", DisplayName: "CloudWatch Alarms", Checker: checkSFNAlarm, NeedsTargetCache: false, Truncated: true},
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkSFNLogs, NeedsTargetCache: true, Truncated: true},
			{TargetType: "role", DisplayName: "IAM Role", Checker: checkSFNRole, NeedsTargetCache: false},
			{TargetType: "eb-rule", DisplayName: "EventBridge Rules", Checker: checkSFNEbRule, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "kms", DisplayName: "KMS Key", Checker: checkSFNKMS, NeedsTargetCache: false},
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkSFNLambda, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("sfn")},
		},
		DetailEnrich: enrichSfn,
		// RoleArn is declared navigable even though sfntypes.StateMachineListItem (the
		// list RawStruct) lacks it — the navigable-field registration is an intent
		// contract: "if the raw struct exposes RoleArn, treat it as a role navigation".
		// It resolves only when enriched detail (DescribeStateMachine) is present.
		Navigable: []domain.NavigableField{
			{FieldPath: "RoleArn", TargetType: "role"},
		},
		Findings: append([]catalog.FindingDef{
			{Code: sfnLatestExecution.failed(), Phrase: "latest execution <status>", Severity: domain.SevBroken, Source: "wave2", Detail: "The most recent run of this state machine did not succeed, so whatever it automates has not happened since. Open that execution's history for the state that failed and its error, then rerun once the cause is fixed."},
			{Code: sfnCodeLoggingOff, Phrase: "execution logging off", Severity: domain.SevWarn, Source: "wave2", Detail: "Execution logging to CloudWatch is off. A standard workflow still keeps its execution history in Step Functions for ninety days, so a recent failure can be read there; an express workflow keeps nothing at all without logging. Turn logging on for express workflows, and for any workflow whose history you need beyond ninety days or alongside your other logs."},
			{Code: sfnCodeNoCMK, Phrase: "not encrypted with a customer key", Severity: domain.SevWarn, Source: "wave2", Detail: "Execution history and state data are encrypted with an AWS-owned key you cannot audit, rotate, or revoke. Point the state machine at a customer managed KMS key."},
			{Code: sfnCodeDefinitionSecret, Phrase: "credential in state machine definition", Severity: domain.SevBroken, Source: "wave2", Detail: "A credential is written into the state machine's definition, so it is readable by anyone who can call states:DescribeStateMachine and it travels with every export of the workflow. Move the value to Secrets Manager and reference it at run time, then rotate it."},
		}, sfnLatestExecution.defs("execution")...),
	},
	{
		Name:      "SES Identities",
		ShortName: "ses",
		FieldKinds: map[string]domain.Kind{
			"sending_enabled": domain.KindBool,
		},
		RowTypes:       []reflect.Type{reflect.TypeFor[sesv2types.IdentityInfo]()},
		HumanizeFields: []string{"verification_status", "status"},
		Aliases:        []string{"ses", "email", "ses-identities"},
		Category:       "MESSAGING",
		CloudTrailKey:  "ResourceName:ID",
		LifecycleKey:   "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "ses/home?region="+region+"#/identities/"+url.PathEscape(r.ID))
		},
		Columns: []domain.Column{
			{Key: "identity_name", Title: "Identity", Width: 36},
			{Key: "identity_type", Title: "Type", Width: 16},
			{Key: "status", Title: "Status", Width: 36},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[sesv2types.VerificationStatus](),
		Kind:           sesKind,
		Kinds:          enumValues[sesv2types.IdentityType](),
		NormalStates:   []string{string(sesv2types.VerificationStatusSuccess)},
		UnknownState:   CodeSESVerificationUnknown,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.SESv2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchSESIdentitiesPage(ctx, c.SESv2, continuationToken)
		}),
		Wave2:               IssueEnricher{Priority: 100, Signals: sesSignals},
		ComputedDetailPaths: []string{"DkimAttributes", "MailFromAttributes", "VerificationInfo"},
		DetailEnrich:        enrichSES,
		FieldKeys:           []string{"identity_name", "identity_type", "verification_status", "sending_enabled", "status"},
		Related: []domain.RelatedDef{
			{TargetType: "r53", DisplayName: "Route 53 (DNS)", Checker: checkSESR53, NeedsTargetCache: true, Truncated: true},
			{TargetType: "eb-rule", DisplayName: "EventBridge Rules", Checker: checkSESEbRule, NeedsTargetCache: true, Truncated: true},
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkSESLambda, NeedsTargetCache: true, Truncated: true},
			{TargetType: "s3", DisplayName: "S3 Buckets", Checker: checkSESS3, NeedsTargetCache: true, Truncated: true},
			{TargetType: "sns", DisplayName: "SNS Topics", Checker: checkSESSns, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("ses")},
		},
		Findings: []catalog.FindingDef{
			{Code: CodeSESVerificationFailed, Phrase: "verification failed", Severity: domain.SevBroken, Source: "wave1", Detail: "Verification of this identity did not succeed, so mail sent from it is rejected outright. Check the DNS records the console asked you to publish — a missing or mistyped record is the usual cause — then start verification again.", States: []string{string(sesv2types.VerificationStatusFailed)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeSESVerificationTempFail, Phrase: "verify: temp failure", Severity: domain.SevBroken, Source: "wave1", Detail: "Verification failed for a reason the service treats as temporary, and until it succeeds this identity cannot send. Confirm the records are published and resolvable from outside your own network, then retry.", States: []string{string(sesv2types.VerificationStatusTemporaryFailure)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeSESVerificationNotStarted, Phrase: "verification not started", Severity: domain.SevBroken, Source: "wave1", Detail: "Nothing has been verified for this identity, so no mail is accepted from it at all. Publish the verification records the console issues for the domain or address and complete the process.", States: []string{string(sesv2types.VerificationStatusNotStarted)}, Class: catalog.LifecycleFailedLive},
			{Code: CodeSESVerificationPending, Phrase: "pending verification", Severity: domain.SevWarn, Source: "wave1", Detail: "Verification is still waiting to see the published records, so this identity cannot send yet. Check the records resolve publicly — propagation is usually minutes, and hours means something is wrong in the zone.", States: []string{string(sesv2types.VerificationStatusPending)}, Class: catalog.LifecycleTransitional},
			unrecognisedStateDef(CodeSESVerificationUnknown, "verification <status>", "wave1", "Amazon SES reports a verification status a9s does not recognise, so a9s cannot tell whether mail from this identity is accepted. Check the identity in the SES console before relying on it."),
			{Code: CodeSESSendingDisabled, Phrase: "sending disabled", Severity: domain.SevWarn, Source: "wave1", Detail: "The service reports that this identity cannot send, most often because its verification or authorisation is incomplete rather than because a switch was thrown. Resolve the identity's own status first, then check the account-level sending status and any configuration set the sender uses, which are the two places sending is actually turned off."},
			{Code: sesCodeShutdown, Phrase: "sending paused by AWS (shutdown)", Severity: domain.SevBroken, Source: "wave2", Detail: "AWS has paused sending for this account, usually after sustained bounces or complaints, so no mail leaves until it is lifted. Read the account's reputation metrics, fix the list hygiene or content that caused it, and open a case to request reinstatement."},
			{Code: sesCodeProbation, Phrase: "account under review (probation)", Severity: domain.SevBroken, Source: "wave2", Detail: "The account is under review because its bounce or complaint rate crossed a threshold, and sending will be paused if it does not improve. Find the campaigns or senders driving the rate, suppress the bad addresses, and fix the acquisition path that produced them."},
			{Code: sesCodeQuota, Phrase: "quota 80%+ used", Severity: domain.SevWarn, Source: "wave2", Detail: "The account has used most of its 24-hour sending quota, and once it is exhausted further sends are rejected until the window rolls. Spread the load out, or request a quota increase before the next campaign."},
			{Code: sesCodeDKIMOff, Phrase: "DKIM not enabled", Severity: domain.SevWarn, Source: "wave2", OnlyKinds: []string{string(sesv2types.IdentityTypeDomain)}, Detail: "Outbound mail from this domain is not signed, so receivers cannot tell genuine mail from a forgery and are more likely to reject it or file it as spam. Enable DKIM signing for the identity and publish the records AWS gives you."},
		},
	},
}
