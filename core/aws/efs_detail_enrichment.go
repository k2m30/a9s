// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/efs"
	efstypes "github.com/aws/aws-sdk-go-v2/service/efs/types"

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
					targets, err := detailWalk(PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]efstypes.MountTargetDescription, *string, error) {
						out, err := api.DescribeMountTargets(ctx, &efs.DescribeMountTargetsInput{FileSystemId: &id, Marker: token})
						if err != nil {
							return nil, nil, err
						}
						return out.MountTargets, out.NextMarker, nil
					}))
					f.MountTargets = targets
					return err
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
