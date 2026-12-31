// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/service/efs"
	efstypes "github.com/aws/aws-sdk-go-v2/service/efs/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// FileSystemEnriched wraps efstypes.FileSystemDescription with what decides
// whether a client can mount it.
type FileSystemEnriched struct {
	efstypes.FileSystemDescription
	MountTargets []efstypes.MountTargetDescription `json:"MountTargets,omitempty" yaml:"MountTargets,omitempty"`
	Policy       any                               `json:"Policy,omitempty" yaml:"Policy,omitempty"`
}

func enrichEFS(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[FileSystemEnriched]{
		id: func(f FileSystemEnriched, _ resource.Resource) (string, error) {
			return firstID("file system has no ID", f.FileSystemId)
		},
		reads: []detailRead[FileSystemEnriched]{
			{
				op: "DescribeMountTargets", members: []string{"MountTargets"},
				read: readWith(func(c *ServiceClients) any { return c.EFS }, func(ctx context.Context, api EFSDescribeMountTargetsAPI, id string, f *FileSystemEnriched) error {
					out, err := api.DescribeMountTargets(ctx, &efs.DescribeMountTargetsInput{FileSystemId: &id})
					if err != nil {
						return err
					}
					f.MountTargets = out.MountTargets
					if out.NextMarker != nil {
						return domain.PartialDetailErr{Err: errors.New("DescribeMountTargets: AWS has more mount targets than the page shows")}
					}
					return nil
				}),
			},
			{
				op: "DescribeFileSystemPolicy", members: []string{"Policy"}, absent: []string{"PolicyNotFound"},
				read: readWith(func(c *ServiceClients) any { return c.EFS }, func(ctx context.Context, api EFSDescribeFileSystemPolicyAPI, id string, f *FileSystemEnriched) error {
					out, err := api.DescribeFileSystemPolicy(ctx, &efs.DescribeFileSystemPolicyInput{FileSystemId: &id})
					if err == nil && out.Policy != nil {
						f.Policy = parseJSONOrRaw(*out.Policy)
					}
					return err
				}),
			},
		},
	})
}
