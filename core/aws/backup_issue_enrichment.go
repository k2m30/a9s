// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// backup_issue_enrichment.go — Wave 2 issue enrichment for the backup resource type.
package aws

import (
	"context"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/backup"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// backup canonical FindingCodes.
const (
	backupCodeJobFailed  domain.FindingCode = "backup.job-failed"
	backupCodeJobPartial domain.FindingCode = "backup.job-partial"
)

// EnrichBackupJobs runs backupSignals: ListBackupJobs (account-wide,
// paginated) and returns a Finding for each BackupPlanId that has a
// failed/aborted/expired/partial job in the last 24h.
// Severity "!" for FAILED/ABORTED/EXPIRED, "~" for PARTIAL.
func EnrichBackupJobs(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, backupSignals...)
}

// backupPlanJobs is what the walk found for one plan. A plan's jobs are
// spread over the walk, so a walk that stopped early leaves every plan
// uninspected, even the ones it found jobs for; cut is the check that stopped
// it, empty when the walk read every page.
type backupPlanJobs struct {
	failed  []backuptypes.BackupJob
	partial []backuptypes.BackupJob
	total   int
	cut     string
}

var backupSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[backupPlanJobs]{
		Name:    "ListBackupJobs",
		Codes:   []domain.FindingCode{backupCodeJobFailed, backupCodeJobPartial},
		Fields:  []string{"status"},
		Account: backupPlanJobsLast24h,
		Judge:   judgeBackupPlanJobs,
	},
}

func backupPlanJobsLast24h(ctx context.Context, p SignalPass) (map[string]backupPlanJobs, error) {
	if p.Clients.Backup == nil {
		return nil, nil
	}
	// The 24h window is filtered server-side so AWS returns only
	// the jobs we care about. Without this, accounts with months of job
	// history scan far more pages than needed and hit EnrichmentCap early,
	// reporting a cut walk even when zero issues exist in the window.
	cutoff := time.Now().Add(-backupJobLookbackHours * time.Hour)
	allJobs, complete, err := PageAll(ctx, EnrichmentCap, func(ctx context.Context, token *string) ([]backuptypes.BackupJob, *string, error) {
		out, err := p.Clients.Backup.ListBackupJobs(ctx, &backup.ListBackupJobsInput{
			ByCreatedAfter: &cutoff,
			NextToken:      token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.BackupJobs, out.NextToken, nil
	})
	// ListBackupJobs filters by no plan, so an on-demand check walks the same
	// pages and stops at the same page.
	if err == nil && !complete {
		err = errPageCap
	}
	cut := ""
	if err != nil {
		cut, _, _ = skipCause("", err)
	}

	plans := make(map[string]backupPlanJobs)
	for _, job := range allJobs {
		if job.CreationDate == nil || job.CreatedBy == nil || job.CreatedBy.BackupPlanId == nil {
			continue
		}
		planID := *job.CreatedBy.BackupPlanId
		if planID == "" || job.CreationDate.Before(cutoff) {
			continue
		}
		b := plans[planID]
		b.cut = cut
		b.total++
		switch job.State {
		case backuptypes.BackupJobStateFailed,
			backuptypes.BackupJobStateExpired,
			backuptypes.BackupJobStateAborted:
			b.failed = append(b.failed, job)
		case backuptypes.BackupJobStatePartial:
			b.partial = append(b.partial, job)
		}
		plans[planID] = b
	}
	return plans, err
}

func judgeBackupPlanJobs(out *IssueEnricherResult, r resource.Resource, b backupPlanJobs) error {
	failedCount := len(b.failed)
	partialCount := len(b.partial)
	// A cut walk counted only the jobs it read: every count is a floor.
	count := resource.FormatExact
	if b.cut != "" {
		count = resource.FormatTruncated
	}
	failed, partial, total := count(failedCount), count(partialCount), count(b.total)
	switch {
	case failedCount >= 1:
		// The status cell says what the finding says, read off the same
		// declaration, so the cell and the phrase cannot word the same
		// fact two ways.
		summary := fillPhrase(catalog.Phrase(backupCodeJobFailed), failed, strconv.Itoa(backupJobLookbackHours))

		// The two facts about the whole bucket lead, and the per-job rows
		// follow, because only the per-job list is unbounded: capRows
		// keeps the head of what it is given, so a fact placed after the
		// list would be the first thing a plan with many failures loses.
		var mostRecent *time.Time
		for _, j := range b.failed {
			if mostRecent == nil || j.CreationDate.After(*mostRecent) {
				mostRecent = j.CreationDate
			}
		}
		var rows []domain.DetailRow
		if mostRecent != nil {
			rows = append(rows, domain.DetailRow{
				Label: "Most recent",
				Value: mostRecent.UTC().Format("2006-01-02 15:04 UTC"),
				Tier:  "!",
			})
		}
		if partialCount > 0 {
			rows = append(rows, domain.DetailRow{
				Label: "Partial jobs",
				Value: partial,
				Tier:  "~",
			})
		}
		for _, job := range b.failed {
			rows = append(rows, domain.DetailRow{
				Label: "State",
				Value: domain.HumanizeStatusPhrase(string(job.State)),
				Tier:  "!",
			})
		}
		setWave2Finding(out, r.ID, backupCodeJobFailed, rows, failed, strconv.Itoa(backupJobLookbackHours))
		out.FieldUpdates[r.ID] = map[string]string{"status": summary}
	case partialCount >= 1:
		summary := fillPhrase(catalog.Phrase(backupCodeJobPartial), partial, total)
		rows := []domain.DetailRow{
			{Label: "Partial jobs", Value: partial, Tier: "~"},
			{Label: "Total jobs", Value: total, Tier: "~"},
		}
		setWave2Finding(out, r.ID, backupCodeJobPartial, rows, partial, total)
		out.FieldUpdates[r.ID] = map[string]string{"status": summary}
	}
	if b.cut != "" {
		return notInspected(b.cut)
	}
	return nil
}
