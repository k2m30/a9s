// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// ecrFindingsShown is how many scan findings the detail lists, worst first;
// ecrFindingsPage is the most AWS answers in one page.
const (
	ecrFindingsShown = 50
	ecrFindingsPage  = 1000
)

// ECRScanFinding is what one finding says about a vulnerability: Name, Uri and
// the package Attributes under basic scanning, the rest under enhanced.
type ECRScanFinding struct {
	Severity           string
	Name               string                       `json:"Name,omitempty" yaml:"Name,omitempty"`
	VulnerabilityId    string                       `json:"VulnerabilityId,omitempty" yaml:"VulnerabilityId,omitempty"`
	Title              string                       `json:"Title,omitempty" yaml:"Title,omitempty"`
	FixAvailable       string                       `json:"FixAvailable,omitempty" yaml:"FixAvailable,omitempty"`
	Uri                string                       `json:"Uri,omitempty" yaml:"Uri,omitempty"`
	SourceUrl          string                       `json:"SourceUrl,omitempty" yaml:"SourceUrl,omitempty"`
	Attributes         []ecrtypes.Attribute         `json:"Attributes,omitempty" yaml:"Attributes,omitempty"`
	VulnerablePackages []ecrtypes.VulnerablePackage `json:"VulnerablePackages,omitempty" yaml:"VulnerablePackages,omitempty"`
}

// ECRImageEnriched wraps ecrtypes.ImageDetail with the vulnerabilities its
// scan names.
type ECRImageEnriched struct {
	ecrtypes.ImageDetail
	ScanFindings []ECRScanFinding `json:"ScanFindings,omitempty" yaml:"ScanFindings,omitempty"`
	MoreFindings string           `json:"MoreFindings,omitempty" yaml:"MoreFindings,omitempty"`
}

func enrichECRImage(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	repo := res.Fields["repository_name"]
	return enrichDetail(ctx, clients, res, detailEnrichSpec[ECRImageEnriched]{
		id: func(i ECRImageEnriched, _ resource.Resource) (string, error) {
			return firstID("image has no digest", i.ImageDigest)
		},
		reads: []detailRead[ECRImageEnriched]{{
			op: "DescribeImageScanFindings", members: []string{"ScanFindings", "MoreFindings"}, absent: []string{"ScanNotFoundException"},
			read: readWith(func(c *ServiceClients) any { return c.ECR }, func(ctx context.Context, api ECRDescribeImageScanFindingsAPI, id string, i *ECRImageEnriched) error {
				all, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]ECRScanFinding, *string, error) {
					out, err := api.DescribeImageScanFindings(ctx, &ecr.DescribeImageScanFindingsInput{
						RepositoryName: &repo, ImageId: &ecrtypes.ImageIdentifier{ImageDigest: &id}, MaxResults: aws.Int32(ecrFindingsPage), NextToken: token,
					})
					if err != nil {
						return nil, nil, err
					}
					// no finding: an image whose scan has not finished has no findings yet.
					if out.ImageScanFindings == nil {
						return nil, out.NextToken, nil
					}
					return ecrFindingRows(*out.ImageScanFindings), out.NextToken, nil
				})
				i.ScanFindings, i.MoreFindings = worstECRFindings(all, !complete)
				_, err = detailWalk(all, complete, err)
				return err
			}),
		}},
	})
}

func ecrFindingRows(page ecrtypes.ImageScanFindings) []ECRScanFinding {
	var all []ECRScanFinding
	for _, f := range page.Findings {
		all = append(all, ECRScanFinding{
			Severity: string(f.Severity), Name: aws.ToString(f.Name), Uri: aws.ToString(f.Uri), Attributes: f.Attributes,
		})
	}
	for _, f := range page.EnhancedFindings {
		row := ECRScanFinding{Severity: aws.ToString(f.Severity), Title: aws.ToString(f.Title), FixAvailable: aws.ToString(f.FixAvailable)}
		if d := f.PackageVulnerabilityDetails; d != nil {
			row.VulnerabilityId, row.SourceUrl, row.VulnerablePackages = aws.ToString(d.VulnerabilityId), aws.ToString(d.SourceUrl), d.VulnerablePackages
		}
		all = append(all, row)
	}
	return all
}

// worstECRFindings is the ecrFindingsShown worst of the findings read, and how
// many more there are: a lower bound when not every page was read.
func worstECRFindings(all []ECRScanFinding, truncated bool) ([]ECRScanFinding, string) {
	rank := func(f ECRScanFinding) int {
		for i, s := range ecrSeverities {
			if s.key == f.Severity {
				return i
			}
		}
		return len(ecrSeverities)
	}
	slices.SortStableFunc(all, func(x, y ECRScanFinding) int { return cmp.Compare(rank(x), rank(y)) })
	shown := min(len(all), ecrFindingsShown)
	rest := len(all) - shown
	more := ""
	switch {
	case truncated:
		more = resource.FormatTruncated(rest)
	case rest > 0:
		more = resource.FormatExact(rest)
	}
	return all[:shown], more
}
