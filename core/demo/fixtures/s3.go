// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package fixtures provides S3 fixture data for the S3 fake.
package fixtures

import (
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	s3controltypes "github.com/aws/aws-sdk-go-v2/service/s3control/types"
)

// Exported constants — referenced by sibling fixture files and tests.
const (
	// HealthyBucketName is the graph-root bucket.
	HealthyBucketName = "a9s-demo-healthy"
	// HealthyBucketARN is the ARN for the healthy bucket.
	HealthyBucketARN = "arn:aws:s3:::a9s-demo-healthy"

	// S3OtherRegionBucketName lives in eu-west-1. acme-dev-sporadic names it,
	// but a backup plan backs up only buckets in its own Region.
	S3OtherRegionBucketName = "acme-disaster-recovery"
	S3OtherRegionBucketARN  = "arn:aws:s3:::" + S3OtherRegionBucketName

	// PartnerSharedBucketName is a bucket in ANOTHER account. It is
	// deliberately absent from Buckets — ListBuckets returns only this
	// account's — and present in CrossAccountBuckets, so HeadBucket confirms
	// it exists: absence from the list is not deletion.
	PartnerSharedBucketName = "partner-shared-assets"
	// CFAssetsBucketName and CFLegacyAssetsBucketName are the asset buckets
	// of distributions with no config fixture, kept in another account like
	// PartnerSharedBucketName, so their origins exist whether a9s reads them
	// from the config or from the list row.
	CFAssetsBucketName       = "acme-webapp-assets-prod"
	CFLegacyAssetsBucketName = "acme-legacy-assets"
	// LogsBucketName is the access-log target bucket for the healthy bucket.
	LogsBucketName = "a9s-demo-logs"
	// S3NotifierLambdaName is the Lambda function notified by the healthy bucket.
	S3NotifierLambdaName = "a9s-demo-s3-notifier"
	// S3EventsTopicName is the SNS topic for healthy-bucket notifications.
	S3EventsTopicName = "a9s-demo-s3-events"
	// S3DLQueueName is the SQS dead-letter queue for the healthy bucket.
	S3DLQueueName = "a9s-demo-s3-dlq"
	// S3BucketKMSKeyID is the bare KMS key ID used to encrypt the healthy
	// bucket; a key ID is a UUID, the shape the kms resolver accepts while
	// the key list is not loaded.
	S3BucketKMSKeyID = "9c8b7a6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d"
	// S3CFNStackName is the CloudFormation stack that owns the healthy bucket.
	S3CFNStackName = "a9s-demo-stack"
	// ManagedKeyBucketName is encrypted with the AWS-managed `aws/s3` default
	// key, reported by GetBucketEncryption as the alias ARN
	// "arn:aws:kms:...:alias/aws/s3". Its KMS row counts the key the alias
	// names (AWSManagedS3KeyID in kms.go), which is not a kms list row.
	ManagedKeyBucketName = "a9s-demo-managed-kms"
	// AWSManagedS3KeyAlias is the account's default S3-managed key alias.
	AWSManagedS3KeyAlias = "alias/aws/s3"

	// One carrier bucket per EnrichS3Posture condition. Every other bucket in
	// the fixture set is healthy for all six, so the demo bench shows exactly
	// one row per finding.

	// S3BucketPublic is the bucket AWS reports as public by policy.
	S3BucketPublic = "acme-public-datasets"
	// S3BucketPublicByACL is the bucket whose access control list grants
	// AllUsers read, with no policy and no public access block of its own.
	// The account's block ignores public ACLs (S3AccountBlock), so the grant
	// reaches nobody and the bucket is not public; it doubles as the no-PAB
	// bucket, whose effective block still leaves the two policy settings off.
	S3BucketPublicByACL = "a9s-demo-nopab"
	// S3BucketAccountCompletesBlock is the bucket whose own block leaves
	// IgnorePublicAcls off, which the account's block sets, so its effective
	// block is complete and it carries no finding.
	S3BucketAccountCompletesBlock = "acme-config-backup"
	// S3BucketVersioningOff is the bucket that has never had versioning enabled.
	S3BucketVersioningOff = "acme-versioning-off"
	// S3BucketMFADeleteOff has versioning enabled but MFA delete disabled.
	S3BucketMFADeleteOff = "acme-mfa-delete-off"
	// S3BucketAccessLoggingOff is the bucket with no server access logging.
	S3BucketAccessLoggingOff = "acme-no-access-logs"
	// S3BucketNoLifecycle is the bucket with no enabled lifecycle rule.
	S3BucketNoLifecycle = "acme-no-lifecycle"
	// S3BucketNoObjectLock is the bucket with object lock not enabled.
	S3BucketNoObjectLock = "acme-no-object-lock"
)

// S3AccountBlock is the demo account's S3 public access block, served by
// S3 Control GetPublicAccessBlock: public ACLs ignored and nothing else, so
// a public bucket policy stays public and a bucket's own missing
// BlockPublicAcls stays missing.
var S3AccountBlock = s3controltypes.PublicAccessBlockConfiguration{
	BlockPublicAcls:       aws.Bool(false),
	IgnorePublicAcls:      aws.Bool(true),
	BlockPublicPolicy:     aws.Bool(false),
	RestrictPublicBuckets: aws.Bool(false),
}

// S3Fixtures holds all S3 domain objects served by the fake.
type S3Fixtures struct {
	// Buckets is the full list of buckets returned by ListBuckets.
	Buckets []s3types.Bucket
	// NotificationConfigs maps bucket names to their notification configuration.
	// Buckets not in this map return an empty notification config.
	NotificationConfigs map[string]*s3.GetBucketNotificationConfigurationOutput
	// PublicAccessBlockConfigs maps bucket names to their PAB configuration output.
	// A nil value means return NoSuchPublicAccessBlockConfiguration.
	// A missing key means return an empty (all-nil-flags) PAB output.
	PublicAccessBlockConfigs map[string]*s3.GetPublicAccessBlockOutput
	// EncryptionConfigs maps bucket names to their encryption configuration output.
	// A missing key means return ServerSideEncryptionConfigurationNotFoundError.
	EncryptionConfigs map[string]*s3.GetBucketEncryptionOutput
	// LoggingConfigs maps bucket names to their logging configuration output.
	// A missing key means return an empty (no logging) output.
	LoggingConfigs map[string]*s3.GetBucketLoggingOutput
	// TaggingConfigs maps bucket names to their tagging configuration output.
	// A missing key means return NoSuchTagSet.
	TaggingConfigs map[string]*s3.GetBucketTaggingOutput
	// BucketPolicies maps bucket names to their resource-policy JSON.
	// A missing key or empty value means return NoSuchBucketPolicy.
	// Used by the s3→role pivot (checkS3Role parses Statement[].Principal.AWS).
	BucketPolicies map[string]string
	// CORSConfigs maps bucket names to their CORS rules (for GetBucketCors).
	// A missing key means return NoSuchCORSConfiguration.
	CORSConfigs map[string][]s3types.CORSRule
	// LifecycleConfigs maps bucket names to their lifecycle rules (for
	// GetBucketLifecycleConfiguration). A missing key means return
	// NoSuchLifecycleConfiguration.
	LifecycleConfigs map[string][]s3types.LifecycleRule
	// PolicyStatuses maps bucket names to the verdict GetBucketPolicyStatus
	// returns. A missing key means not public.
	PolicyStatuses map[string]*s3.GetBucketPolicyStatusOutput
	// BucketACLs maps bucket names to the grants GetBucketAcl returns beyond
	// the owner's own FULL_CONTROL. A missing key means the default ACL, which
	// grants nobody but the owner.
	BucketACLs map[string][]s3types.Grant
	// VersioningConfigs maps bucket names to their versioning state. A missing
	// key means versioning and MFA delete are both enabled.
	VersioningConfigs map[string]*s3.GetBucketVersioningOutput
	// ObjectLockConfigs maps bucket names to their object lock configuration.
	// A missing key means object lock is enabled; a nil value means the fake
	// returns ObjectLockConfigurationNotFoundError.
	ObjectLockConfigs map[string]*s3.GetObjectLockConfigurationOutput
	// Objects maps bucket name → prefix → slice of S3 objects at that prefix level.
	Objects map[string]map[string][]s3types.Object
	// CommonPrefixes maps bucket name → prefix → slice of common prefixes (folders).
	CommonPrefixes map[string]map[string][]s3types.CommonPrefix
	// CrossAccountBuckets names buckets that exist in another account. They
	// are absent from Buckets, because ListBuckets returns only this
	// account's, but HeadBucket still confirms them: AWS answers about the
	// bucket's existence before it answers about this caller's access.
	CrossAccountBuckets map[string]bool
}

// mustTime parses an RFC3339 timestamp or panics.
func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic("fixtures/s3: invalid time: " + s)
	}
	return t
}

// NewS3Fixtures builds and returns a fully-populated S3Fixtures struct
// with deterministic demo data.
var sharedS3Fixtures = shared(func() *S3Fixtures {
	f := &S3Fixtures{
		NotificationConfigs:      buildS3NotificationConfigs(),
		PublicAccessBlockConfigs: buildS3PublicAccessBlockConfigs(),
		EncryptionConfigs:        buildS3EncryptionConfigs(),
		TaggingConfigs:           buildS3TaggingConfigs(),
		BucketPolicies:           buildS3BucketPolicies(),
		CORSConfigs:              buildS3CORSConfigs(),
		PolicyStatuses:           buildS3PolicyStatuses(),
		BucketACLs:               buildS3BucketACLs(),
		VersioningConfigs:        buildS3VersioningConfigs(),
		ObjectLockConfigs:        buildS3ObjectLockConfigs(),
		Objects:                  buildS3Objects(),
		CommonPrefixes:           buildS3CommonPrefixes(),
		CrossAccountBuckets:      map[string]bool{PartnerSharedBucketName: true, CFAssetsBucketName: true, CFLegacyAssetsBucketName: true},
	}
	f.Buckets = buildS3Buckets()
	// Access logging and lifecycle rules are healthy for every bucket except
	// the one carrying each finding: EnrichS3Posture reports their absence, so leaving
	// the rest of the fixture set unconfigured would light up the whole list.
	f.LoggingConfigs = buildS3LoggingConfigs(f.Buckets)
	f.LifecycleConfigs = buildS3LifecycleConfigs(f.Buckets)
	return f
})

func NewS3Fixtures() *S3Fixtures {
	return sharedS3Fixtures()
}

var s3NamePool = []string{
	"acme-logs-archive", "acme-static-assets-staging",
	"acme-data-lake-raw", "acme-etl-temp",
	"acme-model-artifacts", "acme-config-backup",
	"acme-user-uploads-prod", "acme-reports-output",
	"acme-compliance-audit", "acme-container-images-cache",
	"acme-disaster-recovery", "acme-api-docs-static",
	"acme-lambda-artifacts", "acme-athena-results",
	"acme-redshift-unload", "acme-cdn-origin",
}

func buildS3Buckets() []s3types.Bucket {
	// Graph-root and issue-variant buckets.
	specBuckets := []struct {
		name, arn, region, created string
	}{
		// Healthy: full PAB, KMS encryption, S3 access logging, CFN stack tag, notifications.
		{HealthyBucketName, HealthyBucketARN, "us-east-1", "2025-01-10T10:00:00+00:00"},
		// Logs target: plain access-log destination bucket (no issues).
		{LogsBucketName, "arn:aws:s3:::" + LogsBucketName, "us-east-1", "2025-01-10T10:05:00+00:00"},
		// Warning: no bucket-level PAB configured; the account's leaves the policy settings off.
		{S3BucketPublicByACL, "arn:aws:s3:::" + S3BucketPublicByACL, "us-east-1", "2025-02-01T12:00:00+00:00"},
		// Warning: PAB partial — BlockPublicAcls=false, others true.
		{"a9s-demo-partial-pab", "arn:aws:s3:::a9s-demo-partial-pab", "us-east-1", "2025-03-15T09:00:00+00:00"},
		// Warning: PAB multi-false — BlockPublicAcls=false AND BlockPublicPolicy=false.
		{"a9s-demo-multifail-pab", "arn:aws:s3:::a9s-demo-multifail-pab", "us-east-1", "2025-04-20T14:00:00+00:00"},
		// Informational: GetPublicAccessBlock returns nil config (no error).
		{"a9s-demo-nilcfg", "arn:aws:s3:::a9s-demo-nilcfg", "us-east-1", "2025-05-05T11:00:00+00:00"},
		// SES inbound mail bucket: receives mail via SES v1 receipt rule (checkSESS3 pivot).
		{SESInboundBucketName, "arn:aws:s3:::" + SESInboundBucketName, "us-east-1", "2025-04-01T07:00:00+00:00"},
		// Redshift audit bucket — required for redshift→s3 related-panel pivot.
		// acme-reporting cluster has S3-logging enabled with destination = RedshiftAuditBucket.
		// DescribeLoggingStatus for acme-reporting returns BucketName=RedshiftAuditBucket.
		{RedshiftAuditBucket, "arn:aws:s3:::" + RedshiftAuditBucket, "us-east-1", "2025-07-22T14:00:00+00:00"},
		// Healthy: encrypted with the AWS-managed `aws/s3` key reported as a
		// full alias ARN — the shape a naive last-"/" split gets wrong
		// (checkS3KMS / kmsKeyIDFromField).
		{ManagedKeyBucketName, "arn:aws:s3:::" + ManagedKeyBucketName, "us-east-1", "2025-08-01T09:00:00+00:00"},
		{S3BucketPublic, "arn:aws:s3:::" + S3BucketPublic, "us-east-1", "2025-02-14T08:00:00+00:00"},
		{S3BucketVersioningOff, "arn:aws:s3:::" + S3BucketVersioningOff, "us-east-1", "2025-02-15T08:00:00+00:00"},
		{S3BucketMFADeleteOff, "arn:aws:s3:::" + S3BucketMFADeleteOff, "us-east-1", "2025-02-16T08:00:00+00:00"},
		{S3BucketAccessLoggingOff, "arn:aws:s3:::" + S3BucketAccessLoggingOff, "us-east-1", "2025-02-17T08:00:00+00:00"},
		{S3BucketNoLifecycle, "arn:aws:s3:::" + S3BucketNoLifecycle, "us-east-1", "2025-02-18T08:00:00+00:00"},
		{S3BucketNoObjectLock, "arn:aws:s3:::" + S3BucketNoObjectLock, "us-east-1", "2025-02-19T08:00:00+00:00"},
	}

	// Named buckets with objects.
	namedBuckets := []struct {
		name, arn, region, created string
	}{
		{"data-pipeline-logs", "arn:aws:s3:::data-pipeline-logs", "us-east-1", "2025-01-15T09:23:41+00:00"},
		{"webapp-assets-prod", "arn:aws:s3:::webapp-assets-prod", "us-east-1", "2025-03-22T14:07:19+00:00"},
		{"ml-training-data", "arn:aws:s3:::ml-training-data", "us-east-1", "2025-06-10T08:45:33+00:00"},
		{"terraform-state-prod", "arn:aws:s3:::terraform-state-prod", "us-east-1", "2024-11-02T16:30:12+00:00"},
		{"cloudtrail-audit-logs", "arn:aws:s3:::cloudtrail-audit-logs", "us-east-1", "2024-08-19T11:12:05+00:00"},
		{"backup-db-snapshots", "arn:aws:s3:::backup-db-snapshots", "us-east-1", "2025-09-01T07:55:28+00:00"},
	}

	// CT-event cross-reference buckets.
	ctBuckets := []struct{ name, created string }{
		{"prod-logs", "2025-02-10T08:00:00+00:00"},
		{"prod-artifacts", "2025-03-15T10:30:00+00:00"},
		{"checkout-config", "2025-05-20T14:00:00+00:00"},
		{"shared-artifacts", "2025-04-01T09:15:00+00:00"},
		{"prod-lake", "2025-01-25T11:45:00+00:00"},
	}

	var buckets []s3types.Bucket

	for _, b := range specBuckets {
		buckets = append(buckets, s3types.Bucket{
			Name:         aws.String(b.name),
			BucketArn:    aws.String(b.arn),
			BucketRegion: aws.String(b.region),
			CreationDate: aws.Time(mustTime(b.created)),
		})
	}

	for _, b := range namedBuckets {
		buckets = append(buckets, s3types.Bucket{
			Name:         aws.String(b.name),
			BucketArn:    aws.String(b.arn),
			BucketRegion: aws.String(b.region),
			CreationDate: aws.Time(mustTime(b.created)),
		})
	}

	for _, b := range ctBuckets {
		buckets = append(buckets, s3types.Bucket{
			Name:         aws.String(b.name),
			BucketArn:    aws.String("arn:aws:s3:::" + b.name),
			BucketRegion: aws.String("us-east-1"),
			CreationDate: aws.Time(mustTime(b.created)),
		})
	}

	// Generated buckets to reach 22+ total.
	for i, name := range s3NamePool {
		createDate := time.Date(2025, time.Month(1+(i%12)), 1+i, 8+(i%12), (i*7)%60, 0, 0, time.UTC)
		region := "us-east-1"
		if name == S3OtherRegionBucketName {
			region = "eu-west-1"
		}
		buckets = append(buckets, s3types.Bucket{
			Name:         aws.String(name),
			BucketArn:    aws.String("arn:aws:s3:::" + name),
			BucketRegion: aws.String(region),
			CreationDate: aws.Time(createDate),
		})
	}

	return buckets
}

// buildS3PublicAccessBlockConfigs returns per-bucket PAB configuration.
// Semantics:
//   - Key present, non-nil value → return that config.
//   - Key present, nil value     → fake must return NoSuchPublicAccessBlockConfiguration.
//   - Key absent                 → fake returns empty output (all flags nil/false).
func buildS3PublicAccessBlockConfigs() map[string]*s3.GetPublicAccessBlockOutput {
	return map[string]*s3.GetPublicAccessBlockOutput{
		// Healthy: all four flags enabled.
		HealthyBucketName: {
			PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
				BlockPublicAcls:       aws.Bool(true),
				IgnorePublicAcls:      aws.Bool(true),
				BlockPublicPolicy:     aws.Bool(true),
				RestrictPublicBuckets: aws.Bool(true),
			},
		},
		// no-pab: return nil → fake returns NoSuchPublicAccessBlockConfiguration.
		S3BucketPublicByACL: nil,
		// public by policy: RestrictPublicBuckets off, or S3 would serve the
		// public policy to no one outside the account.
		S3BucketPublic: {
			PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
				BlockPublicAcls:       aws.Bool(true),
				IgnorePublicAcls:      aws.Bool(true),
				BlockPublicPolicy:     aws.Bool(false),
				RestrictPublicBuckets: aws.Bool(false),
			},
		},
		// partial-pab: BlockPublicAcls=false, others true → Warning (one flag off).
		"a9s-demo-partial-pab": {
			PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
				BlockPublicAcls:       aws.Bool(false),
				IgnorePublicAcls:      aws.Bool(true),
				BlockPublicPolicy:     aws.Bool(true),
				RestrictPublicBuckets: aws.Bool(true),
			},
		},
		// multi-false-pab: two flags off → Warning (multiple flags disabled).
		"a9s-demo-multifail-pab": {
			PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
				BlockPublicAcls:       aws.Bool(false),
				IgnorePublicAcls:      aws.Bool(true),
				BlockPublicPolicy:     aws.Bool(false),
				RestrictPublicBuckets: aws.Bool(true),
			},
		},
		// The one flag this bucket leaves off is the one the account's block sets.
		S3BucketAccountCompletesBlock: {
			PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
				BlockPublicAcls:       aws.Bool(true),
				IgnorePublicAcls:      aws.Bool(false),
				BlockPublicPolicy:     aws.Bool(true),
				RestrictPublicBuckets: aws.Bool(true),
			},
		},
		// nil-cfg: GetPublicAccessBlock returns non-nil output but nil inner config.
		"a9s-demo-nilcfg": {
			PublicAccessBlockConfiguration: nil,
		},
	}
}

func buildS3EncryptionConfigs() map[string]*s3.GetBucketEncryptionOutput {
	keyARN := "arn:aws:kms:us-east-1:123456789012:key/" + S3BucketKMSKeyID
	kmsRule := s3types.ServerSideEncryptionRule{
		ApplyServerSideEncryptionByDefault: &s3types.ServerSideEncryptionByDefault{
			SSEAlgorithm:   s3types.ServerSideEncryptionAwsKms,
			KMSMasterKeyID: aws.String(keyARN),
		},
		BucketKeyEnabled: aws.Bool(true),
	}
	kmsOut := &s3.GetBucketEncryptionOutput{
		ServerSideEncryptionConfiguration: &s3types.ServerSideEncryptionConfiguration{
			Rules: []s3types.ServerSideEncryptionRule{kmsRule},
		},
	}

	// AWS-managed `aws/s3` default key, reported as a full alias ARN —
	// the shape a naive last-"/" split in checkS3KMS / kmsKeyIDFromField
	// would reduce to "s3", the resource's own type name, instead of the
	// alias-style key ID "alias/aws/s3".
	managedKeyARN := "arn:aws:kms:us-east-1:123456789012:" + AWSManagedS3KeyAlias
	managedKeyRule := s3types.ServerSideEncryptionRule{
		ApplyServerSideEncryptionByDefault: &s3types.ServerSideEncryptionByDefault{
			SSEAlgorithm:   s3types.ServerSideEncryptionAwsKms,
			KMSMasterKeyID: aws.String(managedKeyARN),
		},
		BucketKeyEnabled: aws.Bool(false),
	}
	managedKeyOut := &s3.GetBucketEncryptionOutput{
		ServerSideEncryptionConfiguration: &s3types.ServerSideEncryptionConfiguration{
			Rules: []s3types.ServerSideEncryptionRule{managedKeyRule},
		},
	}

	return map[string]*s3.GetBucketEncryptionOutput{
		// Graph-root healthy bucket uses a dedicated CMK.
		HealthyBucketName: kmsOut,
		// PAB-issue buckets share the same KMS key — so an operator
		// pivoting from an issue bucket sees a non-zero KMS relation
		// and can drill into the key that encrypts their data.
		S3BucketPublicByACL:      kmsOut,
		"a9s-demo-partial-pab":   kmsOut,
		"a9s-demo-multifail-pab": kmsOut,
		"a9s-demo-nilcfg":        kmsOut,
		ManagedKeyBucketName:     managedKeyOut,
	}
}

func buildS3LoggingConfigs(buckets []s3types.Bucket) map[string]*s3.GetBucketLoggingOutput {
	logToCentral := &s3.GetBucketLoggingOutput{
		LoggingEnabled: &s3types.LoggingEnabled{
			TargetBucket: aws.String(LogsBucketName),
			TargetPrefix: aws.String("s3-access/"),
		},
	}
	out := make(map[string]*s3.GetBucketLoggingOutput, len(buckets))
	for _, b := range buckets {
		name := aws.ToString(b.Name)
		if name == "" || name == S3BucketAccessLoggingOff {
			continue
		}
		out[name] = logToCentral
	}
	return out
}

func buildS3TaggingConfigs() map[string]*s3.GetBucketTaggingOutput {
	cfnTagged := &s3.GetBucketTaggingOutput{
		TagSet: []s3types.Tag{
			{
				Key:   aws.String("aws:cloudformation:stack-name"),
				Value: aws.String(S3CFNStackName),
			},
			{
				Key:   aws.String("Environment"),
				Value: aws.String("production"),
			},
		},
	}
	return map[string]*s3.GetBucketTaggingOutput{
		// The healthy and PAB-issue buckets are CloudFormation-managed
		// by the same stack so the CFN pivot resolves on issue buckets too.
		// An operator chasing a public-access finding wants to reach the
		// stack template to see the policy as declared.
		HealthyBucketName:        cfnTagged,
		S3BucketPublicByACL:      cfnTagged,
		"a9s-demo-partial-pab":   cfnTagged,
		"a9s-demo-multifail-pab": cfnTagged,
		"a9s-demo-nilcfg":        cfnTagged,
	}
}

// buildS3BucketPolicies returns per-bucket resource-policy JSON strings.
// The healthy bucket grants GetObject/ListBucket to the
// a9s-demo-s3-access-role IAM role — this is the join key the s3→role
// pivot resolves via checkS3Role (s3:GetBucketPolicy →
// Statement[].Principal.AWS). Other buckets have no policy; their
// GetBucketPolicy calls return NoSuchBucketPolicy (an honest 0).
func buildS3BucketPolicies() map[string]string {
	return map[string]string{
		HealthyBucketName: `{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "AllowDemoRoleReadAccess",
      "Effect": "Allow",
      "Principal": {
        "AWS": "arn:aws:iam::123456789012:role/a9s-demo-s3-access-role"
      },
      "Action": ["s3:GetObject", "s3:ListBucket"],
      "Resource": [
        "arn:aws:s3:::` + HealthyBucketName + `",
        "arn:aws:s3:::` + HealthyBucketName + `/*"
      ]
    }
  ]
}`,
	}
}

// buildS3CORSConfigs returns per-bucket CORS rules. Only the healthy bucket
// has a CORS configuration; every other bucket's GetBucketCors returns
// NoSuchCORSConfiguration (an honest 0).
func buildS3CORSConfigs() map[string][]s3types.CORSRule {
	return map[string][]s3types.CORSRule{
		HealthyBucketName: {
			{
				AllowedMethods: []string{"GET", "HEAD"},
				AllowedOrigins: []string{"https://app.example.com"},
				AllowedHeaders: []string{"Authorization"},
				ExposeHeaders:  []string{"ETag"},
				MaxAgeSeconds:  aws.Int32(3000),
			},
		},
	}
}

// buildS3LifecycleConfigs returns per-bucket lifecycle rules. Every bucket
// except S3BucketNoLifecycle carries one enabled rule; that bucket has
// none, so GetBucketLifecycleConfiguration returns
// NoSuchLifecycleConfiguration for it.
func buildS3LifecycleConfigs(buckets []s3types.Bucket) map[string][]s3types.LifecycleRule {
	rules := []s3types.LifecycleRule{
		{
			ID:     aws.String("expire-noncurrent-versions"),
			Status: s3types.ExpirationStatusEnabled,
			Filter: &s3types.LifecycleRuleFilter{Prefix: aws.String("")},
			Expiration: &s3types.LifecycleExpiration{
				Days: aws.Int32(90),
			},
		},
	}
	out := make(map[string][]s3types.LifecycleRule, len(buckets))
	for _, b := range buckets {
		name := aws.ToString(b.Name)
		if name == "" || name == S3BucketNoLifecycle {
			continue
		}
		out[name] = rules
	}
	return out
}

// buildS3PolicyStatuses returns the GetBucketPolicyStatus verdicts. Only
// S3BucketPublic is public; every other bucket has no entry, and the fake
// answers "not public" for those.
func buildS3PolicyStatuses() map[string]*s3.GetBucketPolicyStatusOutput {
	return map[string]*s3.GetBucketPolicyStatusOutput{
		S3BucketPublic: {
			PolicyStatus: &s3types.PolicyStatus{IsPublic: aws.Bool(true)},
		},
	}
}

// buildS3BucketACLs returns the ACL grant overrides. Only the ACL-public
// bucket carries a grant; every other bucket has no entry, and the fake
// answers with the default owner-only ACL.
func buildS3BucketACLs() map[string][]s3types.Grant {
	return map[string][]s3types.Grant{
		S3BucketPublicByACL: {{
			Grantee: &s3types.Grantee{
				Type: s3types.TypeGroup,
				URI:  aws.String("http://acs.amazonaws.com/groups/global/AllUsers"),
			},
			Permission: s3types.PermissionRead,
		}},
	}
}

// buildS3VersioningConfigs returns the versioning state overrides. Buckets
// with no entry are versioned with MFA delete on — the healthy state.
func buildS3VersioningConfigs() map[string]*s3.GetBucketVersioningOutput {
	return map[string]*s3.GetBucketVersioningOutput{
		// Never configured: both Status and MFADelete come back empty.
		S3BucketVersioningOff: {},
		// Versioning on, MFA delete off — the only shape that produces the
		// MFA-delete finding without also producing the versioning one.
		S3BucketMFADeleteOff: {
			Status:    s3types.BucketVersioningStatusEnabled,
			MFADelete: s3types.MFADeleteStatusDisabled,
		},
	}
}

// buildS3ObjectLockConfigs returns the object lock overrides. A nil value
// makes the fake return ObjectLockConfigurationNotFoundError; buckets with no
// entry have object lock enabled.
func buildS3ObjectLockConfigs() map[string]*s3.GetObjectLockConfigurationOutput {
	return map[string]*s3.GetObjectLockConfigurationOutput{
		S3BucketNoObjectLock: nil,
	}
}

func buildS3NotificationConfigs() map[string]*s3.GetBucketNotificationConfigurationOutput {
	return map[string]*s3.GetBucketNotificationConfigurationOutput{
		// Healthy bucket: notifies Lambda, SQS (dead-letter queue), and SNS topic.
		HealthyBucketName: {
			LambdaFunctionConfigurations: []s3types.LambdaFunctionConfiguration{
				{
					LambdaFunctionArn: aws.String("arn:aws:lambda:us-east-1:123456789012:function:" + S3NotifierLambdaName),
					Events:            []s3types.Event{s3types.EventS3ObjectCreated},
				},
			},
			QueueConfigurations: []s3types.QueueConfiguration{
				{
					QueueArn: aws.String("arn:aws:sqs:us-east-1:123456789012:" + S3DLQueueName),
					Events:   []s3types.Event{s3types.EventS3ObjectRemoved},
				},
			},
			TopicConfigurations: []s3types.TopicConfiguration{
				{
					TopicArn: aws.String("arn:aws:sns:us-east-1:123456789012:" + S3EventsTopicName),
					Events:   []s3types.Event{s3types.EventS3ReducedRedundancyLostObject},
				},
			},
		},
		"data-pipeline-logs": {
			LambdaFunctionConfigurations: []s3types.LambdaFunctionConfiguration{
				{LambdaFunctionArn: aws.String("arn:aws:lambda:us-east-1:123456789012:function:process-orders")},
			},
			QueueConfigurations: []s3types.QueueConfiguration{
				{QueueArn: aws.String("arn:aws:sqs:us-east-1:123456789012:order-processing-queue")},
			},
			TopicConfigurations: []s3types.TopicConfiguration{
				{TopicArn: aws.String("arn:aws:sns:us-east-1:123456789012:order-events")},
			},
		},
		"webapp-assets-prod": {
			LambdaFunctionConfigurations: []s3types.LambdaFunctionConfiguration{
				{LambdaFunctionArn: aws.String("arn:aws:lambda:us-east-1:123456789012:function:image-thumbnail-gen")},
			},
			QueueConfigurations: []s3types.QueueConfiguration{
				{QueueArn: aws.String("arn:aws:sqs:us-east-1:123456789012:webhook-ingest-queue.fifo")},
			},
			TopicConfigurations: []s3types.TopicConfiguration{
				{TopicArn: aws.String("arn:aws:sns:us-east-1:123456789012:deploy-notifications")},
			},
		},
	}
}

func buildS3Objects() map[string]map[string][]s3types.Object {
	return map[string]map[string][]s3types.Object{
		"data-pipeline-logs": {
			"": {
				{Key: aws.String("config.json"), Size: aws.Int64(2458), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-18T09:15:22+00:00")),
					ETag: aws.String(`"9b2cf535f27731c974343645a3985328"`), ChecksumAlgorithm: []s3types.ChecksumAlgorithm{s3types.ChecksumAlgorithmCrc64nvme}, ChecksumType: s3types.ChecksumTypeFullObject},
				{Key: aws.String("schema/pipeline-v2.avro"), Size: aws.Int64(19148), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-01-10T14:32:07+00:00"))},
				{Key: aws.String("archive/2025-q4-summary.parquet"), Size: aws.Int64(149199462), StorageClass: s3types.ObjectStorageClassGlacier, LastModified: aws.Time(mustTime("2026-01-05T03:00:00+00:00")),
					ETag: aws.String(`"d41d8cd98f00b204e9800998ecf8427e-18"`), RestoreStatus: &s3types.RestoreStatus{IsRestoreInProgress: aws.Bool(false), RestoreExpiryDate: aws.Time(mustTime("2026-04-02T00:00:00+00:00"))}},
			},
			"logs/": {
				{Key: aws.String("logs/2026/"), Size: aws.Int64(0), StorageClass: s3types.ObjectStorageClassStandard},
				{Key: aws.String("logs/2025/"), Size: aws.Int64(0), StorageClass: s3types.ObjectStorageClassStandard},
			},
			"logs/2026/": {
				{Key: aws.String("logs/2026/03/"), Size: aws.Int64(0), StorageClass: s3types.ObjectStorageClassStandard},
				{Key: aws.String("logs/2026/02/"), Size: aws.Int64(0), StorageClass: s3types.ObjectStorageClassStandard},
				{Key: aws.String("logs/2026/01/"), Size: aws.Int64(0), StorageClass: s3types.ObjectStorageClassStandard},
			},
			"logs/2026/03/": {
				{Key: aws.String("logs/2026/03/access-2026-03-21.log"), Size: aws.Int64(4928307), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-21T06:00:00Z"))},
				{Key: aws.String("logs/2026/03/access-2026-03-20.log"), Size: aws.Int64(5347737), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-20T06:00:00Z"))},
				{Key: aws.String("logs/2026/03/error-2026-03-21.log"), Size: aws.Int64(131072), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-21T06:00:00Z"))},
				{Key: aws.String("logs/2026/03/error-2026-03-20.log"), Size: aws.Int64(98304), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-20T06:00:00Z"))},
			},
			"logs/2026/02/": {
				{Key: aws.String("logs/2026/02/access-2026-02-28.log"), Size: aws.Int64(4089446), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-02-28T06:00:00Z"))},
				{Key: aws.String("logs/2026/02/access-2026-02-27.log"), Size: aws.Int64(4404019), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-02-27T06:00:00Z"))},
				{Key: aws.String("logs/2026/02/error-2026-02-28.log"), Size: aws.Int64(68608), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-02-28T06:00:00Z"))},
			},
		},
		"webapp-assets-prod": {
			"": {
				{Key: aws.String("index.html"), Size: aws.Int64(12697), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-20T10:05:00+00:00"))},
				{Key: aws.String("favicon.ico"), Size: aws.Int64(4301), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-01-10T08:00:00+00:00"))},
				{Key: aws.String("robots.txt"), Size: aws.Int64(68), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2025-12-01T12:00:00+00:00"))},
			},
			"css/": {
				{Key: aws.String("css/main.css"), Size: aws.Int64(24883), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-20T10:00:00Z"))},
				{Key: aws.String("css/vendor.css"), Size: aws.Int64(159744), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-15T09:00:00Z"))},
			},
			"js/": {
				{Key: aws.String("js/app.bundle.js"), Size: aws.Int64(350208), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-20T10:00:00Z"))},
				{Key: aws.String("js/vendor.bundle.js"), Size: aws.Int64(1258291), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-15T09:00:00Z"))},
			},
			"images/": {
				{Key: aws.String("images/logo.png"), Size: aws.Int64(18841), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-01-15T12:00:00Z"))},
				{Key: aws.String("images/hero-banner.jpg"), Size: aws.Int64(250880), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-19T15:30:00Z"))},
				{Key: aws.String("images/favicon-32x32.png"), Size: aws.Int64(1434), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-01-15T12:00:00Z"))},
			},
			"2026/":    {},
			"2026/04/": {},
			"2026/04/07/": {
				{Key: aws.String("2026/04/07/app.log"), Size: aws.Int64(5033164), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-07T22:15:09Z"))},
				{Key: aws.String("2026/04/07/error.log"), Size: aws.Int64(319488), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-07T22:14:55Z"))},
				{Key: aws.String("2026/04/07/access.log"), Size: aws.Int64(11744051), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-07T22:15:00Z"))},
			},
		},
		"ml-training-data": {
			"": {
				{Key: aws.String("config.yaml"), Size: aws.Int64(1843), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-19T16:22:00+00:00"))},
				{Key: aws.String("training-results-v3.json"), Size: aws.Int64(867328), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-18T14:30:00+00:00"))},
			},
			"datasets/": {
				{Key: aws.String("datasets/train.csv"), Size: aws.Int64(1932735283), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-15T09:00:00Z"))},
				{Key: aws.String("datasets/validation.csv"), Size: aws.Int64(471859200), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-15T09:05:00Z"))},
				{Key: aws.String("datasets/test.csv"), Size: aws.Int64(230686720), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-15T09:10:00Z"))},
			},
			"models/": {
				{Key: aws.String("models/v3-final.tar.gz"), Size: aws.Int64(935329792), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-18T14:00:00Z"))},
				{Key: aws.String("models/v2-baseline.tar.gz"), Size: aws.Int64(792723456), StorageClass: s3types.ObjectStorageClassStandardIa, LastModified: aws.Time(mustTime("2026-02-20T11:00:00Z"))},
			},
			"notebooks/": {
				{Key: aws.String("notebooks/exploration.ipynb"), Size: aws.Int64(350208), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-10T11:00:00Z"))},
				{Key: aws.String("notebooks/feature-engineering.ipynb"), Size: aws.Int64(580608), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-12T16:30:00Z"))},
			},
		},
		"terraform-state-prod": {
			"": {
				{Key: aws.String("prod/vpc.tfstate"), Size: aws.Int64(250880), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-20T08:15:00+00:00"))},
				{Key: aws.String("prod/eks.tfstate"), Size: aws.Int64(193536), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-19T22:30:00+00:00"))},
				{Key: aws.String("staging/main.tfstate"), Size: aws.Int64(319488), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-18T11:45:00+00:00"))},
			},
			"env:/": {},
		},
		"cloudtrail-audit-logs": {
			"": {
				{Key: aws.String("AWSLogs/123456789012/CloudTrail/us-east-1/2026/03/21/event-001.json.gz"), Size: aws.Int64(55501), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-21T00:05:00+00:00"))},
				{Key: aws.String("AWSLogs/123456789012/CloudTrail/us-east-1/2026/03/20/digest.json.gz"), Size: aws.Int64(1127), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-20T23:59:00+00:00"))},
			},
			"AWSLogs/": {
				{Key: aws.String("AWSLogs/123456789012/CloudTrail/us-east-1/2026/03/21/event-001.json.gz"), Size: aws.Int64(55501), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-21T00:05:00+00:00"))},
				{Key: aws.String("AWSLogs/123456789012/CloudTrail/us-east-1/2026/03/20/digest.json.gz"), Size: aws.Int64(1127), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-20T23:59:00+00:00"))},
			},
		},
		"backup-db-snapshots": {
			"": {
				{Key: aws.String("rds/prod-api-primary-2026-03-20.snap"), Size: aws.Int64(2469606195), StorageClass: s3types.ObjectStorageClassStandardIa, LastModified: aws.Time(mustTime("2026-03-20T04:15:00+00:00"))},
				{Key: aws.String("rds/prod-api-primary-2026-03-19.snap"), Size: aws.Int64(2469606195), StorageClass: s3types.ObjectStorageClassGlacier, LastModified: aws.Time(mustTime("2026-03-19T04:15:00+00:00"))},
			},
			"rds/": {
				{Key: aws.String("rds/prod-api-primary-2026-03-20.snap"), Size: aws.Int64(2469606195), StorageClass: s3types.ObjectStorageClassStandardIa, LastModified: aws.Time(mustTime("2026-03-20T04:15:00Z"))},
				{Key: aws.String("rds/prod-api-primary-2026-03-19.snap"), Size: aws.Int64(2469606195), StorageClass: s3types.ObjectStorageClassGlacier, LastModified: aws.Time(mustTime("2026-03-19T04:15:00Z"))},
			},
			"docdb/": {
				{Key: aws.String("docdb/orders-cluster-2026-03-19.snap"), Size: aws.Int64(1181116006), StorageClass: s3types.ObjectStorageClassStandardIa, LastModified: aws.Time(mustTime("2026-03-19T04:30:00Z"))},
			},
		},
		"checkout-config": {
			"": {
				{Key: aws.String("README.md"), Size: aws.Int64(2150), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-01-15T08:00:00Z"))},
			},
			"prod/": {
				{Key: aws.String("prod/config.json"), Size: aws.Int64(8602), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-07T11:02:33Z"))},
				{Key: aws.String("prod/config.json.bak"), Size: aws.Int64(8294), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-06T10:15:00Z"))},
				{Key: aws.String("prod/schema.json"), Size: aws.Int64(3277), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-03-01T09:00:00Z"))},
			},
		},
		"shared-artifacts": {
			"": {
				{Key: aws.String("build-4821.tar.gz"), Size: aws.Int64(56963891), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-07T14:38:12Z"))},
				{Key: aws.String("build-4820.tar.gz"), Size: aws.Int64(56754278), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-07T12:15:00Z"))},
				{Key: aws.String("build-4819.tar.gz"), Size: aws.Int64(56544870), StorageClass: s3types.ObjectStorageClassStandardIa, LastModified: aws.Time(mustTime("2026-04-07T09:50:00Z"))},
				{Key: aws.String("latest.tar.gz"), Size: aws.Int64(56963891), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-07T14:38:20Z"))},
			},
		},
		"prod-lake": {
			"":                 {},
			"landing/":         {},
			"landing/2026/":    {},
			"landing/2026/04/": {},
			"landing/2025/": {
				{Key: aws.String("landing/2025/"), Size: aws.Int64(0), StorageClass: s3types.ObjectStorageClassStandard},
			},
			"landing/2026/03/": {
				{Key: aws.String("landing/2026/03/"), Size: aws.Int64(0), StorageClass: s3types.ObjectStorageClassStandard},
			},
			"landing/2026/04/06/": {
				{Key: aws.String("landing/2026/04/06/"), Size: aws.Int64(0), StorageClass: s3types.ObjectStorageClassStandard},
			},
			"landing/2026/04/07/": {
				{Key: aws.String("landing/2026/04/07/batch-0719.parquet"), Size: aws.Int64(134963814), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-07T19:05:44Z"))},
				{Key: aws.String("landing/2026/04/07/batch-0718.parquet"), Size: aws.Int64(137597338), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-07T18:05:11Z"))},
				{Key: aws.String("landing/2026/04/07/batch-0717.parquet"), Size: aws.Int64(132578918), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-07T17:05:02Z"))},
			},
		},
		// Graph-root-drilled buckets: every pivot with TargetType=s3 emits
		// these IDs, so each must have at least one object so s3→s3_objects
		// drill lands on non-empty content.
		LogsBucketName: {
			"": {
				{Key: aws.String("access-2026-04-20.log"), Size: aws.Int64(1048576), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-20T06:00:00Z"))},
				{Key: aws.String("access-2026-04-19.log"), Size: aws.Int64(1000000), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-19T06:00:00Z"))},
			},
		},
		SESInboundBucketName: {
			"": {
				{Key: aws.String("incoming/20260420-000001.eml"), Size: aws.Int64(4096), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-20T10:00:00Z"))},
				{Key: aws.String("incoming/20260420-000002.eml"), Size: aws.Int64(8192), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-20T10:05:00Z"))},
			},
		},
		RedshiftAuditBucket: {
			"": {
				{Key: aws.String("AWSLogs/123456789012/redshift/us-east-1/2026/04/20/acme-reporting-20260420.log.gz"), Size: aws.Int64(262144), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-20T07:00:00Z"))},
				{Key: aws.String("AWSLogs/123456789012/redshift/us-east-1/2026/04/19/acme-reporting-20260419.log.gz"), Size: aws.Int64(229376), StorageClass: s3types.ObjectStorageClassStandard, LastModified: aws.Time(mustTime("2026-04-19T07:00:00Z"))},
			},
		},
	}
}

func buildS3CommonPrefixes() map[string]map[string][]s3types.CommonPrefix {
	return map[string]map[string][]s3types.CommonPrefix{
		"data-pipeline-logs": {
			"": {
				{Prefix: aws.String("logs/2026/03/")},
				{Prefix: aws.String("logs/2026/02/")},
			},
			"logs/": {
				{Prefix: aws.String("logs/2026/")},
				{Prefix: aws.String("logs/2025/")},
			},
			"logs/2026/": {
				{Prefix: aws.String("logs/2026/03/")},
				{Prefix: aws.String("logs/2026/02/")},
				{Prefix: aws.String("logs/2026/01/")},
			},
		},
		"webapp-assets-prod": {
			"": {
				{Prefix: aws.String("css/")},
				{Prefix: aws.String("js/")},
				{Prefix: aws.String("images/")},
			},
			"2026/": {
				{Prefix: aws.String("2026/04/")},
				{Prefix: aws.String("2026/03/")},
			},
			"2026/04/": {
				{Prefix: aws.String("2026/04/07/")},
				{Prefix: aws.String("2026/04/06/")},
			},
		},
		"ml-training-data": {
			"": {
				{Prefix: aws.String("datasets/")},
				{Prefix: aws.String("models/")},
				{Prefix: aws.String("notebooks/")},
			},
		},
		"terraform-state-prod": {
			"": {
				{Prefix: aws.String("env:/")},
			},
			"env:/": {
				{Prefix: aws.String("env:/prod/")},
				{Prefix: aws.String("env:/staging/")},
			},
		},
		"cloudtrail-audit-logs": {
			"": {
				{Prefix: aws.String("AWSLogs/")},
			},
			"AWSLogs/": {
				{Prefix: aws.String("AWSLogs/123456789012/")},
			},
		},
		"backup-db-snapshots": {
			"": {
				{Prefix: aws.String("rds/")},
				{Prefix: aws.String("docdb/")},
			},
		},
		"checkout-config": {
			"": {
				{Prefix: aws.String("prod/")},
				{Prefix: aws.String("staging/")},
			},
		},
		"prod-lake": {
			"": {
				{Prefix: aws.String("landing/")},
				{Prefix: aws.String("processed/")},
				{Prefix: aws.String("archive/")},
			},
			"landing/": {
				{Prefix: aws.String("landing/2026/")},
				{Prefix: aws.String("landing/2025/")},
			},
			"landing/2026/": {
				{Prefix: aws.String("landing/2026/04/")},
				{Prefix: aws.String("landing/2026/03/")},
			},
			"landing/2026/04/": {
				{Prefix: aws.String("landing/2026/04/07/")},
				{Prefix: aws.String("landing/2026/04/06/")},
			},
		},
	}
}

func init() {
	Register(Pin{ShortName: "s3", Rows: 42, Issues: 0, CoverageGaps: []string{"dim"}})
}
