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
func EnrichVpcPeerRoutes(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, vpcPeerSignals...)
}

var vpcPeerSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[domain.FindingCode]{
		Name:  "route tables",
		Codes: []domain.FindingCode{vpcPeerCodeNoLocalRoute, vpcPeerCodeRouteBlackholed},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			status := r.Fields["status"]
			return status != "" && appliesAny("vpc-peer", status, vpcPeerCodeNoLocalRoute, vpcPeerCodeRouteBlackholed)
		},
		Account: vpcPeerRouteVerdicts,
		Judge: func(out *IssueEnricherResult, r resource.Resource, code domain.FindingCode) error {
			if code != "" {
				setWave2Finding(out, r.ID, code, nil)
			}
			return nil
		},
	},
}

// vpcPeerRouteVerdicts answers each connection from the cached route tables,
// or errs with the list check when they are not whole.
func vpcPeerRouteVerdicts(_ context.Context, p SignalPass) (map[string]domain.FindingCode, error) {
	tables, check := completeList(p.Cache, "rtb")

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
	if check != "" {
		return nil, notInspected(check)
	}
	verdicts := make(map[string]domain.FindingCode, len(p.Rows))
	for _, r := range p.Rows {
		switch {
		case blackholed[r.ID]:
			verdicts[r.ID] = vpcPeerCodeRouteBlackholed
		case routed[r.ID]:
			verdicts[r.ID] = ""
		default:
			verdicts[r.ID] = vpcPeerCodeNoLocalRoute
		}
	}
	return verdicts, nil
}
