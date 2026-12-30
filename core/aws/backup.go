// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/backup"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// FetchBackupPlansPage fetches a single page of Backup plans.
func FetchBackupPlansPage(ctx context.Context, api BackupListBackupPlansAPI, continuationToken string) (resource.FetchResult, error) {
	// A session that never wired Backup is an empty page, not a crash. Every
	// sibling fetcher guards the same way, and the coverage join then sees no
	// cache entry, which it reads as "cannot tell".
	if api == nil {
		return resource.FetchResult{}, nil
	}
	input := &backup.ListBackupPlansInput{
		MaxResults: aws.Int32(DefaultPageSize),
	}
	if continuationToken != "" {
		input.NextToken = &continuationToken
	}

	output, err := api.ListBackupPlans(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("fetching Backup plans: %w", err)
	}

	selectionAPI, _ := api.(BackupListBackupSelectionsAPI)
	getSelectionAPI, _ := api.(BackupGetBackupSelectionAPI)
	optIn := backupRegionOptIn(ctx, api)

	var resources []resource.Resource
	var failures []Failure

	for _, got := range readEach(ctx, output.BackupPlansList, func(ctx context.Context, plan backuptypes.BackupPlansListMember) (backupSelections, error) {
		return enumerateBackupSelections(ctx, selectionAPI, getSelectionAPI, aws.ToString(plan.BackupPlanId))
	}) {
		plan := got.item
		planName := ""
		if plan.BackupPlanName != nil {
			planName = *plan.BackupPlanName
		}

		planID := ""
		if plan.BackupPlanId != nil {
			planID = *plan.BackupPlanId
		}

		creationDate := ""
		if plan.CreationDate != nil {
			creationDate = domain.TimeValue(*plan.CreationDate)
		}

		lastExecution := ""
		if plan.LastExecutionDate != nil {
			lastExecution = domain.TimeValue(*plan.LastExecutionDate)
		}

		for _, err := range leafErrors(got.err) {
			failures = append(failures, FailedCall(planID, err))
		}

		resources = append(resources, resource.Resource{
			ID:   planID,
			Name: planName,
			Fields: map[string]string{
				"plan_name":      planName,
				"plan_id":        planID,
				"creation_date":  creationDate,
				"last_execution": lastExecution,
			},
			RawStruct: BackupPlanRow{BackupPlansListMember: plan, Selections: got.answer.read, selectionsComplete: got.answer.complete, optIn: optIn},
		})
	}

	nextToken := ""
	isTruncated := false
	if output.NextToken != nil {
		nextToken = *output.NextToken
		isTruncated = true
	}

	totalHint := len(resources)
	if isTruncated {
		totalHint = -1
	}

	return resource.FetchResult{
		Resources: resources,
		Pagination: &resource.PaginationMeta{
			IsTruncated: isTruncated,
			NextToken:   nextToken,
			PageSize:    len(resources),
			TotalHint:   totalHint,
		},
	}, AggregateFailures("backup: plan selections", failures, len(resources))
}

// BackupPlanRow is a backup plan row's RawStruct: the plan as listed, plus
// every selection of it the fetcher read. Coverage is decided per selection,
// so each selection is kept whole.
type BackupPlanRow struct {
	backuptypes.BackupPlansListMember
	Selections []backuptypes.BackupSelection

	selectionsComplete bool
	// optIn is the Region's ResourceTypeOptInPreference; nil when it was not
	// read.
	optIn map[string]bool
}

// backupRegionOptIn reads which resource types AWS Backup is switched on for
// in the Region, or nil when the call is refused.
func backupRegionOptIn(ctx context.Context, api BackupListBackupPlansAPI) map[string]bool {
	settingsAPI, ok := api.(BackupDescribeRegionSettingsAPI)
	if !ok {
		return nil
	}
	out, err := settingsAPI.DescribeRegionSettings(ctx, &backup.DescribeRegionSettingsInput{})
	// Every coverage reader turns a nil map into "cannot tell" where the opt-in
	// decides.
	// no finding: the nil return is the recorder.
	if err != nil || out == nil || out.ResourceTypeOptInPreference == nil {
		return nil
	}
	return out.ResourceTypeOptInPreference
}

// backupSelections is the selections of a plan that were read; complete says
// they are all of them. A selection that was read covers what it covers
// whatever the unread ones say.
type backupSelections struct {
	read     []backuptypes.BackupSelection
	complete bool
}

// enumerateBackupSelections reads every selection of the plan. The error joins
// every call that failed; a selection deleted since the list call, and a list
// cut at the page cap, leave the answer incomplete and are no failure.
func enumerateBackupSelections(
	ctx context.Context,
	selectionAPI BackupListBackupSelectionsAPI,
	getSelectionAPI BackupGetBackupSelectionAPI,
	planID string,
) (backupSelections, error) {
	if selectionAPI == nil || getSelectionAPI == nil || planID == "" {
		return backupSelections{}, nil
	}
	members, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]backuptypes.BackupSelectionsListMember, *string, error) {
		out, err := selectionAPI.ListBackupSelections(ctx, &backup.ListBackupSelectionsInput{
			BackupPlanId: aws.String(planID),
			NextToken:    token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.BackupSelectionsList, out.NextToken, nil
	})
	sels := backupSelections{complete: complete}
	var errs []error
	if err != nil && !IsNotFoundErr(err) {
		errs = append(errs, err)
	}
	named := slices.DeleteFunc(members, func(sel backuptypes.BackupSelectionsListMember) bool { return sel.SelectionId == nil })
	for _, got := range readEach(ctx, named, func(ctx context.Context, sel backuptypes.BackupSelectionsListMember) (*backuptypes.BackupSelection, error) {
		out, err := getSelectionAPI.GetBackupSelection(ctx, &backup.GetBackupSelectionInput{
			BackupPlanId: aws.String(planID),
			SelectionId:  sel.SelectionId,
		})
		if err != nil {
			return nil, err
		}
		if out == nil || out.BackupSelection == nil {
			return nil, UnusableAnswerErr{Call: "GetBackupSelection", Field: "backup selection"}
		}
		return out.BackupSelection, nil
	}) {
		if got.err == nil {
			sels.read = append(sels.read, *got.answer)
			continue
		}
		sels.complete = false
		if !IsNotFoundErr(got.err) {
			errs = append(errs, got.err)
		}
	}
	return sels, errors.Join(errs...)
}
