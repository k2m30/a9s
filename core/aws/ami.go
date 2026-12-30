// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// FetchAMIsByIDs fetches specific AMIs by image ID, for the related-panel
// lazy-add path, so checkers referencing an AMI outside the account's own
// images (ec2→ami, asg→ami, eks→ami, ng→ami) still drill into a real entry.
// Missing and deregistered IDs (InvalidAMIID.NotFound) are handled by
// fetchEC2ByIDs.
func FetchAMIsByIDs(ctx context.Context, api EC2DescribeImagesAPI, ids []string) ([]resource.Resource, error) {
	return fetchEC2ByIDs(ctx, "ami FetchByIDs", "InvalidAMIID.NotFound", "ami-", ids, func(ctx context.Context, ids []string) ([]resource.Resource, error) {
		// IncludeDeprecated / IncludeDisabled: DescribeImages omits both by
		// default, so without them a deprecated or disabled AMI a pivot
		// names silently vanishes.
		out, err := api.DescribeImages(ctx, &ec2.DescribeImagesInput{
			ImageIds:          ids,
			IncludeDeprecated: aws.Bool(true),
			IncludeDisabled:   aws.Bool(true),
		})
		if err != nil {
			return nil, err
		}
		resources := make([]resource.Resource, 0, len(out.Images))
		for _, img := range out.Images {
			resources = append(resources, imageResource(img))
		}
		return resources, nil
	})
}

// FetchAMIsPage calls the EC2 DescribeImages API and returns a single page
// of AMIs. Only returns AMIs owned by the caller ("self").
// Pass an empty continuationToken for the first page.
func FetchAMIsPage(ctx context.Context, api EC2DescribeImagesAPI, continuationToken string) (resource.FetchResult, error) {
	// A disabled AMI is excluded by default, so without IncludeDisabled an
	// image the account still owns and pays for is missing from the list.
	input := &ec2.DescribeImagesInput{
		Owners:          []string{"self"},
		MaxResults:      aws.Int32(DefaultPageSize),
		IncludeDisabled: aws.Bool(true),
	}
	if continuationToken != "" {
		input.NextToken = &continuationToken
	}

	output, err := api.DescribeImages(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("fetching AMIs: %w", err)
	}

	var resources []resource.Resource
	for _, img := range output.Images {
		resources = append(resources, imageResource(img))
	}

	nextToken := ""
	isTruncated := false
	if output.NextToken != nil {
		nextToken = *output.NextToken
		isTruncated = true
	}

	totalHint := len(resources)
	if isTruncated {
		totalHint = -1
	}

	return resource.FetchResult{
		Resources: resources,
		Pagination: &resource.PaginationMeta{
			IsTruncated: isTruncated,
			NextToken:   nextToken,
			PageSize:    len(resources),
			TotalHint:   totalHint,
		},
	}, nil
}

func imageResource(img ec2types.Image) resource.Resource {
	imageID := ""
	if img.ImageId != nil {
		imageID = *img.ImageId
	}

	name := ""
	if img.Name != nil {
		name = *img.Name
	}

	state := string(img.State)
	architecture := string(img.Architecture)

	platform := ""
	if img.PlatformDetails != nil {
		platform = *img.PlatformDetails
	}

	rootDeviceType := string(img.RootDeviceType)

	creationDate := stringTimeValue(aws.ToString(img.CreationDate))
	deprecationTime := stringTimeValue(aws.ToString(img.DeprecationTime))

	public := "false"
	if img.Public != nil && *img.Public {
		public = "true"
	}

	deprecated := ""
	if img.DeprecationTime != nil && *img.DeprecationTime != "" {
		if t, err := time.Parse(time.RFC3339, *img.DeprecationTime); err == nil {
			until := time.Until(t)
			switch {
			case until < 0:
				months := int(-until.Hours() / (24 * 30))
				if months < 1 {
					deprecated = "yes (<1mo ago)"
				} else {
					deprecated = fmt.Sprintf("yes (%dmo ago)", months)
				}
			case until < 90*24*time.Hour:
				deprecated = "soon"
			}
		}
	}

	r := resource.Resource{
		ID:   imageID,
		Name: name,
		Fields: map[string]string{
			"image_id":         imageID,
			"name":             name,
			"state":            state,
			"architecture":     architecture,
			"platform":         platform,
			"root_device_type": rootDeviceType,
			"creation_date":    creationDate,
			"public":           public,
			"deprecated":       deprecated,
			"deprecation_time": deprecationTime,
		},
		RawStruct: img,
	}

	var posture []domain.Finding
	if img.DeprecationTime != nil && *img.DeprecationTime != "" {
		if t, err := time.Parse(time.RFC3339, *img.DeprecationTime); err == nil && time.Now().After(t) {
			posture = append(posture, wave1Finding(CodeAMIDeprecated))
		}
	}
	// The fetcher asks for Owners=self, so a public image here is one this
	// account owns. A deregistered or disabled image is Ended in the table:
	// nobody can launch it, so its permission exposes nothing.
	if img.Public != nil && *img.Public {
		posture = append(posture, wave1Finding(CodeAMIPublic))
	}
	r = withWave1(r, withState("ami", state, posture)...)
	if hasFinding(r.Findings, CodeAMIPublic) {
		addWave1Rows(&r, CodeAMIPublic, domain.DetailRow{Label: "Public", Value: domain.FormatValue(domain.KindBool, "true", time.Time{}), Tier: "!"})
	}
	return r
}
