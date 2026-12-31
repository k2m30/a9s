// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package fixtures provides CloudTrail fixture data for the CloudTrail fake.
package fixtures

import (
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	cloudtrailtypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
)

// CtEventDeletedBucket names a bucket no demo S3 fixture carries; its Buckets
// pivot must resolve to none.
const CtEventDeletedBucket = "evt-0a1b2c3d4e5f60009"

// CtEventPathNamedSecret names a secret whose id contains slashes
// ("prod/api/stripe-key"); its Secrets pivot must resolve.
const CtEventPathNamedSecret = "evt-0a1b2c3d4e5f60010"

// CtEventPathNamedRole is performed under a role its session issuer names by
// an ARN carrying the role's IAM path; the role exists, so its pivot resolves
// once the role list confirms it.
const CtEventPathNamedRole = "evt-0a1b2c3d4e5f60011"

// CtEventSecondPathNamedRole is performed under the second path-filed role,
// its session issuer named by an ARN carrying its IAM path.
const CtEventSecondPathNamedRole = "evt-0a1b2c3d4e5f60012"

// CtEventDeletedRole is performed under a role no demo IAM fixture carries;
// its pivot stays at zero rather than answering with a role that merely shares
// a name segment.
const CtEventDeletedRole = "evt-0a1b2c3d4e5f60013"

// CtEventPathedUserTarget acts on ci-service-account, which is filed under an
// IAM path: its TARGET row carries the pathed user ARN and opens the user.
const CtEventPathedUserTarget = "evt-0a1b2c3d4e5f60014"

// CloudTrailFixtures holds all CloudTrail domain objects served by the fake.
type CloudTrailFixtures struct {
	Trails      []cloudtrailtypes.Trail
	TrailStatus map[string]cloudtrail.GetTrailStatusOutput
	// EventSelectors is keyed by trail ARN; a trail with no entry records
	// management events only.
	EventSelectors map[string]cloudtrail.GetEventSelectorsOutput
	Events         []cloudtrailtypes.Event
}

// NewCloudTrailFixtures builds and returns a fully-populated CloudTrailFixtures struct.
var sharedCloudTrailFixtures = shared(func() *CloudTrailFixtures {
	return &CloudTrailFixtures{
		Trails:         buildCTTrails(),
		TrailStatus:    buildCTTrailStatus(),
		EventSelectors: buildCTEventSelectors(),
		Events:         buildCTEvents(),
	}
})

func NewCloudTrailFixtures() *CloudTrailFixtures {
	return sharedCloudTrailFixtures()
}

// buildCTTrailStatus keys GetTrailStatus responses by trail ARN. One trail is
// intentionally not logging, one has a LatestDeliveryError, one has a stale
// LatestDeliveryTime (docs/resources/trail.md), the rest healthy.
func buildCTTrailStatus() map[string]cloudtrail.GetTrailStatusOutput {
	return map[string]cloudtrail.GetTrailStatusOutput{
		"arn:aws:cloudtrail:us-east-1:123456789012:trail/acme-management-trail": {
			IsLogging:          aws.Bool(true),
			LatestDeliveryTime: aws.Time(time.Now().UTC().Add(-4 * time.Minute)),
		},
		"arn:aws:cloudtrail:us-east-1:123456789012:trail/data-events-trail": {
			IsLogging:           aws.Bool(true),
			LatestDeliveryError: aws.String("AccessDenied: The S3 bucket policy denies CloudTrail writes"),
		},
		"arn:aws:cloudtrail:us-east-1:123456789012:trail/security-audit-trail": {
			IsLogging: aws.Bool(false),
		},
		"arn:aws:cloudtrail:us-east-1:123456789012:trail/legacy-validation-disabled": {
			IsLogging: aws.Bool(true),
		},
		// S3 healthy-bucket trail status.
		"arn:aws:cloudtrail:us-east-1:123456789012:trail/a9s-demo-s3-trail": {
			IsLogging: aws.Bool(true),
		},
		// IsLogging=true but LatestDeliveryTime is fixed far in the past —
		// always >1h stale regardless of when the demo runs, raising the
		// "silent delivery failure" Broken condition (checkTrailDeliveryStale).
		"arn:aws:cloudtrail:us-east-1:123456789012:trail/acme-stale-delivery-trail": {
			IsLogging:          aws.Bool(true),
			LatestDeliveryTime: aws.Time(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
		},
	}
}

func buildCTEventSelectors() map[string]cloudtrail.GetEventSelectorsOutput {
	return map[string]cloudtrail.GetEventSelectorsOutput{
		"arn:aws:cloudtrail:us-east-1:123456789012:trail/data-events-trail": {
			EventSelectors: []cloudtrailtypes.EventSelector{{
				ReadWriteType:           cloudtrailtypes.ReadWriteTypeAll,
				IncludeManagementEvents: aws.Bool(true),
				DataResources: []cloudtrailtypes.DataResource{{
					Type:   aws.String("AWS::S3::Object"),
					Values: []string{"arn:aws:s3:::data-pipeline-logs/"},
				}},
			}},
		},
		"arn:aws:cloudtrail:us-east-1:123456789012:trail/security-audit-trail": {
			AdvancedEventSelectors: []cloudtrailtypes.AdvancedEventSelector{{
				Name: aws.String("S3 object writes"),
				FieldSelectors: []cloudtrailtypes.AdvancedFieldSelector{
					{Field: aws.String("eventCategory"), Equals: []string{"Data"}},
					{Field: aws.String("resources.type"), Equals: []string{"AWS::S3::Object"}},
					{Field: aws.String("readOnly"), Equals: []string{"false"}},
				},
			}},
		},
	}
}

func buildCTTrails() []cloudtrailtypes.Trail {
	return []cloudtrailtypes.Trail{
		{
			// TrailLogBucketPublic: delivers to the bucket public by policy,
			// so the trail's verdict is visibly the bucket's own.
			Name:                       aws.String(TrailLogBucketPublic),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/" + TrailLogBucketPublic),
			S3BucketName:               aws.String(S3BucketPublic),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(true),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(true),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		{
			// TrailLogBucketNoLogging: delivers to the bucket the s3 enricher
			// reports as having no access logging.
			Name:                       aws.String(TrailLogBucketNoLogging),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/" + TrailLogBucketNoLogging),
			S3BucketName:               aws.String(S3BucketAccessLoggingOff),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(true),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(true),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		{
			Name:                       aws.String("acme-management-trail"),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/acme-management-trail"),
			S3BucketName:               aws.String("cloudtrail-audit-logs"),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(true),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(true),
			HasCustomEventSelectors:    aws.Bool(true),
			HasInsightSelectors:        aws.Bool(false),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
			// CloudWatchLogsRoleArn — required for trail:role related-panel
			// pivot (checkTrailRole extracts the bare role name).
			CloudWatchLogsRoleArn: aws.String("arn:aws:iam::123456789012:role/acme-cloudtrail-cwlogs-role"),
			// SnsTopicARN — required for trail:sns related-panel pivot
			// (checkTrailSNS matches against the sns cache by full ARN).
			SnsTopicARN: aws.String("arn:aws:sns:us-east-1:123456789012:alarm-notifications"),
			KmsKeyId:    aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		{
			Name:                       aws.String("data-events-trail"),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/data-events-trail"),
			S3BucketName:               aws.String("cloudtrail-audit-logs"),
			S3KeyPrefix:                aws.String("data-events"),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(false),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(false),
			HasCustomEventSelectors:    aws.Bool(true),
			HasInsightSelectors:        aws.Bool(false),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		{
			Name:                       aws.String("security-audit-trail"),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/security-audit-trail"),
			S3BucketName:               aws.String("cloudtrail-audit-logs"),
			S3KeyPrefix:                aws.String("security"),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(true),
			IsOrganizationTrail:        aws.Bool(true),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(true),
			HasCustomEventSelectors:    aws.Bool(false),
			HasInsightSelectors:        aws.Bool(true),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		{
			Name:                       aws.String("acme-audit-trail"),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/acme-audit-trail"),
			S3BucketName:               aws.String("data-pipeline-logs"),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(false),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(false),
			HasCustomEventSelectors:    aws.Bool(true),
			HasInsightSelectors:        aws.Bool(false),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		// LogFileValidationEnabled=false → Wave-1 Warning
		{
			Name:                       aws.String("legacy-validation-disabled"),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/legacy-validation-disabled"),
			S3BucketName:               aws.String("cloudtrail-audit-logs"),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(false),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(false),
			IncludeGlobalServiceEvents: aws.Bool(false),
			HasCustomEventSelectors:    aws.Bool(false),
			HasInsightSelectors:        aws.Bool(false),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		// LatestDeliveryTime stale (>1h) while IsLogging=true → Wave-2 Broken
		// "silent delivery failure" (docs/resources/trail.md).
		{
			Name:                       aws.String("acme-stale-delivery-trail"),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/acme-stale-delivery-trail"),
			S3BucketName:               aws.String("cloudtrail-audit-logs"),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(false),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(false),
			HasCustomEventSelectors:    aws.Bool(false),
			HasInsightSelectors:        aws.Bool(false),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		// S3 healthy-bucket trail (checkS3Trail pivot).
		// checkS3Trail uses assertStruct[Trail] and checks S3BucketName == bucketName.
		{
			Name:                       aws.String("a9s-demo-s3-trail"),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/a9s-demo-s3-trail"),
			S3BucketName:               aws.String(HealthyBucketName),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(false),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(false),
			HasCustomEventSelectors:    aws.Bool(false),
			HasInsightSelectors:        aws.Bool(false),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		// Audit trails for PAB-issue buckets — give the operator a
		// "who's watching this?" pivot from the public-access findings. The
		// no-block bucket's trail is TrailLogBucketPublic.
		{
			Name:                       aws.String("a9s-demo-s3-partial-audit"),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/a9s-demo-s3-partial-audit"),
			S3BucketName:               aws.String("a9s-demo-partial-pab"),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(false),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(false),
			HasCustomEventSelectors:    aws.Bool(false),
			HasInsightSelectors:        aws.Bool(false),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		{
			Name:                       aws.String("a9s-demo-s3-multifail-audit"),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/a9s-demo-s3-multifail-audit"),
			S3BucketName:               aws.String("a9s-demo-multifail-pab"),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(false),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(false),
			HasCustomEventSelectors:    aws.Bool(false),
			HasInsightSelectors:        aws.Bool(false),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		{
			Name:                       aws.String("a9s-demo-s3-nilcfg-audit"),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/a9s-demo-s3-nilcfg-audit"),
			S3BucketName:               aws.String("a9s-demo-nilcfg"),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(false),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(false),
			HasCustomEventSelectors:    aws.Bool(false),
			HasInsightSelectors:        aws.Bool(false),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		{
			// TrailNoCWLogs: writes to S3 only, so there is no live stream to
			// alarm on. Every other demo trail names a log group.
			Name:                       aws.String(TrailNoCWLogs),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/" + TrailNoCWLogs),
			S3BucketName:               aws.String("cloudtrail-audit-logs"),
			S3KeyPrefix:                aws.String("s3-only"),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(false),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(false),
			HasCustomEventSelectors:    aws.Bool(false),
			HasInsightSelectors:        aws.Bool(false),
			KmsKeyId:                   aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		{
			// TrailNoKMS: log files written with the default S3 encryption and
			// no customer key. Every other demo trail names one.
			Name:                       aws.String(TrailNoKMS),
			TrailARN:                   aws.String("arn:aws:cloudtrail:us-east-1:123456789012:trail/" + TrailNoKMS),
			S3BucketName:               aws.String("cloudtrail-audit-logs"),
			S3KeyPrefix:                aws.String("unencrypted"),
			HomeRegion:                 aws.String("us-east-1"),
			IsMultiRegionTrail:         aws.Bool(false),
			IsOrganizationTrail:        aws.Bool(false),
			LogFileValidationEnabled:   aws.Bool(true),
			IncludeGlobalServiceEvents: aws.Bool(false),
			HasCustomEventSelectors:    aws.Bool(false),
			HasInsightSelectors:        aws.Bool(false),
			CloudWatchLogsLogGroupArn:  aws.String("arn:aws:logs:us-east-1:123456789012:log-group:/aws/cloudtrail:*"),
		},
	}
}

func buildCTEvents() []cloudtrailtypes.Event {
	t1 := time.Date(2026, 3, 28, 14, 30, 15, 0, time.UTC)
	t2 := time.Date(2026, 3, 28, 13, 45, 22, 0, time.UTC)
	t3 := time.Date(2026, 3, 28, 12, 10, 5, 0, time.UTC)
	t4 := time.Date(2026, 3, 28, 11, 55, 48, 0, time.UTC)
	t5 := time.Date(2026, 3, 28, 10, 20, 33, 0, time.UTC)
	t6 := time.Date(2026, 3, 28, 9, 5, 11, 0, time.UTC)
	tA := time.Date(2026, 4, 7, 14, 2, 11, 0, time.UTC)
	tB := time.Date(2026, 4, 7, 14, 7, 42, 0, time.UTC)
	tC := time.Date(2026, 4, 7, 14, 11, 3, 0, time.UTC)
	tD := time.Date(2026, 4, 7, 2, 0, 7, 0, time.UTC)
	tE := time.Date(2026, 4, 7, 3, 42, 18, 0, time.UTC)
	tF := time.Date(2026, 4, 7, 14, 20, 21, 0, time.UTC)
	tG := time.Date(2026, 4, 7, 14, 31, 55, 0, time.UTC)
	tH := time.Date(2026, 4, 7, 9, 14, 0, 0, time.UTC)
	tI := time.Date(2026, 4, 7, 14, 44, 17, 0, time.UTC)
	tJ := time.Date(2026, 4, 7, 15, 10, 5, 0, time.UTC)
	tK := time.Date(2026, 4, 7, 15, 12, 33, 0, time.UTC)
	tL := time.Date(2026, 4, 7, 15, 14, 58, 0, time.UTC)
	tM := time.Date(2026, 4, 9, 9, 12, 0, 0, time.UTC)
	tN := time.Date(2026, 4, 9, 8, 47, 30, 0, time.UTC)
	tO := time.Date(2026, 4, 9, 8, 32, 15, 0, time.UTC)
	tP := time.Date(2026, 4, 9, 7, 58, 0, 0, time.UTC)
	tQ := time.Date(2026, 4, 9, 7, 27, 45, 0, time.UTC)
	tR := time.Date(2026, 4, 9, 7, 44, 20, 0, time.UTC)
	tS := time.Date(2026, 4, 9, 7, 17, 10, 0, time.UTC)
	tT := time.Date(2026, 4, 9, 6, 37, 55, 0, time.UTC)

	return []cloudtrailtypes.Event{
		{
			EventId:         aws.String("evt-0a1b2c3d4e5f60001"),
			EventName:       aws.String("CreateBucket"),
			EventTime:       aws.Time(t1),
			EventSource:     aws.String("s3.amazonaws.com"),
			Username:        nil,
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"Root","principalId":"123456789012","arn":"arn:aws:iam::123456789012:root","accountId":"123456789012","sessionContext":{"sessionCredentialFromConsole":"true","attributes":{"mfaAuthenticated":"true","creationDate":"2026-03-28T14:20:00Z"}}},"eventTime":"2026-03-28T14:30:15Z","eventSource":"s3.amazonaws.com","eventName":"CreateBucket","awsRegion":"us-east-1","sourceIPAddress":"198.51.100.10","userAgent":"signin.amazonaws.com","requestParameters":{"bucketName":"webapp-assets-prod"},"responseElements":null,"requestID":"req-s3-create-001","eventID":"evt-0a1b2c3d4e5f60001","readOnly":false,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management","resources":[{"ARN":"arn:aws:s3:::webapp-assets-prod","accountId":"123456789012","type":"AWS::S3::Bucket"}]}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::S3::Bucket"), ResourceName: aws.String("webapp-assets-prod")},
			},
		},
		{
			EventId:         aws.String(CtEventPathNamedSecret),
			EventName:       aws.String("GetSecretValue"),
			EventTime:       aws.Time(t2),
			EventSource:     aws.String("secretsmanager.amazonaws.com"),
			Username:        aws.String("alice.johnson"),
			ReadOnly:        aws.String("true"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","principalId":"AIDAEXAMPLE111111111","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventTime":"2026-03-28T13:55:00Z","eventSource":"secretsmanager.amazonaws.com","eventName":"GetSecretValue","awsRegion":"us-east-1","sourceIPAddress":"198.51.100.30","userAgent":"aws-cli/2.15.0","requestParameters":{"secretId":"prod/api/stripe-key"},"responseElements":null,"requestID":"req-sm-get-001","eventID":"` + CtEventPathNamedSecret + `","readOnly":true,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management","resources":[{"ARN":"arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/api/stripe-key","accountId":"123456789012","type":"AWS::SecretsManager::Secret"}]}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::SecretsManager::Secret"), ResourceName: aws.String("prod/api/stripe-key")},
			},
		},
		{
			EventId:         aws.String(CtEventDeletedBucket),
			EventName:       aws.String("DeleteBucket"),
			EventTime:       aws.Time(t2),
			EventSource:     aws.String("s3.amazonaws.com"),
			Username:        aws.String("alice.johnson"),
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","principalId":"AIDAEXAMPLE111111111","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventTime":"2026-03-28T13:50:00Z","eventSource":"s3.amazonaws.com","eventName":"DeleteBucket","awsRegion":"us-east-1","sourceIPAddress":"198.51.100.20","userAgent":"aws-cli/2.15.0","requestParameters":{"bucketName":"acme-retired-archive"},"responseElements":null,"requestID":"req-s3-del-002","eventID":"` + CtEventDeletedBucket + `","readOnly":false,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management","resources":[{"ARN":"arn:aws:s3:::acme-retired-archive","accountId":"123456789012","type":"AWS::S3::Bucket"}]}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::S3::Bucket"), ResourceName: aws.String("acme-retired-archive")},
			},
		},
		{
			EventId:         aws.String(CtEventPathNamedRole),
			EventName:       aws.String("GetCallerIdentity"),
			EventTime:       aws.Time(t2),
			EventSource:     aws.String("sts.amazonaws.com"),
			Username:        aws.String("audit-run"),
			ReadOnly:        aws.String("true"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"AssumedRole","principalId":"AROAEXAMPLE444444444:audit-run","arn":"arn:aws:sts::123456789012:assumed-role/` + RolePathNamed + `/audit-run","accountId":"123456789012","sessionContext":{"sessionIssuer":{"type":"Role","principalId":"AROAEXAMPLE444444444","arn":"arn:aws:iam::123456789012:role/acme/platform/` + RolePathNamed + `","accountId":"123456789012","userName":"` + RolePathNamed + `"}}},"eventTime":"2026-03-28T13:45:00Z","eventSource":"sts.amazonaws.com","eventName":"GetCallerIdentity","awsRegion":"us-east-1","sourceIPAddress":"198.51.100.30","userAgent":"aws-cli/2.15.0","requestParameters":null,"responseElements":null,"requestID":"req-sts-gci-011","eventID":"` + CtEventPathNamedRole + `","readOnly":true,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management"}`),
		},
		{
			EventId:         aws.String(CtEventSecondPathNamedRole),
			EventName:       aws.String("GetCallerIdentity"),
			EventTime:       aws.Time(t2),
			EventSource:     aws.String("sts.amazonaws.com"),
			Username:        aws.String("partner-sync"),
			ReadOnly:        aws.String("true"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"AssumedRole","principalId":"AROAEXAMPLE444444444:partner-sync","arn":"arn:aws:sts::123456789012:assumed-role/` + RoleScopedWildcardTrust + `/partner-sync","accountId":"123456789012","sessionContext":{"sessionIssuer":{"type":"Role","principalId":"AROAEXAMPLE444444444","arn":"arn:aws:iam::123456789012:role/acme/partners/` + RoleScopedWildcardTrust + `","accountId":"123456789012","userName":"` + RoleScopedWildcardTrust + `"}}},"eventTime":"2026-03-28T13:47:00Z","eventSource":"sts.amazonaws.com","eventName":"GetCallerIdentity","awsRegion":"us-east-1","sourceIPAddress":"198.51.100.30","userAgent":"aws-cli/2.15.0","requestParameters":null,"responseElements":null,"requestID":"req-sts-gci-013","eventID":"` + CtEventSecondPathNamedRole + `","readOnly":true,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management"}`),
		},
		{
			EventId:         aws.String(CtEventDeletedRole),
			EventName:       aws.String("GetCallerIdentity"),
			EventTime:       aws.Time(t2),
			EventSource:     aws.String("sts.amazonaws.com"),
			Username:        aws.String("stale-run"),
			ReadOnly:        aws.String("true"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"AssumedRole","principalId":"AROAEXAMPLE555555555:stale-run","arn":"arn:aws:sts::123456789012:assumed-role/acme-legacy-sync/stale-run","accountId":"123456789012","sessionContext":{"sessionIssuer":{"type":"Role","principalId":"AROAEXAMPLE555555555","arn":"arn:aws:iam::123456789012:role/acme/retired/acme-legacy-sync","accountId":"123456789012","userName":"acme-legacy-sync"}}},"eventTime":"2026-03-28T13:40:00Z","eventSource":"sts.amazonaws.com","eventName":"GetCallerIdentity","awsRegion":"us-east-1","sourceIPAddress":"198.51.100.30","userAgent":"aws-cli/2.15.0","requestParameters":null,"responseElements":null,"requestID":"req-sts-gci-012","eventID":"` + CtEventDeletedRole + `","readOnly":true,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management"}`),
		},
		{
			EventId:         aws.String("evt-0a1b2c3d4e5f60002"),
			EventName:       aws.String("DeleteBucket"),
			EventTime:       aws.Time(t2),
			EventSource:     aws.String("s3.amazonaws.com"),
			Username:        aws.String("bob.smith"),
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","principalId":"AIDAEXAMPLE222222222","arn":"arn:aws:iam::123456789012:user/bob.smith","accountId":"123456789012","userName":"bob.smith"},"eventTime":"2026-03-28T13:45:22Z","eventSource":"s3.amazonaws.com","eventName":"DeleteBucket","awsRegion":"us-east-1","sourceIPAddress":"198.51.100.20","userAgent":"aws-cli/2.15.0 Python/3.11.0 Darwin/23.0.0 botocore/2.0.0","requestParameters":{"bucketName":"webapp-assets-prod"},"responseElements":null,"errorCode":"AccessDenied","errorMessage":"User: arn:aws:iam::123456789012:user/bob.smith is not authorized to perform: s3:DeleteBucket","requestID":"req-s3-del-001","eventID":"evt-0a1b2c3d4e5f60002","readOnly":false,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management","resources":[{"ARN":"arn:aws:s3:::webapp-assets-prod","accountId":"123456789012","type":"AWS::S3::Bucket"}]}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::S3::Bucket"), ResourceName: aws.String("webapp-assets-prod")},
			},
		},
		{
			EventId:         aws.String("evt-0a1b2c3d4e5f60003"),
			EventName:       aws.String("DescribeInstances"),
			EventTime:       aws.Time(t3),
			EventSource:     aws.String("ec2.amazonaws.com"),
			Username:        aws.String("acme-eks-node-role"),
			ReadOnly:        aws.String("true"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"AssumedRole","principalId":"AROAEXAMPLE111111111:i-0a1b2c3d4e5f60001","arn":"arn:aws:sts::123456789012:assumed-role/acme-eks-node-role/i-0a1b2c3d4e5f60001","accountId":"123456789012","sessionContext":{"sessionIssuer":{"type":"Role","principalId":"AROAEXAMPLE111111111","arn":"arn:aws:iam::123456789012:role/acme-eks-node-role","accountId":"123456789012","userName":"acme-eks-node-role"},"sessionCredentialFromConsole":"true","attributes":{"mfaAuthenticated":"false","creationDate":"2026-03-28T12:00:00Z"}}},"eventTime":"2026-03-28T12:10:05Z","eventSource":"ec2.amazonaws.com","eventName":"DescribeInstances","awsRegion":"us-east-1","sourceIPAddress":"198.51.100.30","userAgent":"signin.amazonaws.com","requestParameters":{},"responseElements":null,"requestID":"req-ec2-desc-001","eventID":"evt-0a1b2c3d4e5f60003","readOnly":true,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management"}`),
			Resources:       []cloudtrailtypes.Resource{},
		},
		{
			EventId:         aws.String("evt-0a1b2c3d4e5f60004"),
			EventName:       aws.String("TerminateInstanceInAutoScalingGroup"),
			EventTime:       aws.Time(t4),
			EventSource:     aws.String("autoscaling.amazonaws.com"),
			Username:        nil,
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"AWSService","invokedBy":"autoscaling.amazonaws.com"},"eventTime":"2026-03-28T11:55:48Z","eventSource":"autoscaling.amazonaws.com","eventName":"TerminateInstanceInAutoScalingGroup","awsRegion":"us-east-1","sourceIPAddress":"autoscaling.amazonaws.com","requestParameters":{"instanceId":"i-0a1b2c3d4e5f60001"},"responseElements":{"instance":{"instanceId":"i-0a1b2c3d4e5f60001","currentState":{"name":"shutting-down"}}},"requestID":"req-asg-term-001","eventID":"evt-0a1b2c3d4e5f60004","readOnly":false,"eventType":"AwsServiceEvent","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management","resources":[{"ARN":"arn:aws:ec2:us-east-1:123456789012:instance/i-0a1b2c3d4e5f60001","accountId":"123456789012","type":"AWS::EC2::Instance"}]}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::EC2::Instance"), ResourceName: aws.String("i-0a1b2c3d4e5f60001")},
			},
		},
		{
			EventId:         aws.String("evt-0a1b2c3d4e5f60005"),
			EventName:       aws.String("ApiCallRateInsight"),
			EventTime:       aws.Time(t5),
			EventSource:     aws.String("cloudtrail.amazonaws.com"),
			Username:        aws.String("bob.smith"),
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.11","userIdentity":{"type":"IAMUser","principalId":"AIDAEXAMPLE222222222","arn":"arn:aws:iam::123456789012:user/bob.smith","accountId":"123456789012","userName":"bob.smith"},"eventTime":"2026-03-28T10:20:33Z","eventSource":"cloudtrail.amazonaws.com","eventName":"ApiCallRateInsight","awsRegion":"us-east-1","sourceIPAddress":"","userAgent":"","requestParameters":null,"responseElements":null,"requestID":"req-insight-001","eventID":"evt-0a1b2c3d4e5f60005","readOnly":false,"eventType":"AwsApiCall","managementEvent":false,"recipientAccountId":"123456789012","eventCategory":"Insight","insightDetails":{"state":"Start","insightType":"ApiCallRateInsight","insightContext":{"statistics":{"baseline":{"average":5.0},"insight":{"average":120.0}}}}}`),
			Resources:       []cloudtrailtypes.Resource{},
		},
		{
			EventId:         aws.String("evt-0a1b2c3d4e5f60006"),
			EventName:       aws.String("VpcEndpointAccess"),
			EventTime:       aws.Time(t6),
			EventSource:     aws.String("s3.amazonaws.com"),
			Username:        aws.String("ci-runner"),
			ReadOnly:        aws.String("true"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"AssumedRole","principalId":"AROAEXAMPLE666666666:ci-session","arn":"arn:aws:sts::999988887777:assumed-role/ci-runner/ci-session","accountId":"999988887777","sessionContext":{"sessionIssuer":{"type":"Role","principalId":"AROAEXAMPLE666666666","arn":"arn:aws:iam::123456789012:role/ci-runner","accountId":"123456789012","userName":"ci-runner"},"attributes":{"mfaAuthenticated":"false","creationDate":"2026-03-28T09:00:00Z"}}},"eventTime":"2026-03-28T09:05:11Z","eventSource":"s3.amazonaws.com","eventName":"VpcEndpointAccess","awsRegion":"us-east-1","sourceIPAddress":"203.0.113.50","userAgent":"aws-sdk-java/2.20 Linux/5.15 Java/17.0","requestParameters":{},"responseElements":null,"requestID":"req-vpc-ep-001","eventID":"evt-0a1b2c3d4e5f60006","readOnly":true,"eventType":"AwsApiCall","managementEvent":false,"recipientAccountId":"123456789012","eventCategory":"NetworkActivity","vpcEndpointId":"vpce-0abc123"}`),
			Resources:       []cloudtrailtypes.Resource{},
		},
		{
			EventId:         aws.String("e-a1b2c3d4"),
			EventName:       aws.String("DescribeInstances"),
			EventTime:       aws.Time(tA),
			EventSource:     aws.String("ec2.amazonaws.com"),
			Username:        aws.String("KarpenterNodeRole"),
			ReadOnly:        aws.String("true"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","eventTime":"2026-04-07T14:02:11Z","eventSource":"ec2.amazonaws.com","eventName":"DescribeInstances","eventCategory":"Management","eventType":"AwsApiCall","awsRegion":"us-east-1","sourceIPAddress":"10.0.14.221","userAgent":"aws-sdk-go-v2/1.30.3","recipientAccountId":"111111111111","eventID":"e-a1b2c3d4","readOnly":true,"userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::111111111111:assumed-role/KarpenterNodeRole/karpenter-1759","principalId":"AROAEXAMPLE:karpenter-1759","accountId":"111111111111","accessKeyId":"ASIAY44QH8DCKARPEXMP","sessionContext":{"sessionIssuer":{"type":"Role","arn":"arn:aws:iam::111111111111:role/KarpenterNodeRole","principalId":"AROAEXAMPLE","accountId":"111111111111","userName":"KarpenterNodeRole"},"attributes":{"mfaAuthenticated":"false","creationDate":"2026-04-07T13:44:02Z"}}},"requestParameters":{"filterSet":{"items":[{"name":"instance-state-name","valueSet":{"items":[{"value":"running"}]}}]},"maxResults":1000},"responseElements":null}`),
			Resources:       []cloudtrailtypes.Resource{},
		},
		{
			EventId:         aws.String("e-b2c3d4e5"),
			EventName:       aws.String("TerminateInstances"),
			EventTime:       aws.Time(tB),
			EventSource:     aws.String("ec2.amazonaws.com"),
			Username:        aws.String("AWSReservedSSO_AdminAccess_3c4d5e6f7a8b9c0d"),
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","eventTime":"2026-04-07T14:07:42Z","eventSource":"ec2.amazonaws.com","eventName":"TerminateInstances","eventCategory":"Management","eventType":"AwsApiCall","awsRegion":"eu-west-1","sourceIPAddress":"AWS Internal","userAgent":"console.amazonaws.com","recipientAccountId":"222222222222","eventID":"e-b2c3d4e5","readOnly":false,"userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::222222222222:assumed-role/AWSReservedSSO_AdminAccess_3c4d5e6f7a8b9c0d/alice@corp","principalId":"AROAEXAMPLE:alice@corp","accountId":"222222222222","accessKeyId":"ASIAZK7L9PQRSSOXEXMP","sessionContext":{"sessionIssuer":{"type":"Role","arn":"arn:aws:iam::222222222222:role/AWSReservedSSO_AdminAccess_3c4d5e6f7a8b9c0d","principalId":"AROAEXAMPLE","accountId":"222222222222","userName":"AWSReservedSSO_AdminAccess_3c4d5e6f7a8b9c0d"},"attributes":{"mfaAuthenticated":"true","creationDate":"2026-04-07T14:00:00Z"}}},"requestParameters":{"instancesSet":{"items":[{"instanceId":"i-0a1b2c3d4e5f60001"},{"instanceId":"i-0a1b2c3d4e5f60002"}]}},"responseElements":{"instancesSet":{"items":[{"instanceId":"i-0a1b2c3d4e5f60001","currentState":{"code":32,"name":"shutting-down"},"previousState":{"code":16,"name":"running"}},{"instanceId":"i-0a1b2c3d4e5f60002","currentState":{"code":32,"name":"shutting-down"},"previousState":{"code":16,"name":"running"}}]}}}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::EC2::Instance"), ResourceName: aws.String("i-0a1b2c3d4e5f60001")},
				{ResourceType: aws.String("AWS::EC2::Instance"), ResourceName: aws.String("i-0a1b2c3d4e5f60002")},
			},
		},
		{
			EventId:         aws.String("e-c3d4e5f6"),
			EventName:       aws.String("PutObject"),
			EventTime:       aws.Time(tC),
			EventSource:     aws.String("s3.amazonaws.com"),
			Username:        aws.String("bob"),
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","eventTime":"2026-04-07T14:11:03Z","eventSource":"s3.amazonaws.com","eventName":"PutObject","eventCategory":"Management","eventType":"AwsApiCall","awsRegion":"us-east-1","sourceIPAddress":"198.51.100.42","userAgent":"aws-cli/2.17.9 Python/3.12.4 Darwin/24.1.0","recipientAccountId":"333333333333","eventID":"e-c3d4e5f6","readOnly":false,"errorCode":"AccessDenied","errorMessage":"User: arn:aws:iam::333333333333:user/bob is not authorized to perform: s3:PutObject on resource: arn:aws:s3:::webapp-assets-prod/2026/04/07/app.log because no identity-based policy allows the s3:PutObject action","userIdentity":{"type":"IAMUser","principalId":"AIDAIOSFODNN7BOB1XMP","arn":"arn:aws:iam::333333333333:user/bob","accountId":"333333333333","accessKeyId":"AKIAIOSFODNN7BOB1XMP","userName":"bob"},"requestParameters":{"bucketName":"webapp-assets-prod","key":"2026/04/07/app.log"},"responseElements":null}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::S3::Bucket"), ResourceName: aws.String("webapp-assets-prod")},
			},
		},
		{
			EventId:         aws.String("e-d4e5f6a7"),
			EventName:       aws.String("RotateKey"),
			EventTime:       aws.Time(tD),
			EventSource:     aws.String("kms.amazonaws.com"),
			Username:        nil,
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","eventTime":"2026-04-07T02:00:07Z","eventSource":"kms.amazonaws.com","eventName":"RotateKey","eventCategory":"Management","eventType":"AwsServiceEvent","awsRegion":"us-east-1","sourceIPAddress":"AWS Internal","recipientAccountId":"444444444444","eventID":"e-d4e5f6a7","readOnly":false,"userIdentity":{"type":"AWSService","invokedBy":"kms.amazonaws.com"},"requestParameters":{"keyId":"arn:aws:kms:us-east-1:444444444444:key/2f7e9a5b-8c1d-4e3f-9a0b-1c2d3e4f5a6b","rotationType":"AUTOMATIC","backingKey":true},"responseElements":null}`),
			Resources:       []cloudtrailtypes.Resource{},
		},
		{
			// The one root-account event that is not also a write: verb wins over
			// root in the severity ladder, so a root CreateBucket reports as a
			// modifying call and only a root READ reports as root activity.
			EventId:         aws.String("e-e5f6a7b9"),
			EventName:       aws.String("GetAccountSummary"),
			EventTime:       aws.Time(tE),
			EventSource:     aws.String("iam.amazonaws.com"),
			Username:        nil,
			ReadOnly:        aws.String("true"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","eventTime":"2026-04-07T03:50:11Z","eventSource":"iam.amazonaws.com","eventName":"GetAccountSummary","eventCategory":"Management","eventType":"AwsApiCall","awsRegion":"us-east-1","sourceIPAddress":"203.0.113.17","userAgent":"signin.amazonaws.com","recipientAccountId":"555555555555","eventID":"e-e5f6a7b9","readOnly":true,"userIdentity":{"type":"Root","principalId":"555555555555","arn":"arn:aws:iam::555555555555:root","accountId":"555555555555"},"requestParameters":null,"responseElements":null}`),
			Resources:       []cloudtrailtypes.Resource{},
		},
		{
			EventId:         aws.String("e-e5f6a7b8"),
			EventName:       aws.String("PutBucketPolicy"),
			EventTime:       aws.Time(tE),
			EventSource:     aws.String("s3.amazonaws.com"),
			Username:        nil,
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","eventTime":"2026-04-07T03:42:18Z","eventSource":"s3.amazonaws.com","eventName":"PutBucketPolicy","eventCategory":"Management","eventType":"AwsApiCall","awsRegion":"us-east-1","sourceIPAddress":"203.0.113.17","userAgent":"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Safari/605.1.15","recipientAccountId":"555555555555","eventID":"e-e5f6a7b8","readOnly":false,"userIdentity":{"type":"Root","principalId":"555555555555","arn":"arn:aws:iam::555555555555:root","accountId":"555555555555"},"requestParameters":{"bucketName":"prod-artifacts","policy":"{\"Version\":\"2012-10-17\",\"Statement\":[{\"Effect\":\"Allow\",\"Principal\":\"*\",\"Action\":\"s3:GetObject\",\"Resource\":\"arn:aws:s3:::prod-artifacts/*\"}]}"},"responseElements":null,"resources":[{"ARN":"arn:aws:s3:::prod-artifacts","accountId":"555555555555","type":"AWS::S3::Bucket"}]}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::S3::Bucket"), ResourceName: aws.String("prod-artifacts")},
			},
		},
		{
			EventId:         aws.String("e-f6a7b8c9"),
			EventName:       aws.String("GetObject"),
			EventTime:       aws.Time(tF),
			EventSource:     aws.String("s3.amazonaws.com"),
			Username:        aws.String("eks-checkout-svc-sa"),
			ReadOnly:        aws.String("true"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","eventTime":"2026-04-07T14:20:21Z","eventSource":"s3.amazonaws.com","eventName":"GetObject","eventCategory":"Management","eventType":"AwsApiCall","awsRegion":"eu-west-1","sourceIPAddress":"10.42.3.18","userAgent":"aws-sdk-go-v2/1.30.3","recipientAccountId":"666666666666","eventID":"e-f6a7b8c9","readOnly":true,"vpcEndpointId":"vpce-0abc123def456","userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::666666666666:assumed-role/eks-checkout-svc-sa/1717156821993453824","principalId":"AROAEXAMPLE:1717156821993453824","accountId":"666666666666","sessionContext":{"sessionIssuer":{"type":"Role","arn":"arn:aws:iam::666666666666:role/eks-checkout-svc-sa","principalId":"AROAEXAMPLE","accountId":"666666666666","userName":"eks-checkout-svc-sa"},"attributes":{"mfaAuthenticated":"false","creationDate":"2026-04-07T14:15:00Z"}},"webIdFederationData":{"federatedProvider":"oidc.eks.eu-west-1.amazonaws.com/id/EXAMPLE0D8C"}},"requestParameters":{"bucketName":"checkout-config","key":"prod/config.json"},"responseElements":null,"resources":[{"ARN":"arn:aws:s3:::checkout-config","accountId":"666666666666","type":"AWS::S3::Bucket"}]}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::S3::Bucket"), ResourceName: aws.String("checkout-config")},
			},
		},
		{
			EventId:         aws.String("e-a7b8c9d0"),
			EventName:       aws.String("PutObject"),
			EventTime:       aws.Time(tG),
			EventSource:     aws.String("s3.amazonaws.com"),
			Username:        aws.String("CiBuildRole"),
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","eventTime":"2026-04-07T14:31:55Z","eventSource":"s3.amazonaws.com","eventName":"PutObject","eventCategory":"Management","eventType":"AwsApiCall","awsRegion":"us-east-2","sourceIPAddress":"52.14.88.201","userAgent":"aws-cli/2.17.9","recipientAccountId":"777777777777","eventID":"e-a7b8c9d0","readOnly":false,"userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::888888888888:assumed-role/CiBuildRole/build-4821","principalId":"AROAEXAMPLE:build-4821","accountId":"888888888888","accessKeyId":"ASIAQF3M2N8KCIB1XMPL","sessionContext":{"sessionIssuer":{"type":"Role","arn":"arn:aws:iam::888888888888:role/CiBuildRole","principalId":"AROAEXAMPLE","accountId":"888888888888","userName":"CiBuildRole"},"attributes":{"mfaAuthenticated":"false","creationDate":"2026-04-07T14:25:00Z"}}},"requestParameters":{"bucketName":"shared-artifacts","key":"build-4821.tar.gz"},"responseElements":null,"resources":[{"ARN":"arn:aws:s3:::shared-artifacts","accountId":"888888888888","type":"AWS::S3::Bucket"}]}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::S3::Bucket"), ResourceName: aws.String("shared-artifacts")},
			},
		},
		{
			EventId:         aws.String("e-b8c9d0e1"),
			EventName:       aws.String("RunInstances"),
			EventTime:       aws.Time(tH),
			EventSource:     aws.String("ec2.amazonaws.com"),
			Username:        nil,
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.11","eventTime":"2026-04-07T09:14:00Z","eventSource":"ec2.amazonaws.com","eventName":"RunInstances","eventCategory":"Insight","eventType":"AwsApiCall","awsRegion":"us-east-1","sourceIPAddress":"","recipientAccountId":"999999999999","eventID":"e-b8c9d0e1","readOnly":false,"requestParameters":null,"responseElements":null,"insightDetails":{"state":"Start","insightType":"ApiCallRateInsight","insightContext":{"statistics":{"baseline":{"average":0.24},"insight":{"average":18.70}},"attributions":[{"attribute":"userIdentityArn","insight":["arn:aws:sts::999999999999:assumed-role/DeployRole/ci-41"],"baseline":["arn:aws:sts::999999999999:assumed-role/DeployRole/ci-*"]}]}}}`),
			Resources:       []cloudtrailtypes.Resource{},
		},
		{
			EventId:         aws.String("e-c9d0e1f2"),
			EventName:       aws.String("PutObject"),
			EventTime:       aws.Time(tI),
			EventSource:     aws.String("s3.amazonaws.com"),
			Username:        aws.String("DataPipelineRole"),
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","eventTime":"2026-04-07T14:44:17Z","eventSource":"s3.amazonaws.com","eventName":"PutObject","eventCategory":"NetworkActivity","eventType":"AwsVpceEvent","awsRegion":"eu-central-1","sourceIPAddress":"10.12.4.77","userAgent":"aws-sdk-java/2.25.11","recipientAccountId":"111111111111","eventID":"e-c9d0e1f2","readOnly":false,"errorCode":"VpceAccessDenied","errorMessage":"The VPC endpoint policy denies the s3:PutObject action on arn:aws:s3:::prod-lake/landing/2026/04/07/batch-0719.parquet","vpcEndpointId":"vpce-0ff11223344556677","userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::111111111111:assumed-role/DataPipelineRole/dp-0719","principalId":"AROAEXAMPLE:dp-0719","accountId":"111111111111","sessionContext":{"sessionIssuer":{"type":"Role","arn":"arn:aws:iam::111111111111:role/DataPipelineRole","principalId":"AROAEXAMPLE","accountId":"111111111111","userName":"DataPipelineRole"},"attributes":{"mfaAuthenticated":"false","creationDate":"2026-04-07T14:40:00Z"}}},"requestParameters":{"bucketName":"prod-lake","key":"landing/2026/04/07/batch-0719.parquet"},"responseElements":null,"resources":[{"ARN":"arn:aws:s3:::prod-lake","accountId":"111111111111","type":"AWS::S3::Bucket"}]}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::S3::Bucket"), ResourceName: aws.String("prod-lake")},
			},
		},
		{
			EventId:         aws.String("e-d0e1f2a3"),
			EventName:       aws.String("CreateUser"),
			EventTime:       aws.Time(tJ),
			EventSource:     aws.String("iam.amazonaws.com"),
			Username:        aws.String("alice.johnson"),
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","eventTime":"2026-04-07T15:10:05Z","eventSource":"iam.amazonaws.com","eventName":"CreateUser","eventType":"AwsApiCall","awsRegion":"us-east-1","sourceIPAddress":"203.0.113.10","userAgent":"aws-cli/2.15.0 Python/3.11.8 Darwin/24.3.0 botocore/2.15.0","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","principalId":"AIDAIOSFODNN7EXAMPLE","accountId":"123456789012","userName":"alice.johnson"},"requestParameters":{"userName":"charlie","path":"/"},"responseElements":{"user":{"userId":"AIDAIOSFODNN8EXAMPLE","arn":"arn:aws:iam::123456789012:user/charlie","path":"/","userName":"charlie","createDate":"Apr 7, 2026, 3:10:05 PM"}},"recipientAccountId":"123456789012","eventID":"e-d0e1f2a3"}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::IAM::User"), ResourceName: aws.String("charlie")},
			},
		},
		{
			EventId:         aws.String("e-e1f2a3b4"),
			EventName:       aws.String("AttachUserPolicy"),
			EventTime:       aws.Time(tK),
			EventSource:     aws.String("iam.amazonaws.com"),
			Username:        aws.String("alice.johnson"),
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","eventTime":"2026-04-07T15:12:33Z","eventSource":"iam.amazonaws.com","eventName":"AttachUserPolicy","eventType":"AwsApiCall","awsRegion":"us-east-1","sourceIPAddress":"203.0.113.10","userAgent":"aws-cli/2.15.0 Python/3.11.8 Darwin/24.3.0 botocore/2.15.0","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","principalId":"AIDAIOSFODNN7EXAMPLE","accountId":"123456789012","userName":"alice.johnson"},"requestParameters":{"userName":"bob","policyArn":"arn:aws:iam::aws:policy/AdministratorAccess"},"responseElements":null,"recipientAccountId":"123456789012","eventID":"e-e1f2a3b4"}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::IAM::User"), ResourceName: aws.String("bob")},
				{ResourceType: aws.String("AWS::IAM::ManagedPolicy"), ResourceName: aws.String("arn:aws:iam::aws:policy/AdministratorAccess")},
			},
		},
		{
			EventId:         aws.String("e-f2a3b4c5"),
			EventName:       aws.String("CreateAccessKey"),
			EventTime:       aws.Time(tL),
			EventSource:     aws.String("iam.amazonaws.com"),
			Username:        aws.String("alice.johnson"),
			ReadOnly:        aws.String("false"),
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","eventTime":"2026-04-07T15:14:58Z","eventSource":"iam.amazonaws.com","eventName":"CreateAccessKey","eventType":"AwsApiCall","awsRegion":"us-east-1","sourceIPAddress":"203.0.113.10","userAgent":"aws-cli/2.15.0 Python/3.11.8 Darwin/24.3.0 botocore/2.15.0","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","principalId":"AIDAIOSFODNN7EXAMPLE","accountId":"123456789012","userName":"alice.johnson"},"requestParameters":{"userName":"bob"},"responseElements":{"accessKey":{"accessKeyId":"AKIAIOSFODNN7EXAMPLE","status":"Active","userName":"bob","createDate":"Apr 7, 2026, 3:14:58 PM"}},"recipientAccountId":"123456789012","eventID":"e-f2a3b4c5"}`),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::IAM::User"), ResourceName: aws.String("bob")},
			},
		},
		{
			EventId:     aws.String("evt-lambda-invoke-001"),
			EventName:   aws.String("Invoke"),
			EventSource: aws.String("lambda.amazonaws.com"),
			EventTime:   aws.Time(tM),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::Lambda::Function"), ResourceName: aws.String("process-orders")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","accessKeyId":"AKIAEXAMPLE002","userName":"ci-service-account"},"eventSource":"lambda.amazonaws.com","awsRegion":"us-east-1","eventName":"Invoke","requestParameters":{"functionName":"arn:aws:lambda:us-east-1:123456789012:function:process-orders"}}`),
		},
		{
			EventId:     aws.String("evt-lambda-update-001"),
			EventName:   aws.String("UpdateFunctionCode20150331v2"),
			EventSource: aws.String("lambda.amazonaws.com"),
			EventTime:   aws.Time(tN),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::Lambda::Function"), ResourceName: aws.String("data-pipeline-transform")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","accessKeyId":"AKIAEXAMPLE002","userName":"ci-service-account"},"eventSource":"lambda.amazonaws.com","awsRegion":"us-east-1","eventName":"UpdateFunctionCode20150331v2","requestParameters":{"functionName":"arn:aws:lambda:us-east-1:123456789012:function:data-pipeline-transform"}}`),
		},
		{
			EventId:     aws.String("evt-rds-modify-001"),
			EventName:   aws.String("ModifyDBInstance"),
			EventSource: aws.String("rds.amazonaws.com"),
			EventTime:   aws.Time(tO),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::RDS::DBInstance"), ResourceName: aws.String("prod-api-primary")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"rds.amazonaws.com","awsRegion":"us-east-1","eventName":"ModifyDBInstance","requestParameters":{"dBInstanceIdentifier":"prod-api-primary"}}`),
		},
		{
			EventId:     aws.String("evt-ecs-update-001"),
			EventName:   aws.String("UpdateService"),
			EventSource: aws.String("ecs.amazonaws.com"),
			EventTime:   aws.Time(tP),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::ECS::Cluster"), ResourceName: aws.String("acme-services")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","userName":"ci-service-account"},"eventSource":"ecs.amazonaws.com","awsRegion":"us-east-1","eventName":"UpdateService","requestParameters":{"cluster":"acme-services"}}`),
		},
		{
			EventId:     aws.String("evt-ddb-update-001"),
			EventName:   aws.String("UpdateTable"),
			EventSource: aws.String("dynamodb.amazonaws.com"),
			EventTime:   aws.Time(tQ),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::DynamoDB::Table"), ResourceName: aws.String("acme-orders")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"dynamodb.amazonaws.com","awsRegion":"us-east-1","eventName":"UpdateTable","requestParameters":{"tableName":"acme-orders"}}`),
		},
		// DynamoDB event — orders-prod table.
		// The ct-events related checker matches events whose ResourceName contains
		// the table name "orders-prod". This ensures the pivot resolves ≥ 1.
		{
			EventId:     aws.String("evt-ddb-orders-prod-001"),
			EventName:   aws.String("UpdateContinuousBackups"),
			EventSource: aws.String("dynamodb.amazonaws.com"),
			EventTime:   aws.Time(tQ),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::DynamoDB::Table"), ResourceName: aws.String(OrdersProdID)},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"dynamodb.amazonaws.com","awsRegion":"us-east-1","eventName":"UpdateContinuousBackups","requestParameters":{"tableName":"orders-prod","pointInTimeRecoverySpecification":{"pointInTimeRecoveryEnabled":true}}}`),
		},
		{
			EventId:     aws.String("evt-secrets-get-001"),
			EventName:   aws.String("GetSecretValue"),
			EventSource: aws.String("secretsmanager.amazonaws.com"),
			EventTime:   aws.Time(tR),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("true"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::SecretsManager::Secret"), ResourceName: aws.String("prod/database/primary")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","userName":"ci-service-account"},"eventSource":"secretsmanager.amazonaws.com","awsRegion":"us-east-1","eventName":"GetSecretValue","requestParameters":{"secretId":"arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/database/primary-AbCdEf"},"recipientAccountId":"123456789012"}`),
		},
		{
			EventId:     aws.String(CtEventPathedUserTarget),
			EventName:   aws.String("TagUser"),
			EventSource: aws.String("iam.amazonaws.com"),
			EventTime:   aws.Time(tR),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::IAM::User"), ResourceName: aws.String("ci-service-account")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"iam.amazonaws.com","awsRegion":"us-east-1","eventName":"TagUser","eventID":"` + CtEventPathedUserTarget + `","requestParameters":{"userName":"ci-service-account","tags":[{"key":"team","value":"platform"}]},"recipientAccountId":"123456789012","resources":[{"ARN":"arn:aws:iam::123456789012:user/service-accounts/ci-service-account","accountId":"123456789012","type":"AWS::IAM::User"}]}`),
		},
		{
			EventId:     aws.String("evt-eks-describe-001"),
			EventName:   aws.String("DescribeCluster"),
			EventSource: aws.String("eks.amazonaws.com"),
			EventTime:   aws.Time(tS),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("true"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::EKS::Cluster"), ResourceName: aws.String("acme-prod")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"eks.amazonaws.com","awsRegion":"us-east-1","eventName":"DescribeCluster","requestParameters":{"name":"acme-prod"}}`),
		},
		// prod-dbi-1 events — required for the dbi→ct-events related-panel
		// pivot. ResourceName is the DB instance identifier, which is the
		// dbi row's id (dbi.go).
		{
			EventId:     aws.String("evt-rds-dbi1-modify-001"),
			EventName:   aws.String("ModifyDBInstance"),
			EventSource: aws.String("rds.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 15, 14, 30, 0, 0, time.UTC)),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::RDS::DBInstance"), ResourceName: aws.String("prod-dbi-1")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"rds.amazonaws.com","eventName":"ModifyDBInstance","awsRegion":"us-east-1","requestParameters":{"dBInstanceIdentifier":"prod-dbi-1","dBInstanceClass":"db.r6g.xlarge","applyImmediately":false},"responseElements":{"dBInstanceIdentifier":"prod-dbi-1","dBInstanceStatus":"modifying"},"requestID":"req-rds-mod-001","eventID":"evt-rds-dbi1-modify-001","readOnly":false,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management","resources":[{"ARN":"` + ProdDbiARN + `","accountId":"123456789012","type":"AWS::RDS::DBInstance"}]}`),
		},
		{
			EventId:     aws.String("evt-rds-dbi1-reboot-001"),
			EventName:   aws.String("RebootDBInstance"),
			EventSource: aws.String("rds.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 10, 9, 15, 0, 0, time.UTC)),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::RDS::DBInstance"), ResourceName: aws.String("prod-dbi-1")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"rds.amazonaws.com","eventName":"RebootDBInstance","awsRegion":"us-east-1","requestParameters":{"dBInstanceIdentifier":"prod-dbi-1","forceFailover":false},"responseElements":{"dBInstanceIdentifier":"prod-dbi-1","dBInstanceStatus":"rebooting"},"requestID":"req-rds-reboot-001","eventID":"evt-rds-dbi1-reboot-001","readOnly":false,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management","resources":[{"ARN":"` + ProdDbiARN + `","accountId":"123456789012","type":"AWS::RDS::DBInstance"}]}`),
		},
		// warn-dbi-multi events — required for dbi→ct-events related-panel pivot.
		{
			EventId:     aws.String("evt-rds-warn-multi-modify-001"),
			EventName:   aws.String("ModifyDBInstance"),
			EventSource: aws.String("rds.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 18, 10, 5, 0, 0, time.UTC)),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::RDS::DBInstance"), ResourceName: aws.String(WarnDbiMultiID)},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"rds.amazonaws.com","eventName":"ModifyDBInstance","awsRegion":"us-east-1","requestParameters":{"dBInstanceIdentifier":"warn-dbi-multi","backupRetentionPeriod":0},"responseElements":{"dBInstanceIdentifier":"warn-dbi-multi","dBInstanceStatus":"available"},"requestID":"req-rds-mod-multi-001","eventID":"evt-rds-warn-multi-modify-001","readOnly":false,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management","resources":[{"ARN":"` + WarnDbiMultiARN + `","accountId":"123456789012","type":"AWS::RDS::DBInstance"}]}`),
		},
		// warn-dbi-public-maint events — required for dbi→ct-events related-panel pivot.
		{
			EventId:     aws.String("evt-rds-warn-public-maint-001"),
			EventName:   aws.String("ModifyDBInstance"),
			EventSource: aws.String("rds.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 18, 11, 30, 0, 0, time.UTC)),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::RDS::DBInstance"), ResourceName: aws.String(WarnDbiPublicMaintID)},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"rds.amazonaws.com","eventName":"ModifyDBInstance","awsRegion":"us-east-1","requestParameters":{"dBInstanceIdentifier":"warn-dbi-public-maint","publiclyAccessible":true},"responseElements":{"dBInstanceIdentifier":"warn-dbi-public-maint","dBInstanceStatus":"available"},"requestID":"req-rds-mod-pubmaint-001","eventID":"evt-rds-warn-public-maint-001","readOnly":false,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management","resources":[{"ARN":"` + WarnDbiPublicMaintARN + `","accountId":"123456789012","type":"AWS::RDS::DBInstance"}]}`),
		},
		{
			EventId:     aws.String("evt-cfn-update-001"),
			EventName:   aws.String("UpdateStack"),
			EventSource: aws.String("cloudformation.amazonaws.com"),
			EventTime:   aws.Time(tT),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::CloudFormation::Stack"), ResourceName: aws.String("acme-vpc-stack")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","userName":"ci-service-account"},"eventSource":"cloudformation.amazonaws.com","awsRegion":"us-east-1","eventName":"UpdateStack","requestParameters":{"stackName":"acme-vpc-stack"}}`),
		},
		// acme-warehouse Redshift events — required for redshift→ct-events related-panel pivot.
		// ResourceName matches AcmeWarehouseID so checkRedshiftCTEvents can filter by
		// fields["resource_name"] == res.ID (the cluster identifier).
		{
			EventId:     aws.String("evt-redshift-warehouse-001"),
			EventName:   aws.String("ModifyCluster"),
			EventSource: aws.String("redshift.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 15, 10, 30, 0, 0, time.UTC)),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::Redshift::Cluster"), ResourceName: aws.String(AcmeWarehouseID)},
			},
			CloudTrailEvent: aws.String(fmt.Sprintf(
				`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","userName":"ci-service-account"},"eventSource":"redshift.amazonaws.com","awsRegion":"us-east-1","eventName":"ModifyCluster","requestParameters":{"clusterIdentifier":%q,"numberOfNodes":4}}`,
				AcmeWarehouseID,
			)),
		},
		{
			EventId:     aws.String("evt-redshift-warehouse-002"),
			EventName:   aws.String("RebootCluster"),
			EventSource: aws.String("redshift.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 10, 8, 0, 0, 0, time.UTC)),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::Redshift::Cluster"), ResourceName: aws.String(AcmeWarehouseID)},
			},
			CloudTrailEvent: aws.String(fmt.Sprintf(
				`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","userName":"ci-service-account"},"eventSource":"redshift.amazonaws.com","awsRegion":"us-east-1","eventName":"RebootCluster","requestParameters":{"clusterIdentifier":%q}}`,
				AcmeWarehouseID,
			)),
		},
		// prod-redis-sessions events — required for the redis→ct-events
		// related-panel pivot. ResourceName is ProdRedisID, the replication
		// group id the redis row carries. Username is ci-service-account,
		// an IAM user of iam.go.
		{
			EventId:     aws.String("evt-redis-modify-001"),
			EventName:   aws.String("ModifyReplicationGroup"),
			EventSource: aws.String("elasticache.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 18, 11, 30, 0, 0, time.UTC)),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::ElastiCache::ReplicationGroup"), ResourceName: aws.String(ProdRedisID)},
			},
			// CloudTrailEvent JSON body derives replicationGroupId from ProdRedisID so
			// the inner JSON stays in sync with Resources[0].ResourceName if the const
			// value is ever renamed.
			CloudTrailEvent: aws.String(fmt.Sprintf(
				`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","userName":"ci-service-account"},"eventSource":"elasticache.amazonaws.com","awsRegion":"us-east-1","eventName":"ModifyReplicationGroup","requestParameters":{"replicationGroupId":%q,"automaticFailoverEnabled":true}}`,
				ProdRedisID,
			)),
		},
		// api-gateway ECS service events — required for the ecs-svc→ct-events
		// related-panel pivot. ResourceName is the service name (ecs.go).
		{
			EventId:     aws.String("evt-ecs-svc-api-gateway-update-001"),
			EventName:   aws.String("UpdateService"),
			EventSource: aws.String("ecs.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 17, 15, 0, 0, 0, time.UTC)),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::ECS::Service"), ResourceName: aws.String("api-gateway")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","userName":"ci-service-account"},"eventSource":"ecs.amazonaws.com","awsRegion":"us-east-1","eventName":"UpdateService","requestParameters":{"service":"api-gateway","cluster":"acme-services","desiredCount":4}}`),
		},
		// The same service name in another cluster: an UpdateService of the
		// acme-batch log-aggregator, which the acme-staging service of that
		// name did not do. CloudTrail's ResourceName is the bare service
		// name for both.
		{
			EventId:     aws.String("evt-ecs-svc-log-aggregator-batch-update-001"),
			EventName:   aws.String("UpdateService"),
			EventSource: aws.String("ecs.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 18, 9, 30, 0, 0, time.UTC)),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::ECS::Service"), ResourceName: aws.String(ECSServiceInTwoClusters)},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","userName":"ci-service-account"},"eventSource":"ecs.amazonaws.com","awsRegion":"us-east-1","eventName":"UpdateService","requestParameters":{"service":"` + ECSServiceInTwoClusters + `","cluster":"arn:aws:ecs:us-east-1:123456789012:cluster/acme-batch","desiredCount":2}}`),
		},
		// api-gateway ECS task events — required for the ecs-task→ct-events
		// related-panel pivot. ResourceName is the task id (ecs.go).
		{
			EventId:     aws.String("evt-ecs-task-api-gateway-stop-001"),
			EventName:   aws.String("StopTask"),
			EventSource: aws.String("ecs.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 3, 20, 8, 30, 0, 0, time.UTC)),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::ECS::Task"), ResourceName: aws.String("a1b2c3d4e5f6a1b2c3d4e5f6")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","userName":"ci-service-account"},"eventSource":"ecs.amazonaws.com","awsRegion":"us-east-1","eventName":"StopTask","requestParameters":{"task":"a1b2c3d4e5f6a1b2c3d4e5f6","cluster":"acme-services"}}`),
		},
		// acme-docdb-prod events — required for the dbc→ct-events
		// related-panel pivot. ResourceName is ProdDbcID, the cluster
		// identifier the dbc row carries.
		{
			EventId:     aws.String("evt-docdb-prod-modify-001"),
			EventName:   aws.String("ModifyDBCluster"),
			EventSource: aws.String("rds.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 16, 9, 0, 0, 0, time.UTC)),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::RDS::DBCluster"), ResourceName: aws.String(ProdDbcID)},
			},
			CloudTrailEvent: aws.String(fmt.Sprintf(
				`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"rds.amazonaws.com","awsRegion":"us-east-1","eventName":"ModifyDBCluster","requestParameters":{"dBClusterIdentifier":%q,"backupRetentionPeriod":7}}`,
				ProdDbcID,
			)),
		},
		// rds:acme-docdb-prod-2026-03-20 events — required for dbc-snap→ct-events
		// related-panel pivot. ResourceName matches ProdDBCSnapDocDBID
		// (DBClusterSnapshotIdentifier).
		{
			EventId:     aws.String("evt-docdb-snap-prod-create-001"),
			EventName:   aws.String("CreateDBClusterSnapshot"),
			EventSource: aws.String("rds.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 3, 20, 4, 0, 0, 0, time.UTC)),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::RDS::DBClusterSnapshot"), ResourceName: aws.String(ProdDBCSnapDocDBID)},
			},
			CloudTrailEvent: aws.String(fmt.Sprintf(
				`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","userName":"ci-service-account"},"eventSource":"rds.amazonaws.com","awsRegion":"us-east-1","eventName":"CreateDBClusterSnapshot","requestParameters":{"dBClusterSnapshotIdentifier":%q,"dBClusterIdentifier":%q}}`,
				ProdDBCSnapDocDBID, ProdDbcID,
			)),
		},
		// rds:prod-dbi-1-2026-04-15 events — required for dbi-snap→ct-events
		// related-panel pivot. ResourceName matches ProdDBISnapID
		// (DBSnapshotIdentifier).
		{
			EventId:     aws.String("evt-dbi-snap-prod-create-001"),
			EventName:   aws.String("CreateDBSnapshot"),
			EventSource: aws.String("rds.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 15, 4, 0, 0, 0, time.UTC)),
			Username:    aws.String("ci-service-account"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::RDS::DBSnapshot"), ResourceName: aws.String(ProdDBISnapID)},
			},
			CloudTrailEvent: aws.String(fmt.Sprintf(
				`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/ci-service-account","accountId":"123456789012","userName":"ci-service-account"},"eventSource":"rds.amazonaws.com","awsRegion":"us-east-1","eventName":"CreateDBSnapshot","requestParameters":{"dBSnapshotIdentifier":%q,"dBInstanceIdentifier":"prod-dbi-1"}}`,
				ProdDBISnapID,
			)),
		},
		// Route 53 and CloudFront record their events in us-east-1 whatever
		// Region the operator is browsing, so these two are what makes that
		// routing visible on a screen.
		{
			EventId:     aws.String("evt-r53-recordset-change-001"),
			EventName:   aws.String("ChangeResourceRecordSets"),
			EventSource: aws.String("route53.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 18, 9, 5, 0, 0, time.UTC)),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::Route53::HostedZone"), ResourceName: aws.String(PublicZoneID)},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"route53.amazonaws.com","eventName":"ChangeResourceRecordSets","awsRegion":"us-east-1","recipientAccountId":"123456789012","eventType":"AwsApiCall","eventCategory":"Management","requestParameters":{"hostedZoneId":"` + PublicZoneID + `"}}`),
		},
		{
			EventId:     aws.String("evt-cf-distribution-update-001"),
			EventName:   aws.String("UpdateDistribution"),
			EventSource: aws.String("cloudfront.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 18, 9, 30, 0, 0, time.UTC)),
			Username:    aws.String("acme-ci-deploy-role"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::CloudFront::Distribution"), ResourceName: aws.String(PublicDistributionARN)},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::123456789012:assumed-role/acme-ci-deploy-role/cdn-142","accountId":"123456789012","sessionContext":{"sessionIssuer":{"type":"Role","principalId":"AROAEXAMPLE777777777","arn":"arn:aws:iam::123456789012:role/acme-ci-deploy-role","accountId":"123456789012","userName":"acme-ci-deploy-role"},"attributes":{"mfaAuthenticated":"false","creationDate":"2026-03-22T03:00:00Z"}}},"eventSource":"cloudfront.amazonaws.com","eventName":"UpdateDistribution","awsRegion":"us-east-1","recipientAccountId":"123456789012","eventType":"AwsApiCall","eventCategory":"Management"}`),
		},
		// acme/api-service push event — required for the ecr:ct-events
		// related-panel pivot. ECR records a repository by its ARN (ecr.go).
		{
			EventId:     aws.String("evt-ecr-api-service-push-001"),
			EventName:   aws.String("PutImage"),
			EventSource: aws.String("ecr.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 3, 22, 3, 20, 0, 0, time.UTC)),
			Username:    aws.String("acme-ci-deploy-role"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::ECR::Repository"), ResourceName: aws.String("arn:aws:ecr:us-east-1:123456789012:repository/acme/api-service")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::123456789012:assumed-role/acme-ci-deploy-role/build-142","accountId":"123456789012","sessionContext":{"sessionIssuer":{"type":"Role","principalId":"AROAEXAMPLE777777777","arn":"arn:aws:iam::123456789012:role/acme-ci-deploy-role","accountId":"123456789012","userName":"acme-ci-deploy-role"},"attributes":{"mfaAuthenticated":"false","creationDate":"2026-03-22T03:00:00Z"}}},"eventSource":"ecr.amazonaws.com","awsRegion":"us-east-1","eventName":"PutImage","requestParameters":{"repositoryName":"acme/api-service","imageTag":"v2.5.1"}}`),
		},
		// data-pipeline-transform update event — required for ct-events:lambda
		// related-panel pivot. ResourceName matches the lambda.go function name.
		{
			EventId:     aws.String("evt-lambda-data-pipeline-update-001"),
			EventName:   aws.String("UpdateFunctionConfiguration"),
			EventSource: aws.String("lambda.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 5, 10, 0, 0, 0, time.UTC)),
			Username:    aws.String("acme-ci-deploy-role"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::Lambda::Function"), ResourceName: aws.String("data-pipeline-transform")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::123456789012:assumed-role/acme-ci-deploy-role/deploy-887","accountId":"123456789012","sessionContext":{"sessionIssuer":{"type":"Role","principalId":"AROAEXAMPLE777777777","arn":"arn:aws:iam::123456789012:role/acme-ci-deploy-role","accountId":"123456789012","userName":"acme-ci-deploy-role"},"attributes":{"mfaAuthenticated":"false","creationDate":"2026-03-22T03:00:00Z"}}},"eventSource":"lambda.amazonaws.com","awsRegion":"us-east-1","eventName":"UpdateFunctionConfiguration","requestParameters":{"functionName":"data-pipeline-transform"},"recipientAccountId":"123456789012","resources":[{"ARN":"arn:aws:lambda:us-east-1:123456789012:function:data-pipeline-transform","accountId":"123456789012","type":"AWS::Lambda::Function"}]}`),
		},
		// rds!db-prod-dbi-1-ABCDEF rotation event — required for
		// ct-events:secrets related-panel pivot.
		{
			EventId:     aws.String("evt-secrets-prod-dbi-rotate-001"),
			EventName:   aws.String("RotateSecret"),
			EventSource: aws.String("secretsmanager.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 8, 3, 0, 0, 0, time.UTC)),
			Username:    aws.String("acme-rds-monitoring"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::SecretsManager::Secret"), ResourceName: aws.String("rds!db-prod-dbi-1-ABCDEF")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"AWSService","invokedBy":"secretsmanager.amazonaws.com"},"eventSource":"secretsmanager.amazonaws.com","awsRegion":"us-east-1","eventName":"RotateSecret","requestParameters":{"secretId":"rds!db-prod-dbi-1-ABCDEF"}}`),
		},
		// acme-web-alb-sg ingress-rule change — required for ct-events:sg
		// related-panel pivot. ResourceName matches fixtProdWebALBSGID (ec2.go).
		{
			EventId:     aws.String("evt-sg-web-alb-authorize-001"),
			EventName:   aws.String("AuthorizeSecurityGroupIngress"),
			EventSource: aws.String("ec2.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 9, 15, 0, 0, 0, time.UTC)),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::EC2::SecurityGroup"), ResourceName: aws.String("sg-0aaa111111111111a")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"ec2.amazonaws.com","awsRegion":"us-east-1","eventName":"AuthorizeSecurityGroupIngress","requestParameters":{"groupId":"sg-0aaa111111111111a"},"recipientAccountId":"123456789012","resources":[{"ARN":"arn:aws:ec2:us-east-1:123456789012:security-group/sg-0aaa111111111111a","accountId":"123456789012","type":"AWS::EC2::SecurityGroup"}]}`),
		},
		// acme-management-trail config-change event — required for
		// ct-events:trail related-panel pivot (meta: trail auditing trail changes).
		{
			EventId:     aws.String("evt-trail-management-update-001"),
			EventName:   aws.String("UpdateTrail"),
			EventSource: aws.String("cloudtrail.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 11, 8, 0, 0, 0, time.UTC)),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::CloudTrail::Trail"), ResourceName: aws.String("acme-management-trail")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"cloudtrail.amazonaws.com","awsRegion":"us-east-1","eventName":"UpdateTrail","requestParameters":{"name":"acme-management-trail"}}`),
		},
		// prod-s3-endpoint policy-change event — required for ct-events:vpce
		// related-panel pivot. vpcEndpointId matches vpce-0aaa111111111111a (ec2.go).
		{
			EventId:     aws.String("evt-vpce-s3-endpoint-modify-001"),
			EventName:   aws.String("ModifyVpcEndpoint"),
			EventSource: aws.String("ec2.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 12, 13, 0, 0, 0, time.UTC)),
			Username:    aws.String("acme-ci-deploy-role"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::EC2::VPCEndpoint"), ResourceName: aws.String("vpce-0aaa111111111111a")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::123456789012:assumed-role/acme-ci-deploy-role/net-change-221","accountId":"123456789012","sessionContext":{"sessionIssuer":{"type":"Role","principalId":"AROAEXAMPLE777777777","arn":"arn:aws:iam::123456789012:role/acme-ci-deploy-role","accountId":"123456789012","userName":"acme-ci-deploy-role"},"attributes":{"mfaAuthenticated":"false","creationDate":"2026-03-22T03:00:00Z"}}},"eventSource":"ec2.amazonaws.com","awsRegion":"us-east-1","eventName":"ModifyVpcEndpoint","vpcEndpointId":"vpce-0aaa111111111111a","requestParameters":{"vpcEndpointId":"vpce-0aaa111111111111a"}}`),
		},
		// acme-vpc-stack update event — required for ct-events:cfn related-panel
		// pivot. ResourceName matches acme-vpc-stack (cfn.go).
		{
			EventId:     aws.String("evt-cfn-vpc-stack-update-001"),
			EventName:   aws.String("UpdateStack"),
			EventSource: aws.String("cloudformation.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 13, 9, 0, 0, 0, time.UTC)),
			Username:    aws.String("acme-ci-deploy-role"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::CloudFormation::Stack"), ResourceName: aws.String("acme-vpc-stack")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"AssumedRole","arn":"arn:aws:sts::123456789012:assumed-role/acme-ci-deploy-role/infra-change-055","accountId":"123456789012","sessionContext":{"sessionIssuer":{"type":"Role","principalId":"AROAEXAMPLE777777777","arn":"arn:aws:iam::123456789012:role/acme-ci-deploy-role","accountId":"123456789012","userName":"acme-ci-deploy-role"},"attributes":{"mfaAuthenticated":"false","creationDate":"2026-03-22T03:00:00Z"}}},"eventSource":"cloudformation.amazonaws.com","awsRegion":"us-east-1","eventName":"UpdateStack","requestParameters":{"stackName":"acme-vpc-stack"}}`),
		},
		// disk-space-warning alarm config-change event — required for the
		// alarm→ct-events related-panel pivot. ResourceName is the alarm name
		// (cloudwatch.go).
		{
			EventId:     aws.String("evt-alarm-disk-space-put-001"),
			EventName:   aws.String("PutMetricAlarm"),
			EventSource: aws.String("monitoring.amazonaws.com"),
			EventTime:   aws.Time(time.Date(2026, 4, 14, 10, 0, 0, 0, time.UTC)),
			Username:    aws.String("alice.johnson"),
			ReadOnly:    aws.String("false"),
			Resources: []cloudtrailtypes.Resource{
				{ResourceType: aws.String("AWS::CloudWatch::Alarm"), ResourceName: aws.String("disk-space-warning")},
			},
			CloudTrailEvent: aws.String(`{"eventVersion":"1.08","userIdentity":{"type":"IAMUser","arn":"arn:aws:iam::123456789012:user/alice.johnson","accountId":"123456789012","userName":"alice.johnson"},"eventSource":"monitoring.amazonaws.com","awsRegion":"us-east-1","eventName":"PutMetricAlarm","requestParameters":{"alarmName":"disk-space-warning"}}`),
		},
	}
}

// Trails carrying the trail posture findings. Each names the ONE demo trail
// that carries its finding; every other trail is set to the healthy value for
// that condition.
const (
	// TrailNoCWLogs is the trail delivering to S3 only.
	TrailNoCWLogs = "acme-s3-only-trail"

	// TrailNoKMS is the trail whose log files carry no KMS key.
	TrailNoKMS = "acme-unencrypted-trail"

	// TrailLogBucketPublic is the trail delivering to fixtures.S3BucketPublic,
	// the bucket the s3 enricher reports as public by policy.
	TrailLogBucketPublic = "acme-public-bucket-trail"

	// TrailLogBucketNoLogging is the trail delivering to the bucket the s3
	// enricher reports as having no access logging.
	TrailLogBucketNoLogging = "acme-unlogged-bucket-trail"
)

func init() {
	Register(Pin{ShortName: "trail", Rows: 14, Issues: 3, CoverageGaps: []string{"dim"}})
	// healthy: colorCTEvents (core/aws/catalog_monitoring.go) colors only
	// ct-danger→Broken and ct-attention→Warning and defaults everything else
	// to Dim, so Healthy is not a return value of this classifier.
	Register(Pin{ShortName: "ct-events", Rows: 57, Issues: 0, CoverageGaps: []string{"healthy"}})
}
