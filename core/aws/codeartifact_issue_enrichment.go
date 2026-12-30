// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// codeartifact_issue_enrichment.go — Wave 2 issue enrichment for the codeartifact resource type.
package aws

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codeartifact"
	codeartifacttypes "github.com/aws/aws-sdk-go-v2/service/codeartifact/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// codeartifact canonical FindingCodes.
const (
	codeartifactCodePublicAccessPolicy  domain.FindingCode = "codeartifact.public-access-policy"
	codeartifactCodeCrossAccountPolicy  domain.FindingCode = "codeartifact.cross-account-policy"
	codeartifactCodeNoPermissionsPolicy domain.FindingCode = "codeartifact.no-permissions-policy"
)

// EnrichCodeArtifactRepository runs codeartifactSignals: GetRepositoryPermissionsPolicy
// per repository to surface IAM policy findings, and ListPackages for the
// package count.
//
// Findings:
//   - ResourceNotFoundException → "~" severity, "no permissions policy" (default open within domain).
//   - the resource policy grants a wildcard principal with no restrictive
//     condition → "!" severity, "public access policy".
//
// A repository whose read fails with anything but ResourceNotFoundException is
// marked not inspected and skipped.
func EnrichCodeArtifactRepository(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, codeartifactSignals...)
}

func codeartifactReadable(_ SignalPass, r resource.Resource) bool {
	return r.Fields["repo_name"] != "" && r.Fields["domain_name"] != ""
}

// codeartifactPackageCount is the repository's package count as the cell
// states it; read is false when the client cannot list packages.
type codeartifactPackageCount struct {
	count string
	read  bool
	err   error // the page that failed after others were counted
}

// codeartifactPolicy is the repository's permissions policy; read is false when
// the session has no client, found is false for a repository with none set.
type codeartifactPolicy struct {
	document   string
	read       bool
	found      bool
	ownAccount string
}

var codeartifactSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[codeartifactPackageCount]{
		Name:    "repository packages",
		Fields:  []string{"package_count"},
		Applies: codeartifactReadable,
		// Walks all pages via NextToken so the count is exact, not first-page
		// only — up to PerParentPageCap: no packages-per-repository quota
		// exists at all, and upstream-connected repos materialize external
		// packages as consumers pull them, so an account with a heavily-used
		// upstream repo can walk indefinitely.
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (codeartifactPackageCount, error) {
			listPkgAPI, ok := p.Clients.CodeArtifact.(CodeArtifactListPackagesAPI)
			if !ok {
				return codeartifactPackageCount{}, nil
			}
			pkgs, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]codeartifacttypes.PackageSummary, *string, error) {
				out, err := listPkgAPI.ListPackages(ctx, &codeartifact.ListPackagesInput{
					Domain:      aws.String(r.Fields["domain_name"]),
					DomainOwner: codeartifactDomainOwner(r),
					Repository:  aws.String(r.Fields["repo_name"]),
					NextToken:   token,
				})
				if err != nil {
					return nil, nil, err
				}
				return out.Packages, out.NextToken, nil
			})
			if err != nil && len(pkgs) == 0 {
				return codeartifactPackageCount{}, err
			}
			// A page cap on an informational count, not a failed call: the
			// "+" is where the cap is reported.
			if !complete {
				return codeartifactPackageCount{count: resource.FormatTruncated(len(pkgs)), read: true, err: err}, nil
			}
			return codeartifactPackageCount{count: resource.FormatExact(len(pkgs)), read: true}, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a codeartifactPackageCount) error {
			if a.read {
				out.FieldUpdates[r.ID] = map[string]string{"package_count": a.count}
			}
			return a.err
		},
	},
	&Signal[codeartifactPolicy]{
		Name:    "repository policy",
		Codes:   []domain.FindingCode{codeartifactCodePublicAccessPolicy, codeartifactCodeCrossAccountPolicy, codeartifactCodeNoPermissionsPolicy},
		Applies: codeartifactReadable,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (codeartifactPolicy, error) {
			if p.Clients.CodeArtifact == nil {
				return codeartifactPolicy{}, nil
			}
			out, err := p.Clients.CodeArtifact.GetRepositoryPermissionsPolicy(ctx, &codeartifact.GetRepositoryPermissionsPolicyInput{
				Domain:      aws.String(r.Fields["domain_name"]),
				DomainOwner: codeartifactDomainOwner(r),
				Repository:  aws.String(r.Fields["repo_name"]),
			})
			if _, ok := errors.AsType[*codeartifacttypes.ResourceNotFoundException](err); ok {
				return codeartifactPolicy{read: true}, nil
			}
			if err != nil {
				return codeartifactPolicy{}, err
			}
			a := codeartifactPolicy{read: true, found: true, ownAccount: accountIDFromClients(ctx, p.Clients, p.Clients.IdentityStore())}
			if out != nil && out.Policy != nil {
				a.document = aws.ToString(out.Policy.Document)
			}
			return a, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a codeartifactPolicy) error {
			if !a.read {
				return nil
			}
			if !a.found {
				// No policy set — default open within the domain.
				setWave2Finding(out, r.ID, codeartifactCodeNoPermissionsPolicy, nil)
				return nil
			}
			readPolicy("codeartifact", a.document, a.ownAccount, r.Fields["arn"]).raise(out, r.ID)
			return nil
		},
	},
}

func codeartifactDomainOwner(r resource.Resource) *string {
	if owner := r.Fields["domain_owner"]; owner != "" {
		return aws.String(owner)
	}
	return nil
}
