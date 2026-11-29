// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// dbc_issue_enrichment.go — Wave 2 issue enrichment for the dbc resource type.
package aws

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/docdb"
	docdbtypes "github.com/aws/aws-sdk-go-v2/service/docdb/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// nowFunc is the time source for overdue-date checks. Tests override it to a
// fixed past/future anchor via package-level replacement.
var nowFunc = time.Now

// dbc canonical FindingCodes.
const (
	dbcCodeMaintenanceOverdue domain.FindingCode = "dbc.maintenance-overdue"
)

// EnrichDBCMaintenance runs dbcSignals: whether a backup plan covers each
// cluster, and DescribePendingMaintenanceActions (account-wide, paginated),
// which emits one Finding per dbc cluster with overdue maintenance.
// Severity "!" (Wave 2 "!" bumps the main-menu badge). A finding is "overdue" when either:
//   - AutoAppliedAfterDate is non-nil AND in the past, OR
//   - ForcedApplyDate is non-nil AND in the past.
//
// The merged status phrase (e.g. "maintenance overdue" alone, or
// "stopped (+1)" stacked over a Wave-1 finding) is computed at render time
// from r.Findings via domain.StatusPhrase; this enricher only emits Findings.
func EnrichDBCMaintenance(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, dbcSignals...)
}

var dbcSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// Coverage is judged whatever the cluster's own client is: a cluster is
	// selected by a plan or not, and the tag read it may need is skipped when
	// the client cannot make it.
	backupCoverageSignal(CodeDBCNotInBackupPlan, backupTargetFromFields("DescribeDBClusters"), "ListTagsForResource", func(c *ServiceClients) backupTagReader {
		if c.DocDB == nil {
			return nil
		}
		api, ok := c.DocDB.(DocDBListTagsForResourceAPI)
		if !ok {
			return nil
		}
		return func(ctx context.Context, arn string) (map[string]string, error) {
			return docdbTagsForARN(ctx, api, arn)
		}
	}),
	&Signal[[]docdbtypes.ResourcePendingMaintenanceActions]{
		Name:    "DescribePendingMaintenanceActions",
		Codes:   []domain.FindingCode{dbcCodeMaintenanceOverdue},
		Account: dbcPendingMaintenance,
		Judge: func(out *IssueEnricherResult, r resource.Resource, actions []docdbtypes.ResourcePendingMaintenanceActions) error {
			now := nowFunc()
			overdue := func(pa docdbtypes.PendingMaintenanceAction) bool {
				return pa.ForcedApplyDate != nil && pa.ForcedApplyDate.Before(now) ||
					pa.AutoAppliedAfterDate != nil && pa.AutoAppliedAfterDate.Before(now)
			}
			for _, action := range actions {
				if !slices.ContainsFunc(action.PendingMaintenanceActionDetails, overdue) {
					continue
				}
				// Every concrete fact (Action, Description, Earliest Target,
				// Apply Method) lives only in Rows so the Attention section does
				// not render duplicated content.
				var rows []domain.DetailRow
				for _, pa := range action.PendingMaintenanceActionDetails {
					if !overdue(pa) {
						continue
					}
					if pa.Action != nil && *pa.Action != "" {
						rows = append(rows, domain.DetailRow{Label: "Action", Value: *pa.Action, Tier: "!"})
					}
					if pa.OptInStatus != nil && *pa.OptInStatus != "" {
						rows = append(rows, domain.DetailRow{Label: "Apply Method", Value: *pa.OptInStatus})
					}
					if pa.AutoAppliedAfterDate != nil {
						rows = append(rows, domain.DetailRow{Label: "Earliest Target", Value: formatDate(pa.AutoAppliedAfterDate), Tier: "!"})
					} else if pa.ForcedApplyDate != nil {
						rows = append(rows, domain.DetailRow{Label: "Earliest Target", Value: formatDate(pa.ForcedApplyDate), Tier: "!"})
					}
					if pa.Description != nil && *pa.Description != "" {
						rows = append(rows, domain.DetailRow{Label: "Description", Value: *pa.Description})
					}
				}
				setWave2Finding(out, r.ID, dbcCodeMaintenanceOverdue, rows)
			}
			return nil
		},
	},
}

// dbcPendingMaintenance walks DescribePendingMaintenanceActions and answers
// each cluster one of its entries names with those entries. A page that fails
// ends the walk but keeps the pages already read.
func dbcPendingMaintenance(ctx context.Context, p SignalPass) (map[string][]docdbtypes.ResourcePendingMaintenanceActions, error) {
	if p.Clients == nil || p.Clients.DocDB == nil {
		return nil, nil
	}
	// clusterKeyOf names the row one pending-maintenance entry answers for, or
	// "" when it belongs to an instance or to a cluster this list does not
	// show: the longest matching ID, so specificity wins over a prefix.
	clusterKeyOf := func(action docdbtypes.ResourcePendingMaintenanceActions) string {
		if action.ResourceIdentifier == nil || !isClusterARN(*action.ResourceIdentifier) {
			return ""
		}
		key := ""
		for _, r := range p.Rows {
			if strings.HasSuffix(*action.ResourceIdentifier, ":"+r.ID) && len(r.ID) > len(key) {
				key = r.ID
			}
		}
		return key
	}
	var only *string
	if p.OnDemand && len(p.Rows) == 1 && p.Rows[0].Fields["arn"] != "" {
		only = aws.String(p.Rows[0].Fields["arn"])
	}
	actions, complete, err := PageAll(ctx, EnrichmentCap, func(ctx context.Context, token *string) ([]docdbtypes.ResourcePendingMaintenanceActions, *string, error) {
		out, err := p.Clients.DocDB.DescribePendingMaintenanceActions(ctx, &docdb.DescribePendingMaintenanceActionsInput{Marker: token, ResourceIdentifier: only})
		if err != nil {
			return nil, nil, err
		}
		return out.PendingMaintenanceActions, out.Marker, nil
	})
	if err == nil && !complete {
		err = errWalkCap
	}
	answers := make(map[string][]docdbtypes.ResourcePendingMaintenanceActions)
	for _, action := range actions {
		if key := clusterKeyOf(action); key != "" {
			answers[key] = append(answers[key], action)
		}
	}
	return answers, err
}

// isClusterARN reports whether ref is an RDS cluster ARN ("cluster:<id>");
// DocumentDB clusters carry the rds service in theirs.
func isClusterARN(ref string) bool {
	a, ok := ARNForService(ref, "rds")
	return ok && strings.HasPrefix(a.Resource, "cluster:")
}

// docdbTagsForARN reads one cluster's tags. DocumentDB and Aurora clusters
// both answer this call, and it returns the whole set in one response.
func docdbTagsForARN(ctx context.Context, api DocDBListTagsForResourceAPI, arn string) (map[string]string, error) {
	out, err := api.ListTagsForResource(ctx, &docdb.ListTagsForResourceInput{ResourceName: aws.String(arn)})
	if err != nil {
		return nil, err
	}
	tags := make(map[string]string, len(out.TagList))
	for _, t := range out.TagList {
		tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	return tags, nil
}
