// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package catalog

// VerbatimPaths names, as "<shortName>/<path>", each value that reaches the
// screen exactly as AWS wrote it, with the reason. Every entry is a value a
// person types back or searches for (an access key, a role id, an API
// operation name, an error code), so rewording it would make it wrong. An SDK
// enum on this list is shown as text rather than in words.
var VerbatimPaths = map[string]string{
	"alarm/metric_name":                 "identifier: the CloudWatch metric's own name",
	"alarm/namespace":                   "identifier: the CloudWatch namespace",
	"cf/distribution_id":                "identifier: the CloudFront distribution id",
	"ct-events/ACTION.Insight type":     "identifier: the CloudTrail insight type name",
	"ct-events/ACTOR.Access key":        "identifier: the access key id",
	"ct-events/ENVELOPE.EventName":      "identifier: EventName, the AWS API operation this event records",
	"ct-events/ENVELOPE.Username":       "identifier: the username CloudTrail recorded for the calling principal",
	"ct-events/ERROR.errorCode":         "identifier: AWS's own error code, quoted verbatim so it can be searched",
	"ct-events/REQUEST.rotationType":    "verbatim: the raw request block reproduces the rotation type the caller asked for, as the caller wrote it",
	"ct-events/RAW EVENT.errorCode":     "verbatim: the raw event view reproduces AWS's own error code, which is what an operator searches for",
	"ct-events/RAW EVENT.eventCategory": "verbatim: the raw event view reproduces the event category as AWS sent it",
	"ct-events/RAW EVENT.eventName":     "verbatim: the raw event view reproduces the event name, the API operation it records",
	"ct-events/RAW EVENT.eventType":     "verbatim: the raw event view reproduces the event type as AWS sent it",
	"ecs-task/Attention":                "identifier by design: the task's stop_code IS the thing an operator searches for",
	"ecs-task/stop_code":                "identifier by design: the stop code IS the thing to search for",
	"iam-group/Attention":               "identifier: the attached policy's PolicyName",
	"iam-group/group_id":                "identifier: the IAM group id",
	"iam-user/Attention":                "identifier: the attached policy's PolicyName",
	"iam-user/user_id":                  "identifier: the IAM user id",
	"msk/version":                       "identifier: the MSK cluster's current version string, which a change call has to quote back",
	"policy/policy_name":                "identifier: the policy's own name",
	"role/Attention":                    "identifier: the attached policy's PolicyName",
	"role/role_id":                      "identifier: the IAM role id",
	"role/role_name":                    "identifier: the role's own name",

	// The same identifiers reached by the SDK path the detail projector reads
	// off RawStruct, which the flat Fields pass never saw.
	"alarm/MetricName":                            "identifier: the CloudWatch metric's own name",
	"alarm/Namespace":                             "identifier: the CloudWatch namespace",
	"ami/UsageOperation":                          "identifier: UsageOperation, the billing code the AMI's usage is charged under",
	"cf/ViewerCertificate.MinimumProtocolVersion": "identifier: MinimumProtocolVersion, the CloudFront security policy name (TLSv1.2_2021) a distribution's configuration quotes back",
	"cf/Id":                     "identifier: the CloudFront distribution id",
	"elb/CanonicalHostedZoneId": "identifier: CanonicalHostedZoneId, the Route 53 hosted zone id an alias record to the load balancer names",
	"iam-group/GroupId":         "identifier: the IAM group id",
	"iam-user/UserId":           "identifier: the IAM user id",
	"nat/FailureCode":           "identifier: FailureCode, the EC2 error code of a failed NAT gateway, which an operator searches for as AWS wrote it",
	"msk/CurrentVersion":        "identifier: CurrentVersion, the cluster revision string a change call has to quote back",
	"policy/PolicyId":           "identifier: the IAM policy id",
	"policy/PolicyName":         "identifier: the policy's own name",
	"role/RoleId":               "identifier: the IAM role id",
	"role/RoleName":             "identifier: the role's own name",
	"sns-sub/SubscriptionArn":   "verbatim: SNS puts the literal \"PendingConfirmation\" in the ARN field of an unconfirmed subscription; the field holds an ARN a person copies, so its contents are never reworded",
}
