// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fixtures

import (
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
)

// GlueFixtures holds typed fixture data for Glue.
type GlueFixtures struct {
	Jobs    []gluetypes.Job
	JobRuns map[string][]gluetypes.JobRun // key: job name
	// SecurityConfigurations maps configuration name to its detail — backs
	// glue:GetSecurityConfiguration for the glue:kms related-panel pivot.
	SecurityConfigurations map[string]gluetypes.SecurityConfiguration
	// Connections maps connection name to its GetConnection answer.
	Connections map[string]gluetypes.Connection
	// TagsByResourceARN maps a Glue job ARN to its tags — backs
	// glue:GetTags for the glue:cfn related-panel pivot.
	TagsByResourceARN map[string]map[string]string
}

// glueSecurityConfigName is the demo security configuration the jobs that
// encrypt everything attach. It is a real entry in SecurityConfigurations
// below, which the glue:kms related-panel pivot resolves.
const glueSecurityConfigName = "acme-glue-security-config"

const glueOrdersConnectionName = "acme-orders-jdbc"

// GlueLegacySecurityConfig turns S3, CloudWatch and job bookmark encryption
// off. GlueSecurityConfigOff, a streaming job, and GluePythonShellWeakConfig,
// a Python shell job that cannot use bookmarks, attach it; every other job
// that names a configuration encrypts all three.
const (
	GlueSecurityConfigOff     = "acme-etl-clickstream"
	GlueLegacySecurityConfig  = "acme-glue-legacy-config"
	GluePythonShellWeakConfig = "acme-data-catalog-crawler"
)

func mustParseGlueTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// NewGlueFixtures constructs GlueFixtures from the canonical demo data.
var sharedGlueFixtures = shared(func() *GlueFixtures {
	dpuSucceeded := 45000.0
	dpuFailed := 12000.0
	dpuTimeout := 72000.0
	dpuError := 5000.0

	return &GlueFixtures{
		Jobs: []gluetypes.Job{
			{
				Name:            aws.String("acme-etl-orders"),
				Role:            aws.String("acme-glue-role"),
				GlueVersion:     aws.String("4.0"),
				WorkerType:      gluetypes.WorkerTypeG1x,
				NumberOfWorkers: aws.Int32(10),
				MaxRetries:      1,
				CreatedOn:       aws.Time(mustParseGlueTime("2025-05-10T09:00:00+00:00")),
				LastModifiedOn:  aws.Time(mustParseGlueTime("2026-03-15T14:30:00+00:00")),
				Command: &gluetypes.JobCommand{
					Name: aws.String("glueetl"),
				},
				// SecurityConfiguration — required for the glue:kms related-panel
				// pivot (checkGlueKMS → glue:GetSecurityConfiguration).
				SecurityConfiguration: aws.String(glueSecurityConfigName),
				Connections:           &gluetypes.ConnectionsList{Connections: []string{glueOrdersConnectionName}},
				Timeout:               aws.Int32(2880),
				// DefaultArguments — required for the glue:secrets related-panel
				// pivot (checkGlueSecrets scans for arn:aws:secretsmanager: values).
				// References the prod/database/primary secret (secrets.go).
				DefaultArguments: map[string]string{
					"--enable-continuous-cloudwatch-log": "true",
					"--enable-metrics":                   "true",
					"--db-secret-arn":                    "arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/database/primary-AbCdEf",
				},
			},
			{
				Name:            aws.String("acme-etl-clickstream"),
				Role:            aws.String("acme-glue-role"),
				GlueVersion:     aws.String("4.0"),
				WorkerType:      gluetypes.WorkerTypeG2x,
				NumberOfWorkers: aws.Int32(20),
				MaxRetries:      2,
				CreatedOn:       aws.Time(mustParseGlueTime("2025-07-20T11:00:00+00:00")),
				LastModifiedOn:  aws.Time(mustParseGlueTime("2026-03-10T09:15:00+00:00")),
				Command: &gluetypes.JobCommand{
					Name: aws.String("gluestreaming"),
				},
				// GlueLoggingOff: without the continuous-logging argument
				// a killed run leaves no diagnostics.
				SecurityConfiguration: aws.String(GlueLegacySecurityConfig),
				DefaultArguments: map[string]string{
					"--job-language": "python",
				},
			},
			{
				Name:            aws.String("acme-data-catalog-crawler"),
				Role:            aws.String("acme-glue-role"),
				GlueVersion:     aws.String("3.0"),
				WorkerType:      gluetypes.WorkerTypeStandard,
				NumberOfWorkers: aws.Int32(5),
				MaxRetries:      0,
				CreatedOn:       aws.Time(mustParseGlueTime("2025-03-15T08:30:00+00:00")),
				LastModifiedOn:  aws.Time(mustParseGlueTime("2026-01-20T16:00:00+00:00")),
				Command: &gluetypes.JobCommand{
					Name: aws.String("pythonshell"),
				},
				SecurityConfiguration: aws.String(GlueLegacySecurityConfig),
				DefaultArguments: map[string]string{
					"--enable-continuous-cloudwatch-log": "true",
					"--job-language":                     "python",
				},
			},
			// S3 healthy-bucket ETL job (checkS3Glue pivot).
			// checkS3Glue uses assertStruct[gluetypes.Job] and reads Command.ScriptLocation.
			// The s3 resolver reads "s3://a9s-demo-healthy/scripts/etl.py" as "a9s-demo-healthy".
			{
				Name:            aws.String("a9s-demo-s3-etl"),
				Role:            aws.String("acme-glue-role"),
				GlueVersion:     aws.String("4.0"),
				WorkerType:      gluetypes.WorkerTypeG1x,
				NumberOfWorkers: aws.Int32(5),
				MaxRetries:      1,
				CreatedOn:       aws.Time(mustParseGlueTime("2025-01-10T10:00:00+00:00")),
				LastModifiedOn:  aws.Time(mustParseGlueTime("2026-01-15T09:00:00+00:00")),
				Command: &gluetypes.JobCommand{
					Name:           aws.String("glueetl"),
					ScriptLocation: aws.String("s3://" + HealthyBucketName + "/scripts/etl.py"),
					PythonVersion:  aws.String("3"),
				},
				Description: aws.String("ETL job reading from and writing to a9s-demo-healthy S3 bucket"),
				DefaultArguments: map[string]string{
					"--enable-continuous-cloudwatch-log": "true",
					"--job-language":                     "python",
				},
				SecurityConfiguration: aws.String(glueSecurityConfigName),
			},
			{
				Name:            aws.String(GlueRayJob),
				Role:            aws.String("acme-glue-role"),
				GlueVersion:     aws.String("4.0"),
				WorkerType:      gluetypes.WorkerType("Z.2X"),
				NumberOfWorkers: aws.Int32(5),
				MaxRetries:      0,
				CreatedOn:       aws.Time(mustParseGlueTime("2025-11-04T10:00:00+00:00")),
				LastModifiedOn:  aws.Time(mustParseGlueTime("2026-02-18T13:20:00+00:00")),
				Command: &gluetypes.JobCommand{
					Name:           aws.String("glueray"),
					Runtime:        aws.String("Ray2.4"),
					PythonVersion:  aws.String("3.9"),
					ScriptLocation: aws.String("s3://" + HealthyBucketName + "/scripts/feature_builder.py"),
				},
				DefaultArguments: map[string]string{
					"--job-language": "python",
				},
			},
			// GlueNoSecurityConfig: without a SecurityConfiguration, a Spark
			// job's output and logs are not encrypted with a key the account
			// controls.
			{
				Name:            aws.String(GlueNoSecurityConfig),
				Role:            aws.String("acme-glue-role"),
				GlueVersion:     aws.String("4.0"),
				WorkerType:      gluetypes.WorkerTypeG1x,
				NumberOfWorkers: aws.Int32(4),
				MaxRetries:      1,
				CreatedOn:       aws.Time(mustParseGlueTime("2025-10-02T08:00:00+00:00")),
				LastModifiedOn:  aws.Time(mustParseGlueTime("2026-02-11T10:30:00+00:00")),
				Command: &gluetypes.JobCommand{
					Name: aws.String("glueetl"),
				},
				DefaultArguments: map[string]string{
					"--enable-continuous-cloudwatch-log": "true",
					"--job-language":                     "python",
				},
			},
			// Issue: latest JobRun=ERROR → Broken (job script threw an unhandled exception)
			{
				Name:            aws.String("glue-error-run"),
				Role:            aws.String("acme-glue-role"),
				GlueVersion:     aws.String("4.0"),
				WorkerType:      gluetypes.WorkerTypeG1x,
				NumberOfWorkers: aws.Int32(5),
				MaxRetries:      0,
				CreatedOn:       aws.Time(mustParseGlueTime("2025-09-01T09:00:00+00:00")),
				LastModifiedOn:  aws.Time(mustParseGlueTime("2026-04-01T10:00:00+00:00")),
				Command: &gluetypes.JobCommand{
					Name: aws.String("glueetl"),
				},
				SecurityConfiguration: aws.String(glueSecurityConfigName),
				// GlueArgumentSecret: the warehouse password is passed
				// as a default argument instead of a Secrets Manager reference.
				DefaultArguments: map[string]string{
					"--enable-continuous-cloudwatch-log": "true",
					"--db-password":                      "Tr0ub4dor&3xample",
				},
			},
		},
		JobRuns: map[string][]gluetypes.JobRun{
			GlueInFlightNewest: {
				{
					Id:          aws.String("jr_ccc33333-3333-3333-3333-333333333333"),
					JobName:     aws.String("acme-etl-orders"),
					JobRunState: gluetypes.JobRunStateRunning,
					StartedOn:   aws.Time(mustParseGlueTime("2026-03-21T02:00:00+00:00")),
				},
				{
					Id:              aws.String("jr_aaa11111-1111-1111-1111-111111111111"),
					JobName:         aws.String("acme-etl-orders"),
					JobRunState:     gluetypes.JobRunStateSucceeded,
					StartedOn:       aws.Time(mustParseGlueTime("2026-03-20T08:00:00+00:00")),
					CompletedOn:     aws.Time(mustParseGlueTime("2026-03-20T08:47:23+00:00")),
					ExecutionTime:   2843,
					DPUSeconds:      &dpuSucceeded,
					PreviousRunId:   aws.String("jr_bbb22222-2222-2222-2222-222222222222"),
					TriggerName:     aws.String("acme-etl-orders-nightly"),
					GlueVersion:     aws.String("4.0"),
					WorkerType:      gluetypes.WorkerTypeG1x,
					NumberOfWorkers: aws.Int32(10),
					MaxCapacity:     aws.Float64(10),
					Timeout:         aws.Int32(120),
					ExecutionClass:  gluetypes.ExecutionClassStandard,
					LogGroupName:    aws.String("/aws-glue/jobs"),
				},
				{
					Id:            aws.String("jr_bbb22222-2222-2222-2222-222222222222"),
					JobName:       aws.String("acme-etl-orders"),
					JobRunState:   gluetypes.JobRunStateFailed,
					StartedOn:     aws.Time(mustParseGlueTime("2026-03-19T14:30:00+00:00")),
					CompletedOn:   aws.Time(mustParseGlueTime("2026-03-19T14:35:12+00:00")),
					ExecutionTime: 312,
					ErrorMessage:  aws.String("An error occurred while calling o42.pyWriteDynamicFrame: Connection refused"),
					DPUSeconds:    &dpuFailed,
				},
				{
					Id:            aws.String("jr_ddd44444-4444-4444-4444-444444444444"),
					JobName:       aws.String("acme-etl-orders"),
					JobRunState:   gluetypes.JobRunStateTimeout,
					StartedOn:     aws.Time(mustParseGlueTime("2026-03-18T22:00:00+00:00")),
					CompletedOn:   aws.Time(mustParseGlueTime("2026-03-19T00:00:00+00:00")),
					ExecutionTime: 7200,
					ErrorMessage:  aws.String("Job execution exceeded timeout of 7200 seconds"),
					DPUSeconds:    &dpuTimeout,
				},
			},
			"glue-error-run": {
				{
					Id:            aws.String("jr_eee55555-5555-5555-5555-555555555555"),
					JobName:       aws.String("glue-error-run"),
					JobRunState:   gluetypes.JobRunStateError,
					StartedOn:     aws.Time(mustParseGlueTime("2026-04-18T06:00:00+00:00")),
					CompletedOn:   aws.Time(mustParseGlueTime("2026-04-18T06:03:00+00:00")),
					ExecutionTime: 180,
					ErrorMessage:  aws.String("An error occurred: java.lang.NullPointerException at line 47 of transform script"),
					DPUSeconds:    &dpuError,
				},
			},
			// Graph-root S3→glue pivot drills into this job — needs one run.
			GlueNewestRunStopped: {
				{
					Id:          aws.String("jr_demo2222-3333-4444-5555-666666666666"),
					JobName:     aws.String(GlueNewestRunStopped),
					JobRunState: gluetypes.JobRunStateStopped,
					StartedOn:   aws.Time(mustParseGlueTime("2026-04-21T07:00:00+00:00")),
					CompletedOn: aws.Time(mustParseGlueTime("2026-04-21T07:02:00+00:00")),
				},
				{
					Id:            aws.String("jr_demo1111-2222-3333-4444-555555555555"),
					JobName:       aws.String("a9s-demo-s3-etl"),
					JobRunState:   gluetypes.JobRunStateSucceeded,
					StartedOn:     aws.Time(mustParseGlueTime("2026-04-20T07:00:00+00:00")),
					CompletedOn:   aws.Time(mustParseGlueTime("2026-04-20T07:12:00+00:00")),
					ExecutionTime: 720,
					DPUSeconds:    &dpuSucceeded,
				},
			},
		},
		Connections: map[string]gluetypes.Connection{
			glueOrdersConnectionName: {
				Name:           aws.String(glueOrdersConnectionName),
				ConnectionType: gluetypes.ConnectionTypeJdbc,
				ConnectionProperties: map[string]string{
					"JDBC_CONNECTION_URL": "jdbc:postgresql://prod-dbi-1.c9xyz123.us-east-1.rds.amazonaws.com:5432/orders",
				},
			},
		},
		SecurityConfigurations: map[string]gluetypes.SecurityConfiguration{
			GlueLegacySecurityConfig: {
				Name:             aws.String(GlueLegacySecurityConfig),
				CreatedTimeStamp: aws.Time(mustParseGlueTime("2024-02-12T09:00:00+00:00")),
				EncryptionConfiguration: &gluetypes.EncryptionConfiguration{
					S3Encryption:           []gluetypes.S3Encryption{{S3EncryptionMode: gluetypes.S3EncryptionModeDisabled}},
					CloudWatchEncryption:   &gluetypes.CloudWatchEncryption{CloudWatchEncryptionMode: gluetypes.CloudWatchEncryptionModeDisabled},
					JobBookmarksEncryption: &gluetypes.JobBookmarksEncryption{JobBookmarksEncryptionMode: gluetypes.JobBookmarksEncryptionModeDisabled},
				},
			},
			"acme-glue-security-config": {
				Name:             aws.String("acme-glue-security-config"),
				CreatedTimeStamp: aws.Time(mustParseGlueTime("2025-05-01T09:00:00+00:00")),
				EncryptionConfiguration: &gluetypes.EncryptionConfiguration{
					S3Encryption: []gluetypes.S3Encryption{{
						S3EncryptionMode: gluetypes.S3EncryptionModeSsekms,
						KmsKeyArn:        aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
					}},
					CloudWatchEncryption: &gluetypes.CloudWatchEncryption{
						CloudWatchEncryptionMode: gluetypes.CloudWatchEncryptionModeSsekms,
						KmsKeyArn:                aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
					},
					JobBookmarksEncryption: &gluetypes.JobBookmarksEncryption{
						JobBookmarksEncryptionMode: gluetypes.JobBookmarksEncryptionModeCsekms,
						KmsKeyArn:                  aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
					},
				},
			},
		},
		TagsByResourceARN: map[string]map[string]string{
			// acme-etl-orders job ARN — required for the glue:cfn related-panel
			// pivot (checkGlueCFN → glue:GetTags → aws:cloudformation:stack-name).
			// Points at acme-vpc-stack (cfn.go), consistent with the ETL
			// pipeline being provisioned by the core networking stack.
			"arn:aws:glue:us-east-1:123456789012:job/acme-etl-orders": {
				"aws:cloudformation:stack-name": "acme-vpc-stack",
				"Environment":                   "production",
			},
		},
	}
})

func NewGlueFixtures() *GlueFixtures {
	return sharedGlueFixtures()
}

// Jobs carrying the glue posture findings. Each names the ONE demo job
// that carries its finding; every other job is set to the healthy value for
// that condition.
const (
	// GlueNoSecurityConfig — the job names no security configuration.
	GlueNoSecurityConfig = "acme-etl-sessions"
	// GlueLoggingOff — continuous CloudWatch logging is not turned on.
	GlueLoggingOff = "acme-etl-clickstream"
	// GlueArgumentSecret — a default argument value looks like a credential.
	GlueArgumentSecret = "glue-error-run"
	// GlueRayJob — a Ray job, the kind the security-configuration and
	// continuous-logging findings do not apply to.
	GlueRayJob = "acme-feature-builder"
	// GlueNewestRunStopped is the job whose newest run was stopped by hand,
	// so the job reads "stopped (cancelled)" in grey.
	GlueNewestRunStopped = "a9s-demo-s3-etl"
	GlueInFlightNewest   = "acme-etl-orders"
)

func init() {
	Register(Pin{ShortName: "glue", Rows: 7, Issues: 3})
}
