// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package catalog

import (
	"strings"
	"sync"
)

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
	"ct-events/_ct.outcome":             "identifier: the outcome of a failed call is errorCode, AWS's own error code, quoted verbatim so it can be searched",
	"ecs-task/Attention":                "identifier by design: the task's stop_code IS the thing an operator searches for",
	"eks/Attention":                     "identifier: the attention rows quote the cluster's health issue Code, which an operator searches for as AWS wrote it",
	"mwaa/Attention":                    "identifier: the attention rows quote the last update's ErrorCode, which an operator searches for as AWS wrote it",
	"ng/Attention":                      "identifier: the attention rows quote the node group's health issue Code, which an operator searches for as AWS wrote it",
	"ng/health_issues":                  "identifier: the node group's health issues, each a Code AWS reports, which an operator searches for as AWS wrote it",
	"ecs-task/stop_code":                "identifier by design: the stop code IS the thing to search for",
	"ecs_tasks/stop_code":               "identifier by design: the stop code IS the thing to search for",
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
	"alarm/MetricName":                                                "identifier: the CloudWatch metric's own name",
	"alarm/Namespace":                                                 "identifier: the CloudWatch namespace",
	"ami/UsageOperation":                                              "identifier: UsageOperation, the billing code the AMI's usage is charged under",
	"cf/ViewerCertificate.MinimumProtocolVersion":                     "identifier: MinimumProtocolVersion, the CloudFront security policy name (TLSv1.2_2021) a distribution's configuration quotes back",
	"cb/Environment.ComputeType":                                      "identifier: ComputeType, the CodeBuild compute type name (BUILD_GENERAL1_SMALL) a project's environment quotes back",
	"ddb/SSEDescription.SSEType":                                      "identifier: SSEType, the DynamoDB server-side encryption type (KMS, AES256), an encryption scheme's name",
	"ecr/EncryptionConfiguration.EncryptionType":                      "identifier: EncryptionType, the ECR repository encryption type (KMS, AES256), an encryption scheme's name",
	"lambda/LoggingConfig.LogFormat":                                  "identifier: LogFormat, the Lambda log format name (JSON, Text) a function's logging configuration quotes back",
	"msk/Provisioned.EncryptionInfo.EncryptionInTransit.ClientBroker": "identifier: ClientBroker, the MSK client-broker protocol setting (TLS, TLS_PLAINTEXT, PLAINTEXT), a protocol's name",
	"cf/Id":                                   "identifier: the CloudFront distribution id",
	"cf/PriceClass":                           "identifier: PriceClass, the CloudFront price class name (PriceClass_100) a distribution's configuration quotes back",
	"glue/WorkerType":                         "identifier: WorkerType, the Glue worker type name (G.1X) a job definition quotes back",
	"ng/AmiType":                              "identifier: AmiType, the EKS node group AMI type name (AL2_x86_64) a node group definition quotes back",
	"elb/CanonicalHostedZoneId":               "identifier: CanonicalHostedZoneId, the Route 53 hosted zone id an alias record to the load balancer names",
	"iam-group/GroupId":                       "identifier: the IAM group id",
	"iam-user/UserId":                         "identifier: the IAM user id",
	"nat/FailureCode":                         "identifier: FailureCode, the EC2 error code of a failed NAT gateway, which an operator searches for as AWS wrote it",
	"eks/Health.Issues.Code":                  "identifier: the health issue Code AWS reports for the cluster, which an operator searches for as AWS wrote it",
	"ng/Health.Issues.Code":                   "identifier: the health issue Code AWS reports for the node group, which an operator searches for as AWS wrote it",
	"lambda/StateReasonCode":                  "identifier: StateReasonCode, the code AWS gives for the function's state reason, which an operator searches for as AWS wrote it",
	"lambda/LastUpdateStatusReasonCode":       "identifier: LastUpdateStatusReasonCode, the code AWS gives for the last update status reason, which an operator searches for as AWS wrote it",
	"tg/QuicCidEncryption.Reason":             "identifier: the QUIC connection-id encryption Reason code AWS reports, which an operator searches for as AWS wrote it",
	"tg_health/TargetHealth.Reason":           "identifier: the target health Reason code AWS reports (Target.FailedHealthChecks), which an operator searches for as AWS wrote it",
	"tg_health/AdministrativeOverride.Reason": "identifier: the administrative override Reason code AWS reports, which an operator searches for as AWS wrote it",
	"tg_health/reason":                        "identifier: the target health reason code AWS reports (Target.FailedHealthChecks), which an operator searches for as AWS wrote it",
	"msk/CurrentVersion":                      "identifier: CurrentVersion, the cluster revision string a change call has to quote back",
	"policy/PolicyId":                         "identifier: the IAM policy id",
	"policy/PolicyName":                       "identifier: the policy's own name",
	"role/RoleId":                             "identifier: the IAM role id",
	"role/RoleName":                           "identifier: the role's own name",
	"sns-sub/SubscriptionArn":                 "verbatim: SNS puts the literal \"PendingConfirmation\" in the ARN field of an unconfirmed subscription; the field holds an ARN a person copies, so its contents are never reworded",
}

// verbatimFolded is VerbatimPaths keyed by type and HumanizeFieldKey, so an
// entry answers every spelling of its field, the way HumanizeFields does.
var verbatimFolded = sync.OnceValue(func() map[string]bool {
	out := make(map[string]bool, len(VerbatimPaths))
	for entry := range VerbatimPaths {
		short, path, _ := strings.Cut(entry, "/")
		out[short+"/"+HumanizeFieldKey(path)] = true
	}
	return out
})

// Verbatim reports whether VerbatimPaths names any of the spellings of one
// field of this type: a value it names is never reworded, in the list or the
// detail. A nil d names none.
func (d *ResourceTypeDef) Verbatim(names ...string) bool {
	if d == nil {
		return false
	}
	set := verbatimFolded()
	for _, n := range names {
		if n != "" && set[d.ShortName+"/"+HumanizeFieldKey(n)] {
			return true
		}
	}
	return false
}
