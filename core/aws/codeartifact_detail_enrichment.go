// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codeartifact"
	codeartifacttypes "github.com/aws/aws-sdk-go-v2/service/codeartifact/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// CodeArtifactRepositoryEnriched wraps codeartifacttypes.RepositorySummary with
// where the repository takes packages from and who may read them.
type CodeArtifactRepositoryEnriched struct {
	codeartifacttypes.RepositorySummary
	Upstreams           []codeartifacttypes.UpstreamRepositoryInfo           `json:"Upstreams,omitempty" yaml:"Upstreams,omitempty"`
	ExternalConnections []codeartifacttypes.RepositoryExternalConnectionInfo `json:"ExternalConnections,omitempty" yaml:"ExternalConnections,omitempty"`
	PermissionsPolicy   any                                                  `json:"PermissionsPolicy,omitempty" yaml:"PermissionsPolicy,omitempty"`
}

func enrichCodeArtifact(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[CodeArtifactRepositoryEnriched]{
		id: func(r CodeArtifactRepositoryEnriched, _ resource.Resource) (string, error) {
			return firstID("repository has no name", r.Name)
		},
		reads: []detailRead[CodeArtifactRepositoryEnriched]{
			{
				op: "DescribeRepository", members: []string{"Upstreams", "ExternalConnections"},
				read: readWith(func(c *ServiceClients) any { return c.CodeArtifact }, func(ctx context.Context, api CodeArtifactDescribeRepositoryAPI, name string, r *CodeArtifactRepositoryEnriched) error {
					out, err := api.DescribeRepository(ctx, &codeartifact.DescribeRepositoryInput{Domain: r.DomainName, DomainOwner: r.DomainOwner, Repository: &name})
					if err == nil && out.Repository != nil {
						r.Upstreams, r.ExternalConnections = out.Repository.Upstreams, out.Repository.ExternalConnections
					}
					return err
				}),
			},
			{
				op: "GetRepositoryPermissionsPolicy", members: []string{"PermissionsPolicy"},
				read: readWith(func(c *ServiceClients) any { return c.CodeArtifact }, func(ctx context.Context, api CodeArtifactGetRepositoryPermissionsPolicyAPI, name string, r *CodeArtifactRepositoryEnriched) error {
					document, _, err := codeartifactPermissionsPolicy(ctx, api, aws.ToString(r.DomainName), r.DomainOwner, name)
					if strings.TrimSpace(document) != "" {
						r.PermissionsPolicy = parseJSONOrRaw(document)
					}
					return err
				}),
			},
		},
	})
}
