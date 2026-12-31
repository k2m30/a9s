// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ecrImagesPerScreen is how many images one screen shows; the scan read behind
// each image is paid per screen, not per repository.
const ecrImagesPerScreen = 100

// ecrImagesPageCap holds the walk to ECR's default quota of images a
// repository may hold; a repository past it shows the images read so far.
const ecrImagesPageCap = 20

// ecrImagesNewestFirst is the one reader of a repository's images in push
// order, newest first: DescribeImages documents no order, so it reads every
// page, up to ecrImagesPageCap pages of ecrPageSize, and sorts them once by
// ecrNewestFirst. complete is false when the walk stopped at the cap.
func ecrImagesNewestFirst(ctx context.Context, api ECRDescribeImagesAPI, repo string) (images []ecrtypes.ImageDetail, complete bool, err error) {
	images, complete, err = PageAll(ctx, ecrImagesPageCap, func(ctx context.Context, token *string) ([]ecrtypes.ImageDetail, *string, error) {
		out, readErr := api.DescribeImages(ctx, &ecr.DescribeImagesInput{
			RepositoryName: aws.String(repo),
			MaxResults:     aws.Int32(ecrPageSize),
			NextToken:      token,
		})
		if readErr != nil {
			return nil, nil, readErr
		}
		return out.ImageDetails, out.NextToken, nil
	})
	slices.SortFunc(images, ecrNewestFirst)
	return images, complete, err
}

// FetchECRImages shows a repository's images newest push first: every screen
// reads the whole list through ecrImagesNewestFirst and serves the screen after the image the
// continuation token names. Only the images of the screen get their scan
// results read through DescribeImageScanFindings. A walk stopped at its page
// cap sorts the images it read, and the page says rows are missing.
func FetchECRImages(ctx context.Context, api ECRDescribeImagesAPI, parentCtx map[string]string, continuationToken string) (resource.FetchResult, error) {
	repositoryName := parentCtx["repository_name"]
	repositoryURI := parentCtx["repository_uri"]

	images, listed, err := ecrImagesNewestFirst(ctx, api, repositoryName)
	if err != nil {
		err = fmt.Errorf("describing images for %s: %w", repositoryName, err)
	}
	// The position after a token is a rank in the whole list, which a partial
	// one does not give: the failure keeps the cursor it was asked with.
	if err != nil && (len(images) == 0 || continuationToken != "") {
		return resource.FetchResult{}, err
	}
	listErr := err

	start := 0
	if continuationToken != "" {
		after, err := ecrImageFromToken(continuationToken)
		if err != nil {
			return resource.FetchResult{}, err
		}
		start = len(images)
		if i := slices.IndexFunc(images, func(img ecrtypes.ImageDetail) bool { return ecrNewestFirst(img, after) > 0 }); i >= 0 {
			start = i
		}
	}
	pageImages := images[start:min(start+ecrImagesPerScreen, len(images))]

	if len(pageImages) == 0 {
		return resource.FetchResult{
			Resources: []resource.Resource{},
			Pagination: &resource.PaginationMeta{
				IsTruncated: false,
				TotalHint:   0,
				PageSize:    0,
				RowsMissing: !listed,
			},
		}, listErr
	}

	scanAPI, _ := api.(ECRDescribeImageScanFindingsAPI)
	resources := make([]resource.Resource, 0, len(pageImages))
	var failures []Failure
	for _, got := range readEach(ctx, pageImages, func(ctx context.Context, img ecrtypes.ImageDetail) (scannedImage, error) {
		complete, err := ecrReadScanResults(ctx, scanAPI, repositoryName, &img)
		return scannedImage{img, complete}, err
	}) {
		img, scan := got.item, got.answer.img
		img.ImageScanStatus = cmp.Or(scan.ImageScanStatus, img.ImageScanStatus)
		img.ImageScanFindingsSummary = cmp.Or(scan.ImageScanFindingsSummary, img.ImageScanFindingsSummary)
		if got.err != nil && !IsNotFoundErr(got.err) {
			failures = append(failures, FailedCall(aws.ToString(img.ImageDigest), got.err))
		}
		count := resource.FormatExact
		if !got.answer.complete {
			count = resource.FormatTruncated
		}
		r := convertECRImage(img, repositoryURI, repositoryName, count)
		if !got.answer.complete {
			// Not inspected, not clean: the scan results exist but were not
			// all read, so the counts are a lower bound, or unknown when no
			// page was. The detail, YAML and JSON print the object's counts
			// as exact, so it carries none that were read in part.
			raw := got.item
			raw.ImageScanStatus = img.ImageScanStatus
			r.RawStruct = raw
			r.Fields["finding_counts"] = cmp.Or(r.Fields["finding_counts"], "?")
			if got.item.ImageScanStatus == img.ImageScanStatus {
				r.Fields["scan_status"] = "?"
			}
			r = withWave1(r, wave1Finding(CodeECRImageScanUnread))
		}
		resources = append(resources, r)
	}

	nextToken := ""
	isTruncated := listErr == nil && start+len(pageImages) < len(images)
	if isTruncated {
		nextToken = ecrImageToken(pageImages[len(pageImages)-1])
	}

	totalHint := len(images)
	if !listed {
		totalHint = -1
	}

	return resource.FetchResult{
		Resources: resources,
		Pagination: &resource.PaginationMeta{
			IsTruncated: isTruncated,
			NextToken:   nextToken,
			PageSize:    len(resources),
			TotalHint:   totalHint,
			RowsMissing: !listed,
		},
	}, JoinAggregates(listErr, AggregateFailures("ecr_images: DescribeImageScanFindings", failures, len(pageImages)))
}

// scannedImage is an image with its scan results filled in; complete is false
// when its counts are not all of them.
type scannedImage struct {
	img      ecrtypes.ImageDetail
	complete bool
}

// ecrNewestFirst sorts an image with no push time last: it compares as the
// zero time.
func ecrNewestFirst(a, b ecrtypes.ImageDetail) int {
	if c := aws.ToTime(b.ImagePushedAt).Compare(aws.ToTime(a.ImagePushedAt)); c != 0 {
		return c
	}
	return strings.Compare(aws.ToString(a.ImageDigest), aws.ToString(b.ImageDigest))
}

// ecrImageToken names the last image of a screen by its sort key, so the
// next screen starts after it even when images were pushed or deleted
// in between.
func ecrImageToken(img ecrtypes.ImageDetail) string {
	return aws.ToTime(img.ImagePushedAt).UTC().Format(time.RFC3339Nano) + " " + aws.ToString(img.ImageDigest)
}

func ecrImageFromToken(token string) (ecrtypes.ImageDetail, error) {
	pushed, digest, ok := strings.Cut(token, " ")
	t, err := time.Parse(time.RFC3339Nano, pushed)
	if !ok || err != nil {
		return ecrtypes.ImageDetail{}, fmt.Errorf("ecr images: continuation token %q names no image", token)
	}
	return ecrtypes.ImageDetail{ImagePushedAt: &t, ImageDigest: &digest}, nil
}

// ecrScan is what one walk of an image's scan answered.
type ecrScan struct {
	status *ecrtypes.ImageScanStatus
	// summary counts findings by severity; nil while the scan holds none.
	summary  *ecrtypes.ImageScanFindingsSummary
	findings []ECRScanFinding
}

// readECRScan is the one reader of an image's scan: its status, its findings
// of either scan type and their counts, from one walk of
// DescribeImageScanFindings. The counts are tallied from the findings of every
// page, since API_ImageScanFindings does not say whether its
// findingSeverityCounts covers the scan or the page it rides on
// (https://docs.aws.amazon.com/AmazonECR/latest/APIReference/API_ImageScanFindings.html).
// complete is false when the walk stopped short of its last page, so the counts
// are a lower bound.
func readECRScan(ctx context.Context, api ECRDescribeImageScanFindingsAPI, repo, digest string) (scan ecrScan, complete bool, err error) {
	scan.findings, complete, err = PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]ECRScanFinding, *string, error) {
		out, callErr := api.DescribeImageScanFindings(ctx, &ecr.DescribeImageScanFindingsInput{
			RepositoryName: &repo,
			ImageId:        &ecrtypes.ImageIdentifier{ImageDigest: &digest},
			MaxResults:     aws.Int32(ecrPageSize),
			NextToken:      token,
		})
		if callErr != nil {
			return nil, nil, callErr
		}
		scan.status = out.ImageScanStatus
		f := out.ImageScanFindings
		// no finding: an image whose scan has not finished has no findings yet.
		if f == nil {
			return nil, out.NextToken, nil
		}
		scan.summary = &ecrtypes.ImageScanFindingsSummary{
			ImageScanCompletedAt:         f.ImageScanCompletedAt,
			VulnerabilitySourceUpdatedAt: f.VulnerabilitySourceUpdatedAt,
		}
		return ecrFindingRows(*f), out.NextToken, nil
	})
	if scan.summary != nil {
		scan.summary.FindingSeverityCounts = map[string]int32{}
		for _, f := range scan.findings {
			if f.Severity != "" {
				scan.summary.FindingSeverityCounts[f.Severity]++
			}
		}
	}
	return scan, complete, err
}

// ecrReadScanResults fills img's scan status and severity summary from its
// scan (readECRScan): under Basic Scanning DescribeImages leaves both empty.
// complete is false when the counts are a lower bound. An image that already
// carries a summary is left as it is, and so is one never scanned
// (ScanNotFoundException). A nil api is a client that predates the call and
// reads nothing.
func ecrReadScanResults(ctx context.Context, api ECRDescribeImageScanFindingsAPI, repo string, img *ecrtypes.ImageDetail) (complete bool, err error) {
	if img.ImageScanFindingsSummary != nil || api == nil {
		return true, nil
	}
	scan, complete, err := readECRScan(ctx, api, repo, aws.ToString(img.ImageDigest))
	if _, notScanned := errors.AsType[*ecrtypes.ScanNotFoundException](err); notScanned {
		return true, nil
	}
	img.ImageScanStatus = cmp.Or(scan.status, img.ImageScanStatus)
	img.ImageScanFindingsSummary = scan.summary
	return complete, err
}

// ecrScanUnread names why img's scan holds no findings to count, "" when it
// does. A scan has findings once it is COMPLETE (basic scanning) or ACTIVE
// (enhanced scanning: Amazon Inspector sets ACTIVE once it has scanned the
// image, https://docs.aws.amazon.com/inspector/latest/user/enable-disable-scanning-ecr.html).
// Every other status in API_ImageScanStatus
// (https://docs.aws.amazon.com/AmazonECR/latest/APIReference/API_ImageScanStatus.html)
// — FAILED, IN_PROGRESS, PENDING, UNSUPPORTED_IMAGE, SCAN_ELIGIBILITY_EXPIRED
// and the rest — leaves none, and so does an image never scanned; a count
// read off either would be a zero nothing proved.
func ecrScanUnread(img ecrtypes.ImageDetail) string {
	if st := img.ImageScanStatus; st != nil && st.Status != "" &&
		st.Status != ecrtypes.ScanStatusComplete && st.Status != ecrtypes.ScanStatusActive {
		return checkECRImageScan(string(st.Status))
	}
	if img.ImageScanFindingsSummary == nil {
		return checkECRImageNotScanned
	}
	return ""
}

// checkECRImageNotScanned is the cause of a repository whose newest image
// was never scanned, and checkECRImageScan of one whose newest scan stopped
// at status; isECRImageScan recognises the second family.
const checkECRImageNotScanned = "image not scanned"

const ecrImageScanPrefix = "image scan "

func checkECRImageScan(status string) string { return ecrImageScanPrefix + status }

func isECRImageScan(cause string) bool { return strings.HasPrefix(cause, ecrImageScanPrefix) }

// convertECRImage converts a single ecrtypes.ImageDetail into a generic
// Resource. count words its finding counts: exact, or a lower bound for a scan
// read in part.
func convertECRImage(img ecrtypes.ImageDetail, repositoryURI, repositoryName string, count func(n int) string) resource.Resource {
	digest := ""
	if img.ImageDigest != nil {
		digest = *img.ImageDigest
	}

	imageTags := "<untagged>"
	if len(img.ImageTags) > 0 {
		imageTags = strings.Join(img.ImageTags, ", ")
	}

	digestShort := ""
	if digest != "" {
		short := strings.TrimPrefix(digest, "sha256:")
		if len(short) > 12 {
			short = short[:12]
		}
		digestShort = short
	}

	pushedAt := ""
	if img.ImagePushedAt != nil {
		pushedAt = domain.TimeValue(*img.ImagePushedAt)
	}

	imageSize := ""
	if img.ImageSizeInBytes != nil {
		imageSize = domain.BytesValue(*img.ImageSizeInBytes)
	}

	scanStatus := ""
	if img.ImageScanStatus != nil {
		scanStatus = string(img.ImageScanStatus.Status)
	}

	findingCounts := ""
	if img.ImageScanFindingsSummary != nil {
		findingCounts = formatFindingCounts(img.ImageScanFindingsSummary.FindingSeverityCounts, count)
	}

	imageURI := ""
	if len(img.ImageTags) > 0 {
		imageURI = repositoryURI + ":" + img.ImageTags[0]
	} else if digest != "" {
		imageURI = repositoryURI + "@" + digest
	}

	name := digestShort
	if len(img.ImageTags) > 0 {
		name = imageTags
	}

	status := computeImageStatus(img)

	return withWave1(resource.Resource{
		ID:   digest,
		Name: name,
		Fields: map[string]string{
			"status":          status,
			"image_tags":      imageTags,
			"digest_short":    digestShort,
			"pushed_at":       pushedAt,
			"image_size":      imageSize,
			"scan_status":     scanStatus,
			"finding_counts":  findingCounts,
			"image_uri":       imageURI,
			"image_digest":    digest,
			"repository_name": repositoryName,
		},
		RawStruct: img,
	}, ecrImageFindings(img, count)...)
}

// ecrImageFindings derives Wave-1 Findings directly from the same
// ImageScanStatus / ImageScanFindingsSummary fields computeImageStatus reads,
// so the row's color always matches the same priority order: a failed scan
// outranks a CRITICAL count, which outranks a HIGH count, which outranks an
// untagged (dangling) image. Healthy/unscanned images carry no finding.
func ecrImageFindings(img ecrtypes.ImageDetail, count func(n int) string) []domain.Finding {
	if img.ImageScanStatus != nil && img.ImageScanStatus.Status == ecrtypes.ScanStatusFailed {
		return []domain.Finding{wave1Finding(CodeECRImageScanFailed)}
	}

	if img.ImageScanFindingsSummary != nil {
		counts := img.ImageScanFindingsSummary.FindingSeverityCounts
		if c, ok := counts["CRITICAL"]; ok && c > 0 {
			return []domain.Finding{wave1Finding(CodeECRImageCritical, count(int(c)))}
		}
		if h, ok := counts["HIGH"]; ok && h > 0 {
			return []domain.Finding{wave1Finding(CodeECRImageHigh, count(int(h)))}
		}
	}

	if len(img.ImageTags) == 0 {
		return []domain.Finding{wave1Finding(CodeECRImageUntagged)}
	}

	return nil
}

// computeImageStatus determines the resource status based on scan findings
// and tag state.
func computeImageStatus(img ecrtypes.ImageDetail) string {
	if img.ImageScanStatus != nil && img.ImageScanStatus.Status == ecrtypes.ScanStatusFailed {
		return "failed"
	}

	if img.ImageScanFindingsSummary != nil && len(img.ImageScanFindingsSummary.FindingSeverityCounts) > 0 {
		counts := img.ImageScanFindingsSummary.FindingSeverityCounts
		if c, ok := counts["CRITICAL"]; ok && c > 0 {
			return "failed"
		}
		if h, ok := counts["HIGH"]; ok && h > 0 {
			return "pending"
		}
	}

	if len(img.ImageTags) == 0 {
		return "terminated"
	}

	return ""
}

type ecrSeverity struct{ key, abbr string }

// ecrSeverities is the basic-scan severities, worst first.
var ecrSeverities = []ecrSeverity{ //nolint:gochecknoglobals // static order
	{"CRITICAL", "C"},
	{"HIGH", "H"},
	{"MEDIUM", "M"},
	{"LOW", "L"},
	{"INFORMATIONAL", "I"},
}

// formatFindingCounts formats FindingSeverityCounts as "1C 3H 5M"
// (only non-zero, sorted by severity: CRITICAL, HIGH, MEDIUM, LOW, INFORMATIONAL).
func formatFindingCounts(counts map[string]int32, format func(n int) string) string {
	if len(counts) == 0 {
		return ""
	}

	var parts []string
	for _, sev := range ecrSeverities {
		if count, ok := counts[sev.key]; ok && count > 0 {
			parts = append(parts, format(int(count))+sev.abbr)
		}
	}

	return strings.Join(parts, " ")
}
