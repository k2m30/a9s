// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// athena_related.go contains Athena WorkGroup related-resource checker functions.
package aws

import (
	"cmp"
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	athenatypes "github.com/aws/aws-sdk-go-v2/service/athena/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// athenaWorkGroupConfig is the workgroup's configuration: the one the list
// fetcher's GetWorkGroup put on the row, or, for a row that does not carry it,
// a GetWorkGroup of its own. A workgroup with no configuration reads as an
// empty one.
func athenaWorkGroupConfig(ctx context.Context, clients any, res resource.Resource) (*athenatypes.WorkGroupConfiguration, error) {
	if row, ok := assertStruct[AthenaWorkGroupRow](res.RawStruct); ok && row.configRead {
		return cmp.Or(row.Configuration, &athenatypes.WorkGroupConfiguration{}), nil
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.Athena == nil || res.ID == "" {
		return nil, errClientMissing
	}
	out, err := c.Athena.GetWorkGroup(ctx, &athena.GetWorkGroupInput{WorkGroup: aws.String(res.ID)})
	if err != nil {
		return nil, err
	}
	if out == nil || out.WorkGroup == nil {
		return nil, UnusableAnswerErr{Call: "GetWorkGroup", Field: "workgroup"}
	}
	return cmp.Or(out.WorkGroup.Configuration, &athenatypes.WorkGroupConfiguration{}), nil
}

// checkAthenaS3 calls athena:GetWorkGroup and extracts the result-output bucket
// from Configuration.ResultConfiguration.OutputLocation (form: s3://bucket/prefix).
func checkAthenaS3(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	cfg, err := athenaWorkGroupConfig(ctx, clients, res)
	if err != nil {
		return ReadFailed("s3", err)
	}
	if cfg.ResultConfiguration == nil || cfg.ResultConfiguration.OutputLocation == nil {
		return foundNone("s3", "cfg.ResultConfiguration.OutputLocation")
	}
	return namedRelated(ctx, clients, cache, "s3", []string{*cfg.ResultConfiguration.OutputLocation})
}

// checkAthenaKMS counts every key the workgroup encrypts with: query results
// in S3 (ResultConfiguration), results in Athena-owned storage
// (ManagedQueryResultsConfiguration) and customer content such as notebooks
// (CustomerContentEncryptionConfiguration)
// (https://docs.aws.amazon.com/athena/latest/APIReference/API_WorkGroupConfiguration.html).
func checkAthenaKMS(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	cfg, err := athenaWorkGroupConfig(ctx, clients, res)
	if err != nil {
		return ReadFailed("kms", err)
	}
	var keys []string
	if r := cfg.ResultConfiguration; r != nil && r.EncryptionConfiguration != nil {
		keys = append(keys, aws.ToString(r.EncryptionConfiguration.KmsKey))
	}
	if m := cfg.ManagedQueryResultsConfiguration; m != nil && m.EncryptionConfiguration != nil {
		keys = append(keys, aws.ToString(m.EncryptionConfiguration.KmsKey))
	}
	if cc := cfg.CustomerContentEncryptionConfiguration; cc != nil {
		keys = append(keys, aws.ToString(cc.KmsKey))
	}
	keys = nonEmpty(keys...)
	if len(keys) == 0 {
		return foundNone("kms", "cfg")
	}
	for i, k := range keys {
		keys[i] = kmsRefFromField(k, res.Type)
	}
	return namedByRegion(ctx, clients, cache, "kms", keys)
}

// checkAthenaLogs calls athena:GetWorkGroup and links the log group named by
// Configuration.MonitoringConfiguration.CloudWatchLoggingConfiguration when it
// is enabled — the only place Athena records where a workgroup writes logs.
func checkAthenaLogs(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	cfg, err := athenaWorkGroupConfig(ctx, clients, res)
	if err != nil {
		return ReadFailed("logs", err)
	}
	if cfg.MonitoringConfiguration == nil || cfg.MonitoringConfiguration.CloudWatchLoggingConfiguration == nil {
		return foundNone("logs", "cfg.MonitoringConfiguration.CloudWatchLoggingConfiguration")
	}
	cw := cfg.MonitoringConfiguration.CloudWatchLoggingConfiguration
	if !aws.ToBool(cw.Enabled) {
		return foundNone("logs", "cfg.MonitoringConfiguration.CloudWatchLoggingConfiguration.Enabled")
	}
	// Logging on with no LogGroup leaves the group to Athena, which names none
	// in the configuration.
	if aws.ToString(cw.LogGroup) == "" {
		return NotRead("logs")
	}
	return namedRelated(ctx, clients, cache, "logs", []string{*cw.LogGroup})
}

// checkAthenaRole calls athena:GetWorkGroup and extracts the ExecutionRole for
// Spark workgroups from Configuration.ExecutionRole.
func checkAthenaRole(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	cfg, err := athenaWorkGroupConfig(ctx, clients, res)
	if err != nil {
		return ReadFailed("role", err)
	}
	if cfg.ExecutionRole == nil || *cfg.ExecutionRole == "" {
		return foundNone("role", "cfg.ExecutionRole")
	}
	return namedRelated(ctx, clients, cache, "role", []string{*cfg.ExecutionRole})
}
