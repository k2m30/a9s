// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// ecrFindingsShown is how many scan findings the detail lists, worst first;
// MoreFindings counts the rest.
const ecrFindingsShown = 50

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
			op: "DescribeImageScanFindings", members: []string{"ImageScanStatus", "ImageScanFindingsSummary", "ScanFindings", "MoreFindings"}, absent: []string{"ScanNotFoundException"},
			read: readWith(func(c *ServiceClients) any { return c.ECR }, func(ctx context.Context, api ECRDescribeImageScanFindingsAPI, id string, i *ECRImageEnriched) error {
				scan, complete, err := readECRScan(ctx, api, repo, id)
				i.ImageScanStatus = cmp.Or(scan.status, i.ImageScanStatus)
				// The page prints the counts as exact, so it shows none of a
				// scan read in part.
				i.ImageScanFindingsSummary = nil
				if complete && err == nil {
					i.ImageScanFindingsSummary = scan.summary
				}
				i.ScanFindings, i.MoreFindings = worstECRFindings(scan.findings, !complete)
				_, err = detailWalk(scan.findings, complete, err)
				return err
			}),
		}},
		row: func(i ECRImageEnriched, r resource.Resource) resource.Resource {
			// A scan that is still running says nothing yet; what the last
			// completed one found stands.
			if cause := ecrScanUnread(i.ImageDetail); cause != "" && cause != checkECRImageScan(string(ecrtypes.ScanStatusFailed)) {
				return r
			}
			judged := convertECRImage(i.ImageDetail, "", repo, resource.FormatExact)
			r.Fields = maps.Clone(r.Fields)
			for _, k := range []string{"status", "scan_status", "finding_counts"} {
				r.Fields[k] = judged.Fields[k]
			}
			return rebuiltWave1(r, judged.Findings...)
		},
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
		if i := slices.IndexFunc(ecrSeverities, func(s ecrSeverity) bool { return s.key == f.Severity }); i >= 0 {
			return i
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
