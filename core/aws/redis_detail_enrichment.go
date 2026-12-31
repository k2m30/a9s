// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	elasticachetypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// ReplicationGroupEnriched wraps elasticachetypes.ReplicationGroup with what
// only its member clusters carry, read off the first of them.
type ReplicationGroupEnriched struct {
	elasticachetypes.ReplicationGroup
	EngineVersion              *string                                     `json:"EngineVersion,omitempty" yaml:"EngineVersion,omitempty"`
	CacheParameterGroup        *elasticachetypes.CacheParameterGroupStatus `json:"CacheParameterGroup,omitempty" yaml:"CacheParameterGroup,omitempty"`
	PreferredMaintenanceWindow *string                                     `json:"PreferredMaintenanceWindow,omitempty" yaml:"PreferredMaintenanceWindow,omitempty"`
	CacheSubnetGroupName       *string                                     `json:"CacheSubnetGroupName,omitempty" yaml:"CacheSubnetGroupName,omitempty"`
	SecurityGroups             []elasticachetypes.SecurityGroupMembership  `json:"SecurityGroups,omitempty" yaml:"SecurityGroups,omitempty"`
}

func enrichRedis(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[ReplicationGroupEnriched]{
		id: func(g ReplicationGroupEnriched, _ resource.Resource) (string, error) {
			return firstID("replication group has no ID", g.ReplicationGroupId)
		},
		reads: []detailRead[ReplicationGroupEnriched]{{
			op:      "DescribeCacheClusters",
			members: []string{"EngineVersion", "CacheParameterGroup", "PreferredMaintenanceWindow", "CacheSubnetGroupName", "SecurityGroups"},
			read: func(ctx context.Context, c *ServiceClients, _ string, g *ReplicationGroupEnriched) error {
				m, err := redisMemberCluster(ctx, c, res)
				if err == nil && m != nil {
					g.EngineVersion, g.CacheParameterGroup = m.EngineVersion, m.CacheParameterGroup
					g.PreferredMaintenanceWindow, g.CacheSubnetGroupName, g.SecurityGroups = m.PreferredMaintenanceWindow, m.CacheSubnetGroupName, m.SecurityGroups
				}
				return err
			},
		}},
	})
}
