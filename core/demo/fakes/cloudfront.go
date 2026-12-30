// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fakes

import (
	"context"
	"slices"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"

	"github.com/k2m30/a9s/v3/core/demo/fixtures"
)

// CloudFrontFake implements aws.CloudFrontAPI against fixture data loaded at construction time.
type CloudFrontFake struct {
	fix *fixtures.CloudFrontFixtures
}

// NewCloudFront constructs a CloudFrontFake backed by fixture data from the fixtures package.
func NewCloudFront() *CloudFrontFake {
	return &CloudFrontFake{fix: fixtures.NewCloudFrontFixtures()}
}

func (f *CloudFrontFake) ListDistributions(_ context.Context, _ *cloudfront.ListDistributionsInput, _ ...func(*cloudfront.Options)) (*cloudfront.ListDistributionsOutput, error) {
	return &cloudfront.ListDistributionsOutput{
		DistributionList: &cftypes.DistributionList{
			Items: f.fix.Distributions,
		},
	}, nil
}

// ListDistributionsByWebACLId returns distributions whose WebACLId exactly
// matches the requested ARN, backing the waf:cf related-panel pivot
// (checkWAFCF, which sends the Web ACL's ARN — cloudfront:ListDistributionsByWebACLId
// expects the ARN form, not the bare Web ACL ID).
func (f *CloudFrontFake) ListDistributionsByWebACLId(_ context.Context, input *cloudfront.ListDistributionsByWebACLIdInput, _ ...func(*cloudfront.Options)) (*cloudfront.ListDistributionsByWebACLIdOutput, error) {
	if input == nil {
		input = &cloudfront.ListDistributionsByWebACLIdInput{}
	}
	webACLID := aws.ToString(input.WebACLId)
	var items []cftypes.DistributionSummary
	for _, d := range f.fix.Distributions {
		if d.WebACLId != nil && *d.WebACLId == webACLID {
			items = append(items, d)
		}
	}
	// As AWS does: MaxItems (default 100) bounds a page, and NextMarker
	// continues where the page stopped.
	start, _ := strconv.Atoi(aws.ToString(input.Marker)) //nolint:errcheck // an absent or foreign marker starts at the first page
	start = min(max(start, 0), len(items))
	pageSize := 100
	if input.MaxItems != nil {
		pageSize = int(*input.MaxItems)
	}
	end := min(start+pageSize, len(items))
	list := &cftypes.DistributionList{Items: items[start:end], IsTruncated: aws.Bool(end < len(items))}
	if end < len(items) {
		list.NextMarker = aws.String(strconv.Itoa(end))
	}
	return &cloudfront.ListDistributionsByWebACLIdOutput{DistributionList: list}, nil
}

// ListDistributionTenantsByCustomization answers that no tenant of the demo
// account customizes a web ACL: it has no multi-tenant distribution.
func (f *CloudFrontFake) ListDistributionTenantsByCustomization(_ context.Context, _ *cloudfront.ListDistributionTenantsByCustomizationInput, _ ...func(*cloudfront.Options)) (*cloudfront.ListDistributionTenantsByCustomizationOutput, error) {
	return &cloudfront.ListDistributionTenantsByCustomizationOutput{}, nil
}

// ListDistributionTenants answers for the demo account's distributions, none
// of which is multi-tenant.
func (f *CloudFrontFake) ListDistributionTenants(_ context.Context, _ *cloudfront.ListDistributionTenantsInput, _ ...func(*cloudfront.Options)) (*cloudfront.ListDistributionTenantsOutput, error) {
	return &cloudfront.ListDistributionTenantsOutput{}, nil
}

// GetDistributionConfig returns a config carrying the Lambda@Edge
// associations and access-log destination for known demo distributions
// (backing checkCfLambda), and an empty config for everything
// else so Wave 2 enrichment (viewer/origin protocol policy checks) produces
// no findings for those distributions in demo mode.
func (f *CloudFrontFake) GetDistributionConfig(_ context.Context, input *cloudfront.GetDistributionConfigInput, _ ...func(*cloudfront.Options)) (*cloudfront.GetDistributionConfigOutput, error) {
	if input == nil || input.Id == nil {
		return &cloudfront.GetDistributionConfigOutput{
			DistributionConfig: &cftypes.DistributionConfig{},
		}, nil
	}
	if !f.hasDistribution(*input.Id) {
		return nil, &cftypes.NoSuchDistribution{
			Message: notFoundMessage("Distribution", *input.Id),
		}
	}
	if cfg, ok := f.fix.DistributionConfigs[*input.Id]; ok {
		return &cloudfront.GetDistributionConfigOutput{DistributionConfig: cfg}, nil
	}
	return &cloudfront.GetDistributionConfigOutput{
		DistributionConfig: &cftypes.DistributionConfig{},
	}, nil
}

// hasDistribution reports whether the fixtures register this distribution id.
func (f *CloudFrontFake) hasDistribution(id string) bool {
	return slices.ContainsFunc(f.fix.Distributions, func(d cftypes.DistributionSummary) bool {
		return aws.ToString(d.Id) == id
	})
}
