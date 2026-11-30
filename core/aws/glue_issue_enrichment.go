// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// glue_issue_enrichment.go — Wave 2 issue enrichment for the glue resource type.
package aws

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// glue canonical FindingCodes.
const (
	glueCodeLatestRunFailed domain.FindingCode = "glue.latest-run-failed"
	// glueCodeSecurityConfigEncryptionOff — the security configuration the
	// job names leaves S3, CloudWatch Logs or job bookmark encryption off.
	glueCodeSecurityConfigEncryptionOff domain.FindingCode = "glue.security-configuration-encryption-off"

	glueRowJobBookmarks = "Job bookmarks"
)

// glueSecurityConfigOffRows names each target the security configuration
// leaves without a key the account controls: an S3 setting that is absent or
// DISABLED, and a CloudWatch or job bookmark setting that is absent or
// DISABLED. It returns nil when every target is on.
func glueSecurityConfigOffRows(cfg *gluetypes.SecurityConfiguration) []domain.DetailRow {
	var ec gluetypes.EncryptionConfiguration
	if cfg != nil && cfg.EncryptionConfiguration != nil {
		ec = *cfg.EncryptionConfiguration
	}
	tier := tierOf(glueCodeSecurityConfigEncryptionOff)
	var rows []domain.DetailRow
	if !slices.ContainsFunc(ec.S3Encryption, func(e gluetypes.S3Encryption) bool {
		return e.S3EncryptionMode != "" && e.S3EncryptionMode != gluetypes.S3EncryptionModeDisabled
	}) {
		rows = append(rows, domain.DetailRow{Label: "S3 output", Value: "not encrypted", Tier: tier})
	}
	if ec.CloudWatchEncryption == nil || ec.CloudWatchEncryption.CloudWatchEncryptionMode == "" ||
		ec.CloudWatchEncryption.CloudWatchEncryptionMode == gluetypes.CloudWatchEncryptionModeDisabled {
		rows = append(rows, domain.DetailRow{Label: "CloudWatch logs", Value: "not encrypted", Tier: tier})
	}
	if ec.JobBookmarksEncryption == nil || ec.JobBookmarksEncryption.JobBookmarksEncryptionMode == "" ||
		ec.JobBookmarksEncryption.JobBookmarksEncryptionMode == gluetypes.JobBookmarksEncryptionModeDisabled {
		rows = append(rows, domain.DetailRow{Label: glueRowJobBookmarks, Value: "not encrypted", Tier: tier})
	}
	return rows
}

// EnrichGlueJobStatus runs glueSignals: GetJobRuns(max:1) per job, whose
// newest run's Status phrase from the glue_runs table lands in last_run and
// raises the latest-run-failed finding when that run failed, and the security
// configuration each job names, read once per name.
func EnrichGlueJobStatus(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, glueSignals...)
}

var glueSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[[]gluetypes.JobRun]{
		Name:    "GetJobRuns",
		Codes:   []domain.FindingCode{glueCodeLatestRunFailed},
		Fields:  []string{"last_run"},
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.Name != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) ([]gluetypes.JobRun, error) {
			if p.Clients.Glue == nil {
				return nil, nil
			}
			out, err := firstPage(func() (*glue.GetJobRunsOutput, error) {
				return p.Clients.Glue.GetJobRuns(ctx, &glue.GetJobRunsInput{
					JobName:    aws.String(r.Name),
					MaxResults: aws.Int32(1),
				})
			})
			if err != nil {
				return nil, err
			}
			return out.JobRuns, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, runs []gluetypes.JobRun) error {
			if len(runs) == 0 {
				return nil
			}
			run := runs[0]
			setLatestItem(out, r.ID, "last_run", "glue_runs", string(run.JobRunState), glueCodeLatestRunFailed, func(string) []domain.DetailRow {
				var rows []domain.DetailRow
				if run.CompletedOn != nil {
					rows = append(rows, domain.DetailRow{Label: "Ended", Value: run.CompletedOn.UTC().Format(domain.TimeLayout)})
				}
				if run.ErrorMessage != nil && *run.ErrorMessage != "" {
					rows = append(rows, domain.DetailRow{Label: "Error", Value: *run.ErrorMessage, Tier: "!"})
				}
				return rows
			})
			return nil
		},
	},
	// Many jobs name one security configuration, so it is read once per name.
	&Signal[*gluetypes.SecurityConfiguration]{
		Name:  "GetSecurityConfiguration",
		Codes: []domain.FindingCode{glueCodeSecurityConfigEncryptionOff},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			return glueSecurityConfigName(r) != "" && catalog.AppliesToRow("glue", glueCodeSecurityConfigEncryptionOff, r)
		},
		Key: glueSecurityConfigName,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*gluetypes.SecurityConfiguration, error) {
			api, ok := p.Clients.Glue.(GlueGetSecurityConfigurationAPI)
			if !ok {
				return nil, nil
			}
			out, err := api.GetSecurityConfiguration(ctx, &glue.GetSecurityConfigurationInput{Name: aws.String(glueSecurityConfigName(r))})
			if err != nil {
				return nil, err
			}
			if out.SecurityConfiguration == nil {
				return nil, UnusableAnswerErr{Call: "GetSecurityConfiguration", Field: "security configuration"}
			}
			return out.SecurityConfiguration, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, cfg *gluetypes.SecurityConfiguration) error {
			if cfg == nil {
				return nil
			}
			if rows := glueSecurityConfigOffRows(cfg); len(rows) > 0 {
				setWave2Finding(out, r.ID, glueCodeSecurityConfigEncryptionOff, rows)
			}
			return nil
		},
	},
}

func glueSecurityConfigName(r resource.Resource) string {
	job, _ := assertStruct[gluetypes.Job](r.RawStruct)
	return aws.ToString(job.SecurityConfiguration)
}
