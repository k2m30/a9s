// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// DBSnapshotEnriched wraps rdstypes.DBSnapshot with the accounts that may
// restore it.
type DBSnapshotEnriched struct {
	rdstypes.DBSnapshot
	RestorableBy []string `json:"RestorableBy,omitempty" yaml:"RestorableBy,omitempty"`
}

func enrichDBISnap(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[DBSnapshotEnriched]{
		id: func(s DBSnapshotEnriched, _ resource.Resource) (string, error) {
			return firstID("snapshot has no identifier", s.DBSnapshotIdentifier)
		},
		reads: []detailRead[DBSnapshotEnriched]{{
			op: "DescribeDBSnapshotAttributes", members: []string{"RestorableBy"},
			read: func(ctx context.Context, c *ServiceClients, id string, s *DBSnapshotEnriched) error {
				// An automated snapshot cannot be shared, and has no attribute
				// to ask about.
				if aws.ToString(s.SnapshotType) == snapKindAutomated {
					return nil
				}
				attrs, err := dbiSnapShareAttributes(ctx, c, resource.Resource{ID: id, RawStruct: s.DBSnapshot})
				s.RestorableBy = restoreValues(attrs)
				return err
			},
		}},
	})
}
