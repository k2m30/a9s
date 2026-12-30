// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	athenatypes "github.com/aws/aws-sdk-go-v2/service/athena/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// FetchAthenaWorkgroupsPage fetches a single page of Athena workgroups. When
// api also implements AthenaGetWorkGroupAPI, each workgroup is enriched with
// result_output_location (and any other per-config fields) so sibling
// checkers like checkS3Athena can resolve via cache scan. This is the
// related-panel contract: pivots pointing at athena must actually work.
// Cost: N+1 per page (bounded by DefaultPageSize; GetWorkGroup is cheap).
func FetchAthenaWorkgroupsPage(ctx context.Context, api AthenaListWorkGroupsAPI, continuationToken string) (resource.FetchResult, error) {
	input := &athena.ListWorkGroupsInput{
		MaxResults: aws.Int32(DefaultPageSize),
	}
	if continuationToken != "" {
		input.NextToken = &continuationToken
	}

	output, err := api.ListWorkGroups(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("fetching Athena workgroups: %w", err)
	}

	getAPI, _ := api.(AthenaGetWorkGroupAPI)

	var tally describeTally

	idOf := func(wg athenatypes.WorkGroupSummary) string { return aws.ToString(wg.Name) }
	listed := func(wg athenatypes.WorkGroupSummary, row AthenaWorkGroupRow, outputLocation, costCap string) resource.Resource {
		wgName := idOf(wg)
		state := string(wg.State)

		description := ""
		if wg.Description != nil {
			description = *wg.Description
		}

		creationTime := ""
		if wg.CreationTime != nil {
			creationTime = domain.TimeValue(*wg.CreationTime)
		}

		engineVersion := ""
		if wg.EngineVersion != nil && wg.EngineVersion.EffectiveEngineVersion != nil {
			engineVersion = *wg.EngineVersion.EffectiveEngineVersion
		}

		return withWave1(resource.Resource{
			ID:   wgName,
			Name: wgName,
			Fields: map[string]string{
				"workgroup_name":         wgName,
				"state":                  state,
				"description":            description,
				"creation_time":          creationTime,
				"engine_version":         engineVersion,
				"result_output_location": outputLocation,
				"cost_cap":               costCap,
			},
			RawStruct: row,
		}, withState("athena", state, nil)...)
	}
	// The result location and the cost cap live on the workgroup's
	// configuration, which ListWorkGroups does not carry: a row whose
	// GetWorkGroup did not answer holds neither, and a reader that takes
	// the empty cell for "none configured" states it about a
	// configuration nobody read.
	unread := func(wg athenatypes.WorkGroupSummary) resource.Resource {
		r := listed(wg, AthenaWorkGroupRow{WorkGroupSummary: wg}, "", "")
		r.Fields[athenaConfigUnreadField] = "true"
		return r
	}

	var resources []resource.Resource
	if getAPI == nil {
		for _, wg := range output.WorkGroups {
			resources = append(resources, unread(wg))
		}
	} else {
		resources = describeEach(ctx, &tally, "GetWorkGroup", output.WorkGroups, idOf, func(ctx context.Context, wg athenatypes.WorkGroupSummary) (*resource.Resource, error) {
			wgOut, err := getAPI.GetWorkGroup(ctx, &athena.GetWorkGroupInput{WorkGroup: wg.Name})
			if err != nil {
				return nil, err
			}
			if wgOut == nil || wgOut.WorkGroup == nil {
				return nil, UnusableAnswerErr{Call: "GetWorkGroup", Field: "workgroup"}
			}
			row := AthenaWorkGroupRow{WorkGroupSummary: wg, configRead: true}
			outputLocation, costCap := "", ""
			if cfg := wgOut.WorkGroup.Configuration; cfg != nil {
				row.Configuration = cfg
				if cfg.ResultConfiguration != nil && cfg.ResultConfiguration.OutputLocation != nil {
					outputLocation = *cfg.ResultConfiguration.OutputLocation
				}
				// A nil cutoff means the workgroup caps nothing: no byte
				// count is stored, rather than a zero-byte budget.
				if cfg.BytesScannedCutoffPerQuery != nil {
					costCap = domain.BytesValue(*cfg.BytesScannedCutoffPerQuery)
				}
			}
			r := listed(wg, row, outputLocation, costCap)
			return &r, nil
		}, func(wg athenatypes.WorkGroupSummary, err error) resource.Resource {
			return markDegraded(unread(wg), err)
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
	}, tally.err("athena: GetWorkGroup")
}

// AthenaWorkGroupRow is a workgroup row's RawStruct: the workgroup as listed,
// plus the configuration its GetWorkGroup returned, which every pivot of the
// workgroup reads instead of asking again.
type AthenaWorkGroupRow struct {
	athenatypes.WorkGroupSummary
	Configuration *athenatypes.WorkGroupConfiguration

	configRead bool
}

// athenaConfigUnreadField marks a workgroup row whose GetWorkGroup call did
// not answer during the list fetch.
const athenaConfigUnreadField = "result_config_unread"

// athenaConfigRead reports whether res carries the workgroup configuration
// the list fetcher joins: its result location and its cost cap.
func athenaConfigRead(res resource.Resource) bool {
	return res.Fields[athenaConfigUnreadField] != "true"
}
