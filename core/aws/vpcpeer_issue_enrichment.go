// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// vpcpeer_issue_enrichment.go — Wave 2 cache-scan enrichment for vpc-peer.
//
// Zero AWS API calls: scans the already-loaded "rtb" cache instead of the
// fetcher's own client. Both derived signals are "~" background checks.
package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// vpc-peer.* Wave 2 FindingCodes.
const (
	vpcPeerCodeNoLocalRoute    domain.FindingCode = "vpc-peer.warn.no_local_route"
	vpcPeerCodeRouteBlackholed domain.FindingCode = "vpc-peer.warn.route_blackholed"
)

// EnrichVpcPeerRoutes cross-references each ACTIVE peering connection
// against the already-loaded "rtb" cache: zero routes referencing it fires
// "no local route to peer"; a route referencing it with State blackhole
// fires "route to peer blackholed" (blackhole takes precedence when a
// connection has both a blackholed route and no other route). Zero AWS API
// calls. The rtb list is read through completeList: when it is not whole,
// every active connection is marked not inspected, never guessed.
func EnrichVpcPeerRoutes(_ context.Context, _ *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	result := IssueEnricherResult{
		Findings:         make(map[string][]domain.Finding),
		AttentionDetails: make(map[string]map[domain.FindingCode]domain.AttentionDetail),
		TruncatedIDs:     make(map[string]string),
	}

	tables, check := completeList(cache, "rtb")

	blackholed := make(map[string]bool)
	routed := make(map[string]bool)
	for _, row := range tables {
		table, ok := assertStruct[ec2types.RouteTable](row.RawStruct)
		if !ok {
			check = checkListIncomplete("rtb")
			continue
		}
		for _, route := range table.Routes {
			pcxID := aws.ToString(route.VpcPeeringConnectionId)
			if pcxID == "" {
				continue
			}
			if route.State == ec2types.RouteStateBlackhole {
				blackholed[pcxID] = true
				continue
			}
			routed[pcxID] = true
		}
	}

	for _, res := range resources {
		if status := res.Fields["status"]; status == "" || !appliesAny("vpc-peer", status, vpcPeerCodeNoLocalRoute, vpcPeerCodeRouteBlackholed) {
			continue
		}
		switch {
		case check != "":
			markUninspected(&result, res.ID, check)
		case blackholed[res.ID]:
			setWave2Finding(&result, res.ID, vpcPeerCodeRouteBlackholed, nil)
		case routed[res.ID]:
		default:
			setWave2Finding(&result, res.ID, vpcPeerCodeNoLocalRoute, nil)
		}
	}

	return result, nil
}
