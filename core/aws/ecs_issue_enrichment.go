// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// ecs_issue_enrichment.go — Wave 2 issue enrichment for the ecs resource type.
package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ecs canonical FindingCodes.
const (
	ecsCodeClusterIssue domain.FindingCode = "ecs.cluster-issue"
)

// ecsAnswer is one describe call's answer: item is nil when the call named
// nothing for the row, read is false when the session has no ECS client.
type ecsAnswer[T any] struct {
	item *T
	read bool
}

// EnrichECSClusters runs ecsClusterSignals: DescribeClusters with
// Include=STATISTICS, raising findings for:
//   - pendingTasksCount > 0 → "~" finding (pending tasks indicate scheduling pressure)
//   - runningTasksCount == 0 && registeredContainerInstancesCount > 0 → "~" finding
//     (instances registered but nothing running — likely stuck deployment or misconfiguration)
func EnrichECSClusters(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, ecsClusterSignals...)
}

var ecsClusterSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[ecsAnswer[ecstypes.Cluster]]{
		Name:  "DescribeClusters",
		Codes: []domain.FindingCode{ecsCodeClusterIssue},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			return r.Fields["cluster_name"] != "" && describedRow(r)
		},
		// DescribeClusters accepts up to 100 cluster names per call.
		Batch: 100,
		Account: func(ctx context.Context, p SignalPass) (map[string]ecsAnswer[ecstypes.Cluster], error) {
			if p.Clients.ECS == nil {
				return nil, nil
			}
			names := make([]string, len(p.Rows))
			for i, r := range p.Rows {
				names[i] = r.Fields["cluster_name"]
			}
			out, err := p.Clients.ECS.DescribeClusters(ctx, &ecs.DescribeClustersInput{
				Clusters: names,
				Include:  []ecstypes.ClusterField{ecstypes.ClusterFieldStatistics},
			})
			if err != nil {
				return nil, err
			}
			answers := make(map[string]ecsAnswer[ecstypes.Cluster], len(p.Rows))
			for _, r := range p.Rows {
				a := ecsAnswer[ecstypes.Cluster]{read: true}
				for _, c := range out.Clusters {
					if aws.ToString(c.ClusterName) == r.Fields["cluster_name"] {
						a.item = &c
					}
				}
				answers[r.ID] = a
			}
			return answers, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a ecsAnswer[ecstypes.Cluster]) error {
			if !a.read {
				return nil
			}
			// A cluster the answer left out went away after the list call
			// (Failures "MISSING"): not inspected, and nothing failed.
			if a.item == nil {
				return notInspected("DescribeClusters")
			}
			status := aws.ToString(a.item.Status)
			if !catalog.Applies("ecs", ecsCodeClusterIssue, LifecycleClassOf("ecs", status), status, "") {
				return nil
			}
			var rows []domain.DetailRow
			if pending := a.item.PendingTasksCount; pending > 0 {
				rows = append(rows, domain.DetailRow{
					Label: "Pending Tasks",
					Value: fmt.Sprintf("%d tasks pending", pending),
					Tier:  "~",
				})
			}
			if running, registered := a.item.RunningTasksCount, a.item.RegisteredContainerInstancesCount; running == 0 && registered > 0 {
				rows = append(rows, domain.DetailRow{
					Label: "Tasks",
					Value: fmt.Sprintf("no running tasks (%d container instances registered)", registered),
					Tier:  "~",
				})
			}
			if len(rows) > 0 {
				setWave2Finding(out, r.ID, ecsCodeClusterIssue, rows)
			}
			return nil
		},
	},
}
