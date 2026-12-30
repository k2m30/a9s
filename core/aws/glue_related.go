// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// glue_related.go contains Glue Job related-resource checker functions.
package aws

import (
	"cmp"
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// checkGlueRole extracts the Role from the Glue Job RawStruct. The value may be
// a full ARN (arn:aws:iam::…:role/name) or a plain role name. The role name is
// extracted from the last path segment of an ARN, or used directly if no "/" is present.
// The role cache is then searched by name.
func checkGlueRole(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	job, ok := assertStruct[gluetypes.Job](res.RawStruct)
	if !ok {
		return NotRead("role")
	}
	if job.Role == nil || *job.Role == "" {
		return foundNone("role", "job.Role")
	}
	// The job's Role ARN normalizes to the role name, which is the role's
	// Resource.ID, so it resolves by identity.
	return relatedRefs("role", []string{*job.Role}, refContext(clients, cache, "role"))
}

func checkGlueAlarms(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	return alarmIDsByDimension(ctx, clients, cache, "glue", res)
}

// checkGlueLogs counts the log groups the job writes to: the shared
// /aws-glue/jobs/output and /aws-glue/jobs/error, and, with continuous logging
// on (--enable-continuous-cloudwatch-log), the --continuous-log-logGroup it
// names, "/aws-glue/jobs/logs-v2" when it names none
// (https://docs.aws.amazon.com/glue/latest/dg/monitor-continuous-logging-enable.html).
func checkGlueLogs(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	groups := []string{"/aws-glue/jobs/output", "/aws-glue/jobs/error"}
	if job, ok := assertStruct[gluetypes.Job](res.RawStruct); ok && job.DefaultArguments["--enable-continuous-cloudwatch-log"] == "true" {
		groups = append(groups, cmp.Or(job.DefaultArguments["--continuous-log-logGroup"], "/aws-glue/jobs/logs-v2"))
	}
	logList, truncated, err := relatedResourcesFor(ctx, clients, cache, "logs")
	if err != nil {
		return ReadFailed("logs", err)
	}
	if logList == nil {
		return NotRead("logs")
	}
	var ids []string
	for _, logRes := range logList {
		if slices.Contains(groups, logRes.ID) {
			ids = append(ids, logRes.ID)
		}
	}
	return relatedResultTrunc("logs", ids, truncated)
}

// checkGlueCFN calls glue:GetTags(resourceArn) and looks up the
// aws:cloudformation:stack-name tag in the cfn cache.
// Job ARN: arn:<partition>:glue:REGION:ACCOUNT:job/NAME.
func checkGlueCFN(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	jobName := res.ID
	if jobName == "" {
		return keyMissing("cfn", "jobName")
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.Glue == nil {
		return NotRead("cfn")
	}
	region := sessionRegion(c)
	account := accountIDFromClients(ctx, c, c.IdentityStore())
	if account == "" || region == "" {
		// Identity or region unresolved (STS GetCallerIdentity failed or is
		// unavailable; the session recorded no region): a job ARN carries both
		// in segments of its own, so the ARN this checker needs cannot be
		// constructed and the result is unknown, not a real zero.
		return NotRead("cfn")
	}
	jobARN := "arn:" + PartitionForRegion(region) + ":glue:" + region + ":" + account + ":job/" + jobName
	tagAPI, ok := c.Glue.(GlueGetTagsAPI)
	if !ok {
		return NotRead("cfn")
	}
	out, err := tagAPI.GetTags(ctx, &glue.GetTagsInput{ResourceArn: aws.String(jobARN)})
	if err != nil {
		return ReadFailed("cfn", err)
	}
	stackName := out.Tags["aws:cloudformation:stack-name"]
	if stackName == "" {
		return foundNone("cfn", "stackName")
	}
	cfnList, truncated, err := relatedResourcesFor(ctx, clients, cache, "cfn")
	if err != nil {
		return ReadFailed("cfn", err)
	}
	if cfnList == nil {
		return NotRead("cfn")
	}
	var ids []string
	for _, cfnRes := range cfnList {
		if cfnRes.ID == stackName || cfnRes.Name == stackName || cfnRes.Fields["stack_name"] == stackName {
			ids = append(ids, cfnRes.ID)
			continue
		}
		rawCFN, cfnOk := assertStruct[cfntypes.Stack](cfnRes.RawStruct)
		if cfnOk && rawCFN.StackName != nil && *rawCFN.StackName == stackName {
			ids = append(ids, cfnRes.ID)
		}
	}
	return relatedResultTrunc("cfn", ids, truncated)
}

// checkGlueS3 extracts the S3 bucket referenced by the job's
// Command.ScriptLocation (s3://bucket/path/to/script.py). Forward lookup
// from gluetypes.Job.
func checkGlueS3(_ context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	job, ok := assertStruct[gluetypes.Job](res.RawStruct)
	if !ok {
		return NotRead("s3")
	}
	if job.Command == nil || job.Command.ScriptLocation == nil || *job.Command.ScriptLocation == "" {
		return foundNone("s3", "job.Command.ScriptLocation")
	}
	return relatedRefs("s3", []string{*job.Command.ScriptLocation}, refContext(clients, cache, "s3"))
}

// checkGlueKMS calls glue:GetSecurityConfiguration(name=Job.SecurityConfiguration)
// and extracts the KMS key ARNs from the encryption blocks (S3/CloudWatch/
// JobBookmarks). When the job has no SecurityConfiguration, Count: 0.
func checkGlueKMS(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	job, ok := assertStruct[gluetypes.Job](res.RawStruct)
	if !ok {
		return NotRead("kms")
	}
	if job.SecurityConfiguration == nil || *job.SecurityConfiguration == "" {
		return foundNone("kms", "job.SecurityConfiguration")
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.Glue == nil {
		return NotRead("kms")
	}
	secCfgAPI, ok := c.Glue.(GlueGetSecurityConfigurationAPI)
	if !ok {
		return NotRead("kms")
	}
	out, err := secCfgAPI.GetSecurityConfiguration(ctx, &glue.GetSecurityConfigurationInput{
		Name: aws.String(*job.SecurityConfiguration),
	})
	if err != nil {
		return ReadFailed("kms", err)
	}
	if out.SecurityConfiguration == nil || out.SecurityConfiguration.EncryptionConfiguration == nil {
		return foundNone("kms", "out.SecurityConfiguration.EncryptionConfiguration")
	}
	enc := out.SecurityConfiguration.EncryptionConfiguration
	var refs []string
	addKey := func(arn *string) {
		if arn != nil {
			refs = append(refs, *arn)
		}
	}
	if enc.CloudWatchEncryption != nil {
		addKey(enc.CloudWatchEncryption.KmsKeyArn)
	}
	if enc.JobBookmarksEncryption != nil {
		addKey(enc.JobBookmarksEncryption.KmsKeyArn)
	}
	for _, s := range enc.S3Encryption {
		addKey(s.KmsKeyArn)
	}
	return kmsRelated(ctx, clients, cache, refs)
}

// checkGlueSecrets counts the secrets the job names: Secrets Manager ARNs
// among its DefaultArguments, and the SECRET_ID of each connection it uses,
// "the secret ID used for the secret manager of credentials"
// (https://docs.aws.amazon.com/glue/latest/webapi/API_Connection.html), read
// with GetConnection and HidePassword set so no password leaves Glue.
func checkGlueSecrets(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	job, ok := assertStruct[gluetypes.Job](res.RawStruct)
	if !ok {
		return NotRead("secrets")
	}
	var refs []string
	for _, v := range job.DefaultArguments {
		if isSecret(v) {
			refs = append(refs, v)
		}
	}
	conns, connRefs := glueConnectionSecrets(ctx, clients, job)
	return relatedAnswer("secrets", joinReads(conns, readOf(listedRelated(ctx, clients, cache, "secrets", append(refs, connRefs...), false))))
}

// glueConnectionSecrets reads the SECRET_ID of every connection job uses, and
// what was read: a connection that could not be read leaves the answer short.
func glueConnectionSecrets(ctx context.Context, clients any, job gluetypes.Job) (relatedRead, []string) {
	if job.Connections == nil || len(job.Connections.Connections) == 0 {
		return relatedRead{}, nil
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.Glue == nil {
		return relatedRead{unread: true}, nil
	}
	api, ok := c.Glue.(GlueGetConnectionAPI)
	if !ok {
		return relatedRead{unread: true}, nil
	}
	var refs []string
	var failures []Failure
	for _, got := range readEach(ctx, job.Connections.Connections, func(ctx context.Context, name string) (*glue.GetConnectionOutput, error) {
		return api.GetConnection(ctx, &glue.GetConnectionInput{Name: aws.String(name), HidePassword: true})
	}) {
		if got.err != nil {
			failures = append(failures, FailedCall(got.item, got.err))
			continue
		}
		if got.answer.Connection != nil {
			refs = append(refs, got.answer.Connection.ConnectionProperties["SECRET_ID"])
		}
	}
	n := len(job.Connections.Connections)
	return relatedRead{
		partial: len(failures) > 0,
		unread:  len(failures) == n,
		failure: AggregateFailures("glue-related: GetConnection", failures, n),
	}, refs
}
