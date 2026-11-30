// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"net/url"

	"github.com/k2m30/a9s/v3/core/consolelink"
	"github.com/k2m30/a9s/v3/core/domain"
)

// Shared ConsoleURL-building helpers used by the per-category catalog data
// files (catalog_<cat>.go) for child types whose console link needs the same
// shape regardless of which parent service produced the row.

// cloudWatchLogStreamConsoleURL builds the CloudWatch Logs console deep link
// for one stream within group, shared by every child type whose rows are (or
// belong to) a CloudWatch log stream: log_streams, log_events,
// lambda_invocations, lambda_invocation_logs, ecs_svc_logs, cb_build_logs.
// Returns "" when either input is empty — a log group/stream page with a
// missing path segment is not a working console URL.
func cloudWatchLogStreamConsoleURL(region, group, stream string) string {
	if group == "" || stream == "" {
		return ""
	}
	return consolelink.Regional(region, "cloudwatch/home?region="+region+"#logsV2:log-groups/log-group/"+url.PathEscape(group)+"/log-events/"+url.PathEscape(stream))
}

// logEventConsoleURL is the console link of one log event row, whichever list
// produced it: the stream page of the event's log group and stream. A line
// read in its awslogs-region opens that Region's console.
func logEventConsoleURL(r domain.Resource, region, _ string) string {
	return cloudWatchLogStreamConsoleURL(cmp.Or(r.Fields["log_region"], region), r.Fields["log_group"], r.Fields["log_stream"])
}

// snsSubscriptionConsoleURL links a subscription that has an ARN. A
// subscription pending confirmation or deleted has none: AWS puts the state
// word where the ARN goes, and no console page exists for it.
func snsSubscriptionConsoleURL(r domain.Resource, region, _ string) string {
	arn := r.Fields["subscription_arn"]
	if arn == "" {
		return ""
	}
	return consolelink.Regional(region, "sns/v3/home?region="+region+"#/subscription/"+arn)
}

func iamUserConsoleURL(r domain.Resource, region, _ string) string {
	user := r.Fields["user_name"]
	if user == "" {
		return ""
	}
	return consolelink.Global(region, "iam/home#/users/details/"+url.PathEscape(user))
}

func ecsTaskConsoleURL(r domain.Resource, region, _ string) string {
	arn := r.Fields["arn"]
	if arn == "" {
		return ""
	}
	return consolelink.Regional(region, "ecs/v2/redirect?arn="+url.QueryEscape(arn)+"&region="+region)
}
