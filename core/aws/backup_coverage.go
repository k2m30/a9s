// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// backup_coverage.go — the backup-plan coverage join, shared by every type
// that reports whether a backup plan selects it.
package aws

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// addBackupCoverage reports every resource no cached backup plan selects.
//
// It answers from the cached backup list, so it inherits that list's states: a
// list nobody fetched and a list cut short both mean a plan this resource
// matches may sit on a page nobody read, so every row is marked not inspected
// instead. A list read to the end reports, including when it is empty — an
// account with no plans covers nothing, and that is knowledge rather than a
// gap.
//
// targetsOf gives what a selection is evaluated against for each row: the
// resource itself and each parent a plan backs it up through, the same
// targets the type's backup pivot evaluates. A plan covering any of them
// covers the row. A row no plan covers and some plan might is marked not
// inspected, naming the check that could still decide it.
func addBackupCoverage(
	cache resource.ResourceCache,
	code domain.FindingCode,
	resources []resource.Resource,
	targetsOf func(resource.Resource) []backupTarget,
	result *IssueEnricherResult,
) {
	plans, check := completeList(cache, "backup")
	if check != "" {
		for _, r := range resources {
			markUninspected(result, r.ID, check)
		}
		return
	}
	for _, r := range resources {
		if r.ID == "" {
			continue
		}
		covered, open, undecided := false, false, ""
		for _, t := range targetsOf(r) {
			// An empty ARN decides nothing unless there is no plan to decide
			// against, the same rule backupPivot applies.
			if t.arn == "" && len(plans) > 0 {
				open, undecided = true, cmp.Or(undecided, t.unread)
				continue
			}
			ids, check := backupPlansCovering(plans, t)
			covered = covered || len(ids) > 0
			if check != "" {
				open, undecided = true, cmp.Or(undecided, check)
			}
		}
		switch {
		case covered:
		case !open:
			setWave2Finding(result, r.ID, code, []domain.DetailRow{{Label: "Backup plans", Value: "0"}})
		default:
			markUninspected(result, r.ID, undecided)
		}
	}
}

// scratchVerdict is one row's answer from a join that writes a result of its
// own (the backup coverage join, the snapshot cross-reference), for a signal
// that declares it: the findings it raised, and the cause it could not
// decide the row through when unread.
type scratchVerdict struct {
	findings []domain.Finding
	details  map[domain.FindingCode]domain.AttentionDetail
	cause    string
	unread   bool
}

func scratchVerdicts(rows []resource.Resource, join func(*IssueEnricherResult) error) (map[string]scratchVerdict, error) {
	scratch := newRowResult()
	err := join(&scratch)
	verdicts := make(map[string]scratchVerdict, len(rows))
	for _, r := range rows {
		cause, unread := scratch.TruncatedIDs[r.ID]
		verdicts[r.ID] = scratchVerdict{findings: scratch.Findings[r.ID], details: scratch.AttentionDetails[r.ID], cause: cause, unread: unread}
	}
	return verdicts, err
}

// backupCoverageSignal is the backup coverage signal of a type whose rows
// carry an ARN but no tags: the join over the cached backup list, row by row,
// reading a row's tags through tagReader (nil when the type's own client
// cannot read them) only where a plan's tag clause can change the answer.
// The rows that need no tag read are Free, so the cap is spent on tag reads
// alone; a row whose tags were not read names op as its unread check. The tag
// read names the row's own ARN, so its not-found answer is the row gone.
func backupCoverageSignal(code domain.FindingCode, targetOf func(resource.Resource) backupTarget, op string, tagReader func(*ServiceClients) backupTagReader) signal {
	untagged := func(r resource.Resource) backupTarget {
		t := targetOf(r)
		if t.arn != "" {
			t.unread = op
		}
		return t
	}
	readTags := func(p SignalPass, r resource.Resource) backupTagReader {
		if p.Clients == nil || r.ID == "" || untagged(r).arn == "" {
			return nil
		}
		plans := backupPlansOf(p)
		if plans.check != "" || plans.incomplete {
			return nil
		}
		if ids, undecided := backupPlansCovering(plans.rows, untagged(r)); len(ids) > 0 || undecided == "" {
			return nil
		}
		return tagReader(p.Clients)
	}
	return &Signal[scratchVerdict]{
		Name:  "backup coverage",
		Codes: []domain.FindingCode{code},
		Free:  func(p SignalPass, r resource.Resource) bool { return readTags(p, r) == nil },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (scratchVerdict, error) {
			t := untagged(r)
			if read := readTags(p, r); read != nil {
				tags, err := read(ctx, t.arn)
				if err != nil {
					return scratchVerdict{}, goneIfNotFound(err)
				}
				t.tags, t.unread = tags, ""
			}
			rows := []resource.Resource{r}
			verdicts, err := scratchVerdicts(rows, func(result *IssueEnricherResult) error {
				addBackupCoverage(p.Cache, code, rows, func(resource.Resource) []backupTarget { return []backupTarget{t} }, result)
				return nil
			})
			return verdicts[r.ID], err
		},
		Judge: judgeScratchVerdict,
	}
}

// backupPlans is read once per pass: every row's coverage joins the same
// list.
type backupPlans struct {
	rows       []resource.Resource
	check      string
	incomplete bool
}

func backupPlansOf(p SignalPass) backupPlans {
	plans, _ := passOnce(p, "backup/plans", func() (backupPlans, error) {
		rows, check := completeList(p.Cache, "backup")
		return backupPlans{rows: rows, check: check, incomplete: backupPlansIncomplete(rows)}, nil
	})
	return plans
}

func judgeScratchVerdict(out *IssueEnricherResult, r resource.Resource, v scratchVerdict) error {
	out.Findings[r.ID] = append(out.Findings[r.ID], v.findings...)
	if len(v.details) > 0 {
		if out.AttentionDetails == nil {
			out.AttentionDetails = make(map[string]map[domain.FindingCode]domain.AttentionDetail)
		}
		out.AttentionDetails[r.ID] = maps.Clone(v.details)
	}
	if v.unread {
		return notInspected(v.cause)
	}
	return nil
}

// backupTagReader answers one resource's tags from its own service, for the
// types whose list call does not return them.
type backupTagReader func(ctx context.Context, arn string) (map[string]string, error)

// backupPlansIncomplete reports whether any plan's selections were not all
// read. Such a plan may select anything, so it cannot support "not covered".
func backupPlansIncomplete(plans []resource.Resource) bool {
	return slices.ContainsFunc(plans, func(plan resource.Resource) bool {
		_, complete := BackupPlanSelections(plan)
		return !complete
	})
}

// backupTargetFromFields is targetOf for every type whose fetcher puts the
// ARN, and for a cluster the engine, on the row; describe is the call that
// returns the ARN.
func backupTargetFromFields(describe string) func(resource.Resource) backupTarget {
	return func(r resource.Resource) backupTarget {
		t := backupTarget{arn: r.Fields["arn"], engine: r.Fields["engine"]}
		if t.arn == "" {
			t.unread = describe
		}
		return t
	}
}
