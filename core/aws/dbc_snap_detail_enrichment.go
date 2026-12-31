// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	docdbtypes "github.com/aws/aws-sdk-go-v2/service/docdb/types"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// DocDBClusterSnapshotEnriched wraps a DocumentDB cluster snapshot with the
// accounts that may restore it.
type DocDBClusterSnapshotEnriched struct {
	docdbtypes.DBClusterSnapshot
	RestorableBy []string `json:"RestorableBy,omitempty" yaml:"RestorableBy,omitempty"`
}

// RDSClusterSnapshotEnriched is DocDBClusterSnapshotEnriched for an Aurora or
// RDS cluster snapshot.
type RDSClusterSnapshotEnriched struct {
	rdstypes.DBClusterSnapshot
	RestorableBy []string `json:"RestorableBy,omitempty" yaml:"RestorableBy,omitempty"`
}

func enrichDBCSnap(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res,
		detailEnrichSpec[DocDBClusterSnapshotEnriched]{
			id: func(s DocDBClusterSnapshotEnriched, _ resource.Resource) (string, error) {
				return firstID("snapshot has no identifier", s.DBClusterSnapshotIdentifier)
			},
			reads: []detailRead[DocDBClusterSnapshotEnriched]{{
				op: "DescribeDBClusterSnapshotAttributes", members: []string{"RestorableBy"},
				read: func(ctx context.Context, c *ServiceClients, id string, s *DocDBClusterSnapshotEnriched) (err error) {
					s.RestorableBy, err = dbcSnapRestorableBy(ctx, c, id, s.DBClusterSnapshot, s.SnapshotType)
					return err
				},
			}},
		},
		detailEnrichSpec[RDSClusterSnapshotEnriched]{
			id: func(s RDSClusterSnapshotEnriched, _ resource.Resource) (string, error) {
				return firstID("snapshot has no identifier", s.DBClusterSnapshotIdentifier)
			},
			reads: []detailRead[RDSClusterSnapshotEnriched]{{
				op: "DescribeDBClusterSnapshotAttributes", members: []string{"RestorableBy"},
				read: func(ctx context.Context, c *ServiceClients, id string, s *RDSClusterSnapshotEnriched) (err error) {
					s.RestorableBy, err = dbcSnapRestorableBy(ctx, c, id, s.DBClusterSnapshot, s.SnapshotType)
					return err
				},
			}},
		})
}

// dbcSnapRestorableBy asks the service that holds snap. An automated snapshot
// cannot be shared, and has no attribute to ask about.
func dbcSnapRestorableBy(ctx context.Context, c *ServiceClients, id string, snap any, kind *string) ([]string, error) {
	if aws.ToString(kind) == snapKindAutomated {
		return nil, nil
	}
	attrs, err := dbcSnapShareAttributes(ctx, c, resource.Resource{ID: id, RawStruct: snap})
	return restoreValues(attrs), err
}
