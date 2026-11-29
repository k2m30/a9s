// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// athena_issue_enrichment.go — Wave 2 issue enrichment for the athena resource type.
package aws

import (
	"cmp"
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	athenatypes "github.com/aws/aws-sdk-go-v2/service/athena/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// athena canonical FindingCodes. Enforcement and result encryption are two
// independent settings, so they are two findings: a workgroup can fail either
// without the other, and one merged phrase could name only the first.
const (
	athenaCodeSettingsNotEnforced domain.FindingCode = "athena.settings-not-enforced"
	athenaCodeResultsUnencrypted  domain.FindingCode = "athena.results-unencrypted"
)

// EnrichAthenaWorkGroup runs athenaSignals: GetWorkGroup per workgroup, whose
// governance and security settings raise the two findings below.
//
// Findings:
//   - WorkGroup.Configuration.EnforceWorkGroupConfiguration == false and
//     EnableMinimumEncryptionConfiguration not true → "~",
//     athenaCodeSettingsNotEnforced.
//   - WorkGroup.Configuration.ResultConfiguration.EncryptionConfiguration == nil,
//     on a workgroup not using Athena owned storage → "~",
//     athenaCodeResultsUnencrypted, carrying the result location so the row
//     names where the unencrypted output lands.
func EnrichAthenaWorkGroup(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, athenaSignals...)
}

var athenaSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[*athenatypes.WorkGroupConfiguration]{
		Name:    "GetWorkGroup",
		Codes:   []domain.FindingCode{athenaCodeSettingsNotEnforced, athenaCodeResultsUnencrypted},
		Applies: func(_ SignalPass, r resource.Resource) bool { return describedRow(r) && athenaWorkGroupName(r) != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*athenatypes.WorkGroupConfiguration, error) {
			if p.Clients.Athena == nil {
				return nil, nil
			}
			out, err := p.Clients.Athena.GetWorkGroup(ctx, &athena.GetWorkGroupInput{WorkGroup: aws.String(athenaWorkGroupName(r))})
			if err != nil {
				return nil, err
			}
			if out.WorkGroup == nil || out.WorkGroup.Configuration == nil {
				return nil, UnusableAnswerErr{Call: "GetWorkGroup", Field: "workgroup configuration"}
			}
			return out.WorkGroup.Configuration, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, cfg *athenatypes.WorkGroupConfiguration) error {
			if cfg == nil {
				return nil
			}
			// EnforceWorkGroupConfiguration defaults to true; false means callers
			// can bypass settings, unless minimum encryption pins the encryption
			// floor every query must meet.
			if cfg.EnforceWorkGroupConfiguration != nil && !*cfg.EnforceWorkGroupConfiguration && !aws.ToBool(cfg.EnableMinimumEncryptionConfiguration) {
				setWave2Finding(out, r.ID, athenaCodeSettingsNotEnforced, nil)
			}
			// Results in Athena owned storage are encrypted whatever the
			// workgroup asks for — an AWS owned key when it names none — so the
			// S3-side encryption setting decides nothing for such a workgroup.
			managedResults := cfg.ManagedQueryResultsConfiguration != nil && cfg.ManagedQueryResultsConfiguration.Enabled
			if !managedResults && (cfg.ResultConfiguration == nil || cfg.ResultConfiguration.EncryptionConfiguration == nil) {
				var rows []domain.DetailRow
				if loc := aws.ToString(resultOutputLocation(cfg)); loc != "" {
					rows = append(rows, domain.DetailRow{Label: "Results written to", Value: loc, Tier: "~"})
				}
				setWave2Finding(out, r.ID, athenaCodeResultsUnencrypted, rows)
			}
			return nil
		},
	},
}

func athenaWorkGroupName(r resource.Resource) string {
	return cmp.Or(r.Fields["workgroup_name"], r.ID)
}

// resultOutputLocation returns the workgroup's configured result location, or
// nil when the workgroup has no result configuration at all.
func resultOutputLocation(cfg *athenatypes.WorkGroupConfiguration) *string {
	if cfg.ResultConfiguration == nil {
		return nil
	}
	return cfg.ResultConfiguration.OutputLocation
}
