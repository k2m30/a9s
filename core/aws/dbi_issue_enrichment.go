// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// dbi_issue_enrichment.go — Wave 2 enrichment for dbi: DescribePendingMaintenanceActions.
package aws

import (
	"context"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// dbi canonical FindingCodes.
const (
	dbiCodePendingMaintenance domain.FindingCode = "dbi.pending-maintenance"
	dbiCodeEngineDeprecated   domain.FindingCode = "dbi.engine-deprecated"
)

// EnrichDBIMaintenance runs dbiSignals: whether a backup plan covers each
// instance, DescribePendingMaintenanceActions (account-wide, paginated) for
// the instances with pending maintenance, and DescribeDBEngineVersions once
// per distinct (engine, version) pair for an engine version AWS no longer
// supports. The merged status phrase (e.g. "maintenance scheduled" alone, or
// "stopped (+1)" stacked over a Wave-1 finding) is computed at render time
// from r.Findings via domain.StatusPhrase.
func EnrichDBIMaintenance(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, dbiSignals...)
}

var dbiSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// Coverage is decided against the cached backup list, reading an
	// instance's tags only where a plan's tag clause can change the answer. A
	// type whose own API client is missing is still either selected by a plan
	// or not; the tag read it may need is skipped then.
	&Signal[backupVerdict]{
		Name:    "backup coverage",
		Codes:   []domain.FindingCode{CodeDBINotInBackupPlan},
		Account: dbiBackupCoverage,
		Judge:   judgeBackupVerdict,
	},
	&Signal[[]domain.DetailRow]{
		Name:    "DescribePendingMaintenanceActions",
		Codes:   []domain.FindingCode{dbiCodePendingMaintenance},
		Account: dbiPendingMaintenance,
		Judge: func(out *IssueEnricherResult, r resource.Resource, rows []domain.DetailRow) error {
			if rows != nil {
				setWave2Finding(out, r.ID, dbiCodePendingMaintenance, rows)
			}
			return nil
		},
	},
	// The (engine, version) pairs repeat heavily in a real fleet, so the
	// pair is the read's key: an N-instance fleet makes a handful of calls,
	// and a refused pair is one refused call.
	&Signal[versionSupport]{
		Name:  "DescribeDBEngineVersions",
		Codes: []domain.FindingCode{dbiCodeEngineDeprecated},
		Applies: func(r resource.Resource) bool {
			engine, version := dbiEngineOf(r)
			return engine != "" && version != ""
		},
		Key: func(r resource.Resource) string {
			engine, version := dbiEngineOf(r)
			return engine + " " + version
		},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (versionSupport, error) {
			if p.Clients == nil || p.Clients.RDS == nil {
				return versionSupported, nil
			}
			engine, version := dbiEngineOf(r)
			out, err := firstPage(func() (*rds.DescribeDBEngineVersionsOutput, error) {
				return p.Clients.RDS.DescribeDBEngineVersions(ctx, &rds.DescribeDBEngineVersionsInput{
					Engine:        aws.String(engine),
					EngineVersion: aws.String(version),
					// Without IncludeAll a deprecated version is simply absent
					// from the response, which reads the same as a typo. With
					// it, AWS returns the row and its Status says which it is.
					IncludeAll: aws.Bool(true),
				})
			})
			if err != nil {
				return versionUnread, err
			}
			return dbiEngineVersionSupport(out.DBEngineVersions, version), nil
		},
		// An instance on a version AWS does not list is not inspected
		// (versionSupportIn).
		Judge: func(out *IssueEnricherResult, r resource.Resource, support versionSupport) error {
			switch support {
			case versionUnlisted:
				return notInspected(checkVersionUnlisted)
			case versionEnded:
				engine, version := dbiEngineOf(r)
				setWave2Finding(out, r.ID, dbiCodeEngineDeprecated, []domain.DetailRow{{Label: "Engine", Value: engine + " " + version, Tier: tierOf(dbiCodeEngineDeprecated)}})
			}
			return nil
		},
	},
}

func dbiEngineOf(r resource.Resource) (engine, version string) {
	db, ok := assertStruct[rdstypes.DBInstance](r.RawStruct)
	if !ok {
		return "", ""
	}
	return aws.ToString(db.Engine), aws.ToString(db.EngineVersion)
}

func dbiBackupCoverage(ctx context.Context, p SignalPass) (map[string]backupVerdict, error) {
	var tagRead backupTagReader
	if p.Clients != nil && p.Clients.RDS != nil {
		if api, ok := p.Clients.RDS.(RDSListTagsForResourceAPI); ok {
			tagRead = func(ctx context.Context, arn string) (map[string]string, error) {
				return rdsTagsForARN(ctx, api, arn)
			}
		}
	}
	return backupVerdicts(p.Rows, func(result *IssueEnricherResult) error {
		targetOf, err := backupTagsAccessor(ctx, p.Cache, p.Rows, dbiBackupTarget, tagRead, result, "ListTagsForResource")
		addBackupCoverage(p.Cache, CodeDBINotInBackupPlan, p.Rows, oneBackupTarget(targetOf), result)
		return err
	})
}

// dbiPendingMaintenance walks DescribePendingMaintenanceActions and answers
// each instance one of its entries names with that entry's rows. A page that
// fails ends the walk but keeps the pages already read: the instances they
// name have real pending maintenance whatever happened afterwards. An
// on-demand check asks about its instance alone.
func dbiPendingMaintenance(ctx context.Context, p SignalPass) (map[string][]domain.DetailRow, error) {
	if p.Clients == nil || p.Clients.RDS == nil {
		return nil, nil
	}
	probeIDs := make([]string, 0, len(p.Rows))
	for _, r := range p.Rows {
		probeIDs = append(probeIDs, r.ID)
	}
	// instanceKeyOf names the row one pending-maintenance entry answers for,
	// or "" for a cluster, another RDS resource, or an instance this list does
	// not show: the longest matching ID, so specificity wins over a prefix.
	instanceKeyOf := func(action rdstypes.ResourcePendingMaintenanceActions) string {
		if action.ResourceIdentifier == nil || !isInstanceARN(*action.ResourceIdentifier) {
			return ""
		}
		key := ""
		for _, id := range probeIDs {
			if strings.HasSuffix(*action.ResourceIdentifier, ":"+id) && len(id) > len(key) {
				key = id
			}
		}
		return key
	}
	var only *string
	if p.OnDemand && len(p.Rows) == 1 {
		db, _ := assertStruct[rdstypes.DBInstance](p.Rows[0].RawStruct)
		only = db.DBInstanceArn
	}
	actions, complete, err := PageAll(ctx, EnrichmentCap, func(ctx context.Context, token *string) ([]rdstypes.ResourcePendingMaintenanceActions, *string, error) {
		out, err := p.Clients.RDS.DescribePendingMaintenanceActions(ctx, &rds.DescribePendingMaintenanceActionsInput{Marker: token, ResourceIdentifier: only})
		if err != nil {
			return nil, nil, err
		}
		return out.PendingMaintenanceActions, out.Marker, nil
	})
	if err == nil && !complete {
		err = errWalkCap
	}
	answers := make(map[string][]domain.DetailRow)
	for _, action := range actions {
		key := instanceKeyOf(action)
		if key == "" {
			continue
		}
		// Every concrete fact (Action, Description, Earliest Target, Apply
		// Method) lives only in Rows so the Attention section does not render
		// duplicated content.
		rows := answers[key]
		if rows == nil {
			rows = []domain.DetailRow{}
		}
		for _, pa := range action.PendingMaintenanceActionDetails {
			if pa.Action != nil && *pa.Action != "" {
				rows = append(rows, domain.DetailRow{Label: "Action", Value: *pa.Action, Tier: "~"})
			}
			if pa.OptInStatus != nil && *pa.OptInStatus != "" {
				rows = append(rows, domain.DetailRow{Label: "Apply Method", Value: *pa.OptInStatus})
			}
			if pa.AutoAppliedAfterDate != nil {
				rows = append(rows, domain.DetailRow{Label: "Earliest Target", Value: formatDate(pa.AutoAppliedAfterDate), Tier: "~"})
			} else if pa.ForcedApplyDate != nil {
				rows = append(rows, domain.DetailRow{Label: "Earliest Target", Value: formatDate(pa.ForcedApplyDate), Tier: "~"})
			}
			if pa.Description != nil && *pa.Description != "" {
				rows = append(rows, domain.DetailRow{Label: "Description", Value: *pa.Description})
			}
		}
		answers[key] = rows
	}
	return answers, err
}

// dbiEngineVersionSupport reads the DescribeDBEngineVersions answer for one
// (engine, version) pair through versionSupportIn: ended when no row AWS
// returned for the version says "available".
func dbiEngineVersionSupport(versions []rdstypes.DBEngineVersion, version string) versionSupport {
	listed := map[string][]rdstypes.DBEngineVersion{}
	if len(versions) > 0 {
		listed[version] = versions
	}
	return versionSupportIn(listed, nil, version, func(rows []rdstypes.DBEngineVersion) bool {
		return !slices.ContainsFunc(rows, func(v rdstypes.DBEngineVersion) bool { return strings.EqualFold(aws.ToString(v.Status), "available") })
	})
}

// rdsTagsForARN reads one RDS resource's tags. The call answers for instances
// and clusters alike, and returns the whole set in one response.
func rdsTagsForARN(ctx context.Context, api RDSListTagsForResourceAPI, arn string) (map[string]string, error) {
	out, err := api.ListTagsForResource(ctx, &rds.ListTagsForResourceInput{ResourceName: aws.String(arn)})
	if err != nil {
		return nil, err
	}
	tags := make(map[string]string, len(out.TagList))
	for _, t := range out.TagList {
		tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	return tags, nil
}

// dbiBackupTarget is what a backup selection has to name for the instance to
// be backed up. AWS Backup protects an Aurora, DocumentDB or Neptune instance
// through its cluster ("arn:aws:rds:*:*:db:*" selects none of them), so a
// cluster member is judged by the cluster's ARN, tags and engine. A row
// without its DBInstance cannot say which cluster an engine that always runs
// in one belongs to.
func dbiBackupTarget(r resource.Resource) backupTarget {
	t := backupTargetFromFields("DescribeDBInstances")(r)
	db, ok := assertStruct[rdstypes.DBInstance](r.RawStruct)
	if !ok {
		if rdsClusterOptInType(t.engine) != "" {
			return backupTarget{unread: "DescribeDBInstances"}
		}
		return t
	}
	if a, ok := ARNForService(t.arn, "rds"); ok && strings.HasPrefix(a.Resource, "db:") && dbiKind(r) == dbiKindClusterMember {
		a.Resource = "cluster:" + aws.ToString(db.DBClusterIdentifier)
		t.arn = a.String()
	}
	return t
}
