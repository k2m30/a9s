// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fakes

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codeartifact"
	codeartifacttypes "github.com/aws/aws-sdk-go-v2/service/codeartifact/types"

	"github.com/k2m30/a9s/v3/core/demo/fixtures"
)

// CodeArtifactFake implements aws.CodeArtifactAPI against fixture data loaded at construction time.
type CodeArtifactFake struct {
	fix *fixtures.CodeArtifactFixtures
}

// NewCodeArtifact constructs a CodeArtifactFake backed by fixture data from the fixtures package.
func NewCodeArtifact() *CodeArtifactFake {
	return &CodeArtifactFake{fix: fixtures.NewCodeArtifactFixtures()}
}

func (f *CodeArtifactFake) ListRepositories(_ context.Context, _ *codeartifact.ListRepositoriesInput, _ ...func(*codeartifact.Options)) (*codeartifact.ListRepositoriesOutput, error) {
	return &codeartifact.ListRepositoriesOutput{Repositories: f.fix.Repositories}, nil
}

// GetRepositoryPermissionsPolicy returns the fixture-registered policy for
// the requested repository (see CodeArtifactFixtures.PermissionsPolicies).
// Repositories with no registered policy return ResourceNotFoundException,
// matching real AWS behavior for a repository with no permissions policy set —
// required for EnrichCodeArtifactRepository's Wave-2 issue checks.
func (f *CodeArtifactFake) GetRepositoryPermissionsPolicy(_ context.Context, input *codeartifact.GetRepositoryPermissionsPolicyInput, _ ...func(*codeartifact.Options)) (*codeartifact.GetRepositoryPermissionsPolicyOutput, error) {
	var repoName string
	if input != nil && input.Repository != nil {
		repoName = *input.Repository
	}
	policy, ok := f.fix.PermissionsPolicies[repoName]
	if !ok {
		return nil, &codeartifacttypes.ResourceNotFoundException{
			Message: aws.String("policy does not exist for repository " + repoName),
		}
	}
	return &codeartifact.GetRepositoryPermissionsPolicyOutput{Policy: policy}, nil
}

// DescribeRepository returns the listed repository's description.
func (f *CodeArtifactFake) DescribeRepository(_ context.Context, input *codeartifact.DescribeRepositoryInput, _ ...func(*codeartifact.Options)) (*codeartifact.DescribeRepositoryOutput, error) {
	name := aws.ToString(input.Repository)
	for _, r := range f.fix.Repositories {
		if aws.ToString(r.Name) != name || aws.ToString(r.DomainName) != aws.ToString(input.Domain) {
			continue
		}
		return &codeartifact.DescribeRepositoryOutput{Repository: &codeartifacttypes.RepositoryDescription{
			Name: r.Name, Arn: r.Arn, DomainName: r.DomainName, DomainOwner: r.DomainOwner,
			Description: r.Description, AdministratorAccount: r.AdministratorAccount, CreatedTime: r.CreatedTime,
			Upstreams: f.fix.Upstreams[name], ExternalConnections: f.fix.ExternalConnections[name],
		}}, nil
	}
	return nil, &codeartifacttypes.ResourceNotFoundException{Message: notFoundMessage("Repository", name)}
}

// GetDomainPermissionsPolicy is a no-op stub satisfying CodeArtifactGetDomainPermissionsPolicyAPI.
func (f *CodeArtifactFake) GetDomainPermissionsPolicy(_ context.Context, _ *codeartifact.GetDomainPermissionsPolicyInput, _ ...func(*codeartifact.Options)) (*codeartifact.GetDomainPermissionsPolicyOutput, error) {
	return &codeartifact.GetDomainPermissionsPolicyOutput{}, nil
}

// DescribeDomain returns the fixture-registered domain description for the
// requested domain name (see CodeArtifactFixtures.Domains).
func (f *CodeArtifactFake) DescribeDomain(_ context.Context, input *codeartifact.DescribeDomainInput, _ ...func(*codeartifact.Options)) (*codeartifact.DescribeDomainOutput, error) {
	var domainName string
	if input != nil && input.Domain != nil {
		domainName = *input.Domain
	}
	domain, ok := f.fix.Domains[domainName]
	if !ok {
		return nil, &codeartifacttypes.ResourceNotFoundException{
			Message: notFoundMessage("Domain", domainName),
		}
	}
	return &codeartifact.DescribeDomainOutput{Domain: &domain}, nil
}

// ListPackages returns stub package summaries for demo mode.
// acme-npm returns 12 npm packages; acme-pypi returns 8; acme-maven returns 5.
func (f *CodeArtifactFake) ListPackages(_ context.Context, input *codeartifact.ListPackagesInput, _ ...func(*codeartifact.Options)) (*codeartifact.ListPackagesOutput, error) {
	repoPackageCounts := map[string]int{
		"acme-npm":   12,
		"acme-pypi":  8,
		"acme-maven": 5,
	}
	repoName := ""
	if input.Repository != nil {
		repoName = *input.Repository
	}
	count := repoPackageCounts[repoName]
	packages := make([]codeartifacttypes.PackageSummary, count)
	for i := range packages {
		packages[i] = codeartifacttypes.PackageSummary{
			Package: aws.String("pkg"),
		}
	}
	return &codeartifact.ListPackagesOutput{Packages: packages}, nil
}
