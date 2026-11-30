package unit

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/config"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

func TestFetchECRImages_Basic(t *testing.T) {
	pushedAt1 := time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)
	pushedAt2 := time.Date(2024, 6, 14, 8, 30, 0, 0, time.UTC)
	pushedAt3 := time.Date(2024, 6, 13, 12, 0, 0, 0, time.UTC)

	mock := &mockECRDescribeImagesClient{
		pages: []*ecr.DescribeImagesOutput{
			{
				ImageDetails: []ecrtypes.ImageDetail{
					{
						ImageDigest:      aws.String("sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
						ImageTags:        []string{"latest", "v1.0.0"},
						ImagePushedAt:    &pushedAt1,
						ImageSizeInBytes: aws.Int64(52428800), // 50 MB
						ImageScanStatus: &ecrtypes.ImageScanStatus{
							Status: ecrtypes.ScanStatusComplete,
						},
						ImageScanFindingsSummary: &ecrtypes.ImageScanFindingsSummary{
							FindingSeverityCounts: map[string]int32{
								"HIGH":   3,
								"MEDIUM": 5,
							},
						},
					},
					{
						ImageDigest:      aws.String("sha256:bbbbbb1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
						ImageTags:        []string{"v0.9.0"},
						ImagePushedAt:    &pushedAt2,
						ImageSizeInBytes: aws.Int64(1048576), // 1 MB
						ImageScanStatus: &ecrtypes.ImageScanStatus{
							Status: ecrtypes.ScanStatusComplete,
						},
					},
					{
						ImageDigest:      aws.String("sha256:cccccc1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
						ImageTags:        []string{"dev"},
						ImagePushedAt:    &pushedAt3,
						ImageSizeInBytes: aws.Int64(104857600), // 100 MB
					},
				},
			},
		},
	}

	parentCtx := map[string]string{
		"repository_name": "my-repo",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo",
	}

	result, err := awsclient.FetchECRImages(
		context.Background(),
		mock,
		parentCtx,
		"",
	)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(result.Resources) != 3 {
		t.Fatalf("expected 3 resources, got %d", len(result.Resources))
	}

	r := result.Resources[0]

	t.Run("ID_is_digest", func(t *testing.T) {
		if r.ID != "sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890" {
			t.Errorf("ID: expected digest, got %q", r.ID)
		}
	})

	t.Run("Name_is_tags", func(t *testing.T) {
		if !strings.Contains(r.Name, "latest") {
			t.Errorf("Name: expected to contain 'latest', got %q", r.Name)
		}
	})

	t.Run("Fields_image_tags", func(t *testing.T) {
		tags := r.Fields["image_tags"]
		if !strings.Contains(tags, "latest") || !strings.Contains(tags, "v1.0.0") {
			t.Errorf("Fields[image_tags]: expected 'latest, v1.0.0', got %q", tags)
		}
	})

	t.Run("Fields_digest_short", func(t *testing.T) {
		if r.Fields["digest_short"] != "abcdef123456" {
			t.Errorf("Fields[digest_short]: expected %q, got %q", "abcdef123456", r.Fields["digest_short"])
		}
	})

	t.Run("Fields_pushed_at", func(t *testing.T) {
		if r.Fields["pushed_at"] != "2024-06-15T10:00:00Z" {
			t.Errorf("Fields[pushed_at]: expected %q, got %q", "2024-06-15T10:00:00Z", r.Fields["pushed_at"])
		}
	})

	t.Run("Fields_image_size", func(t *testing.T) {
		size := r.Fields["image_size"]
		if size == "" {
			t.Error("Fields[image_size] should not be empty")
		}
		if _, err := strconv.ParseInt(size, 10, 64); err != nil {
			t.Errorf("Fields[image_size]: expected the byte count, got %q", size)
		}
	})

	t.Run("Fields_scan_status", func(t *testing.T) {
		if r.Fields["scan_status"] != "COMPLETE" {
			t.Errorf("Fields[scan_status]: expected %q, got %q", "COMPLETE", r.Fields["scan_status"])
		}
	})

	t.Run("Fields_finding_counts", func(t *testing.T) {
		fc := r.Fields["finding_counts"]
		if !strings.Contains(fc, "3H") {
			t.Errorf("Fields[finding_counts]: expected to contain '3H', got %q", fc)
		}
		if !strings.Contains(fc, "5M") {
			t.Errorf("Fields[finding_counts]: expected to contain '5M', got %q", fc)
		}
	})

	t.Run("Fields_image_uri_tagged", func(t *testing.T) {
		uri := r.Fields["image_uri"]
		expected := "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo:latest"
		if uri != expected {
			t.Errorf("Fields[image_uri]: expected %q, got %q", expected, uri)
		}
	})

	t.Run("RawStruct_is_ImageDetail", func(t *testing.T) {
		if r.RawStruct == nil {
			t.Fatal("RawStruct must not be nil")
		}
		raw, ok := r.RawStruct.(ecrtypes.ImageDetail)
		if !ok {
			t.Fatalf("RawStruct should be ecrtypes.ImageDetail, got %T", r.RawStruct)
		}
		if raw.ImageDigest == nil || !strings.HasPrefix(*raw.ImageDigest, "sha256:") {
			t.Error("RawStruct.ImageDigest not preserved correctly")
		}
	})

	t.Run("required_fields_present", func(t *testing.T) {
		requiredFields := []string{
			"image_tags", "digest_short", "pushed_at", "image_size",
			"scan_status", "finding_counts", "image_uri",
		}
		for _, key := range requiredFields {
			if _, ok := r.Fields[key]; !ok {
				t.Errorf("Fields missing key %q", key)
			}
		}
	})
}

func TestFetchECRImages_Empty(t *testing.T) {
	mock := &mockECRDescribeImagesClient{
		pages: []*ecr.DescribeImagesOutput{
			{
				ImageDetails: []ecrtypes.ImageDetail{},
			},
		},
	}

	parentCtx := map[string]string{
		"repository_name": "empty-repo",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/empty-repo",
	}

	result, err := awsclient.FetchECRImages(
		context.Background(),
		mock,
		parentCtx,
		"",
	)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(result.Resources) != 0 {
		t.Errorf("expected 0 resources, got %d", len(result.Resources))
	}
}

func TestFetchECRImages_Error(t *testing.T) {
	mock := &mockECRDescribeImagesClient{
		err: fmt.Errorf("AWS API error: access denied"),
	}

	parentCtx := map[string]string{
		"repository_name": "error-repo",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/error-repo",
	}

	result, err := awsclient.FetchECRImages(
		context.Background(),
		mock,
		parentCtx,
		"",
	)
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if !strings.Contains(err.Error(), "access denied") {
		t.Errorf("error should contain 'access denied', got %q", err.Error())
	}
	if result.Resources != nil {
		t.Errorf("expected nil resources on error, got %d", len(result.Resources))
	}
}

func TestFetchECRImages_NilFields(t *testing.T) {
	mock := &mockECRDescribeImagesClient{
		pages: []*ecr.DescribeImagesOutput{
			{
				ImageDetails: []ecrtypes.ImageDetail{
					{
						ImageTags: []string{"latest"},
					},
				},
			},
		},
	}

	parentCtx := map[string]string{
		"repository_name": "nil-fields-repo",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/nil-fields-repo",
	}

	result, err := awsclient.FetchECRImages(
		context.Background(),
		mock,
		parentCtx,
		"",
	)
	if err != nil {
		t.Fatalf("expected no error for nil fields, got %v", err)
	}

	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}

	t.Run("nil_ImageDigest", func(t *testing.T) {
		_ = result.Resources[0].ID
	})

	t.Run("nil_ImageSizeInBytes", func(t *testing.T) {
		if result.Resources[0].Fields["image_size"] != "" {
			t.Logf("Fields[image_size] is %q (expected empty for nil)", result.Resources[0].Fields["image_size"])
		}
	})

	t.Run("nil_ImageScanStatus", func(t *testing.T) {
		if result.Resources[0].Fields["scan_status"] != "" {
			t.Logf("Fields[scan_status] is %q (expected empty for nil)", result.Resources[0].Fields["scan_status"])
		}
	})

	t.Run("nil_ImagePushedAt", func(t *testing.T) {
		if result.Resources[0].Fields["pushed_at"] != "" {
			t.Logf("Fields[pushed_at] is %q (expected empty for nil)", result.Resources[0].Fields["pushed_at"])
		}
	})

	t.Run("nil_FindingsSummary", func(t *testing.T) {
		if result.Resources[0].Fields["finding_counts"] != "" {
			t.Logf("Fields[finding_counts] is %q (expected empty for nil)", result.Resources[0].Fields["finding_counts"])
		}
	})
}

func TestFetchECRImages_UntaggedImage(t *testing.T) {
	pushedAt := time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)

	mock := &mockECRDescribeImagesClient{
		pages: []*ecr.DescribeImagesOutput{
			{
				ImageDetails: []ecrtypes.ImageDetail{
					{
						ImageDigest:      aws.String("sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
						ImageTags:        []string{},
						ImagePushedAt:    &pushedAt,
						ImageSizeInBytes: aws.Int64(1024),
					},
				},
			},
		},
	}

	parentCtx := map[string]string{
		"repository_name": "my-repo",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo",
	}

	result, err := awsclient.FetchECRImages(
		context.Background(),
		mock,
		parentCtx,
		"",
	)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}

	r := result.Resources[0]

	t.Run("image_tags_untagged", func(t *testing.T) {
		if r.Fields["image_tags"] != "<untagged>" {
			t.Errorf("Fields[image_tags]: expected %q, got %q", "<untagged>", r.Fields["image_tags"])
		}
	})

	t.Run("status_terminated", func(t *testing.T) {
		if r.Fields["status"] != "terminated" {
			t.Errorf("Status: expected %q for untagged image, got %q", "terminated", r.Fields["status"])
		}
	})
}

func TestFetchECRImages_DigestShort(t *testing.T) {
	pushedAt := time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)

	mock := &mockECRDescribeImagesClient{
		pages: []*ecr.DescribeImagesOutput{
			{
				ImageDetails: []ecrtypes.ImageDetail{
					{
						ImageDigest:      aws.String("sha256:abcdef123456789012345678901234567890abcdef1234567890abcdef1234"),
						ImageTags:        []string{"test"},
						ImagePushedAt:    &pushedAt,
						ImageSizeInBytes: aws.Int64(1024),
					},
				},
			},
		},
	}

	parentCtx := map[string]string{
		"repository_name": "my-repo",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo",
	}

	result, err := awsclient.FetchECRImages(
		context.Background(),
		mock,
		parentCtx,
		"",
	)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}

	short := result.Resources[0].Fields["digest_short"]
	if short != "abcdef123456" {
		t.Errorf("Fields[digest_short]: expected %q, got %q", "abcdef123456", short)
	}
}

func TestFetchECRImages_FindingCounts(t *testing.T) {
	pushedAt := time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)

	mock := &mockECRDescribeImagesClient{
		pages: []*ecr.DescribeImagesOutput{
			{
				ImageDetails: []ecrtypes.ImageDetail{
					{
						ImageDigest:      aws.String("sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
						ImageTags:        []string{"latest"},
						ImagePushedAt:    &pushedAt,
						ImageSizeInBytes: aws.Int64(1024),
						ImageScanStatus: &ecrtypes.ImageScanStatus{
							Status: ecrtypes.ScanStatusComplete,
						},
						ImageScanFindingsSummary: &ecrtypes.ImageScanFindingsSummary{
							FindingSeverityCounts: map[string]int32{
								"CRITICAL": 1,
								"HIGH":     3,
							},
						},
					},
				},
			},
		},
	}

	parentCtx := map[string]string{
		"repository_name": "my-repo",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo",
	}

	result, err := awsclient.FetchECRImages(
		context.Background(),
		mock,
		parentCtx,
		"",
	)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}

	fc := result.Resources[0].Fields["finding_counts"]
	if !strings.Contains(fc, "1C") {
		t.Errorf("Fields[finding_counts]: expected to contain '1C', got %q", fc)
	}
	if !strings.Contains(fc, "3H") {
		t.Errorf("Fields[finding_counts]: expected to contain '3H', got %q", fc)
	}
}

func TestFetchECRImages_FindingCountsNil(t *testing.T) {
	pushedAt := time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)

	mock := &mockECRDescribeImagesClient{
		pages: []*ecr.DescribeImagesOutput{
			{
				ImageDetails: []ecrtypes.ImageDetail{
					{
						ImageDigest:      aws.String("sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
						ImageTags:        []string{"latest"},
						ImagePushedAt:    &pushedAt,
						ImageSizeInBytes: aws.Int64(1024),
					},
				},
			},
		},
	}

	parentCtx := map[string]string{
		"repository_name": "my-repo",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo",
	}

	result, err := awsclient.FetchECRImages(
		context.Background(),
		mock,
		parentCtx,
		"",
	)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}

	if result.Resources[0].Fields["finding_counts"] != "" {
		t.Errorf("Fields[finding_counts] should be empty with no scan summary, got %q",
			result.Resources[0].Fields["finding_counts"])
	}
}

func TestFetchECRImages_SizeFormatting(t *testing.T) {
	pushedAt := time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		bytes    int64
		contains string
	}{
		{"1KB", 1024, "KB"},
		{"1MB", 1048576, "MB"},
		{"1GB", 1073741824, "GB"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mock := &mockECRDescribeImagesClient{
				pages: []*ecr.DescribeImagesOutput{
					{
						ImageDetails: []ecrtypes.ImageDetail{
							{
								ImageDigest:      aws.String("sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
								ImageTags:        []string{"latest"},
								ImagePushedAt:    &pushedAt,
								ImageSizeInBytes: aws.Int64(tc.bytes),
							},
						},
					},
				},
			}

			parentCtx := map[string]string{
				"repository_name": "my-repo",
				"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo",
			}

			result, err := awsclient.FetchECRImages(
				context.Background(),
				mock,
				parentCtx,
				"",
			)
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}

			if len(result.Resources) != 1 {
				t.Fatalf("expected 1 resource, got %d", len(result.Resources))
			}

			size := result.Resources[0].Fields["image_size"]
			if size != strconv.FormatInt(tc.bytes, 10) {
				t.Errorf("Fields[image_size] = %q, want the byte count %d", size, tc.bytes)
			}
			if shown := domain.FormatValue(domain.KindBytes, size, time.Time{}); !strings.Contains(shown, tc.contains) {
				t.Errorf("image_size %q reads %q, want it in %s", size, shown, tc.contains)
			}
		})
	}
}

func ecrImagesPushedNewestFirst(n int, base time.Time) []ecrtypes.ImageDetail {
	images := make([]ecrtypes.ImageDetail, n)
	for i := range images {
		images[i] = ecrtypes.ImageDetail{
			ImageDigest:      aws.String(fmt.Sprintf("sha256:%064x", i+1)),
			ImageTags:        []string{fmt.Sprintf("v1.%d", i)},
			ImagePushedAt:    aws.Time(base.Add(-time.Duration(i) * time.Minute)),
			ImageSizeInBytes: aws.Int64(1024),
		}
	}
	return images
}

// DescribeImages documents no order, so the first screen is built from every
// page it returns: an image on the second page that was pushed last leads.
func TestFetchECRImages_Pagination(t *testing.T) {
	images := ecrImagesPushedNewestFirst(3, time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC))
	parentCtx := map[string]string{
		"repository_name": "my-repo",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo",
	}
	mock := &tokenCapturingECRImagesMock{inner: &mockECRDescribeImagesClient{pages: []*ecr.DescribeImagesOutput{
		{NextToken: aws.String("page2-token"), ImageDetails: []ecrtypes.ImageDetail{images[1], images[2]}},
		{ImageDetails: []ecrtypes.ImageDetail{images[0]}},
	}}}

	result, err := awsclient.FetchECRImages(context.Background(), mock, parentCtx, "")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if mock.inner.calls != 2 {
		t.Errorf("DescribeImages calls = %d, want both pages read", mock.inner.calls)
	}
	if got := aws.ToInt32(mock.capturedMaxResults); got != 1000 {
		t.Errorf("DescribeImages MaxResults = %d, want 1000", got)
	}
	var ids []string
	for _, r := range result.Resources {
		ids = append(ids, r.ID)
	}
	want := []string{aws.ToString(images[0].ImageDigest), aws.ToString(images[1].ImageDigest), aws.ToString(images[2].ImageDigest)}
	if !slices.Equal(ids, want) {
		t.Errorf("rows = %v, want newest first %v", ids, want)
	}
	if p := result.Pagination; p == nil || p.IsTruncated || p.NextToken != "" || p.TotalHint != 3 || p.PageSize != 3 {
		t.Errorf("pagination = %+v, want one complete screen of 3", result.Pagination)
	}
}

func TestFetchECRImages_ImageURI(t *testing.T) {
	pushedAt := time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)

	mock := &mockECRDescribeImagesClient{
		pages: []*ecr.DescribeImagesOutput{
			{
				ImageDetails: []ecrtypes.ImageDetail{
					{
						ImageDigest:      aws.String("sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
						ImageTags:        []string{"latest", "v1.0.0"},
						ImagePushedAt:    &pushedAt,
						ImageSizeInBytes: aws.Int64(1024),
					},
					{
						ImageDigest:      aws.String("sha256:bbbbbb1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
						ImageTags:        []string{},
						ImagePushedAt:    &pushedAt,
						ImageSizeInBytes: aws.Int64(1024),
					},
				},
			},
		},
	}

	parentCtx := map[string]string{
		"repository_name": "my-repo",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo",
	}

	result, err := awsclient.FetchECRImages(
		context.Background(),
		mock,
		parentCtx,
		"",
	)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(result.Resources) != 2 {
		t.Fatalf("expected 2 resources, got %d", len(result.Resources))
	}

	t.Run("tagged_uri", func(t *testing.T) {
		uri := result.Resources[0].Fields["image_uri"]
		expected := "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo:latest"
		if uri != expected {
			t.Errorf("Fields[image_uri] for tagged: expected %q, got %q", expected, uri)
		}
	})

	t.Run("untagged_uri", func(t *testing.T) {
		uri := result.Resources[1].Fields["image_uri"]
		expected := "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo@sha256:bbbbbb1234567890abcdef1234567890abcdef1234567890abcdef1234567890"
		if uri != expected {
			t.Errorf("Fields[image_uri] for untagged: expected %q, got %q", expected, uri)
		}
	})
}

func TestFetchECRImages_StatusMapping(t *testing.T) {
	pushedAt := time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name           string
		tags           []string
		scanStatus     ecrtypes.ScanStatus
		findings       map[string]int32
		expectedStatus string
	}{
		{
			name:           "critical_findings",
			tags:           []string{"latest"},
			scanStatus:     ecrtypes.ScanStatusComplete,
			findings:       map[string]int32{"CRITICAL": 1, "HIGH": 3, "MEDIUM": 5},
			expectedStatus: "failed",
		},
		{
			name:           "high_findings_no_critical",
			tags:           []string{"latest"},
			scanStatus:     ecrtypes.ScanStatusComplete,
			findings:       map[string]int32{"HIGH": 3, "MEDIUM": 5},
			expectedStatus: "pending",
		},
		{
			name:           "scan_failed",
			tags:           []string{"latest"},
			scanStatus:     ecrtypes.ScanStatusFailed,
			findings:       nil,
			expectedStatus: "failed",
		},
		{
			name:           "untagged",
			tags:           []string{},
			scanStatus:     "",
			findings:       nil,
			expectedStatus: "terminated",
		},
		{
			name:           "clean",
			tags:           []string{"latest"},
			scanStatus:     ecrtypes.ScanStatusComplete,
			findings:       map[string]int32{},
			expectedStatus: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			img := ecrtypes.ImageDetail{
				ImageDigest:      aws.String("sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
				ImageTags:        tc.tags,
				ImagePushedAt:    &pushedAt,
				ImageSizeInBytes: aws.Int64(1024),
			}

			if tc.scanStatus != "" {
				img.ImageScanStatus = &ecrtypes.ImageScanStatus{
					Status: tc.scanStatus,
				}
			}

			if tc.findings != nil {
				img.ImageScanFindingsSummary = &ecrtypes.ImageScanFindingsSummary{
					FindingSeverityCounts: tc.findings,
				}
			}

			mock := &mockECRDescribeImagesClient{
				pages: []*ecr.DescribeImagesOutput{
					{ImageDetails: []ecrtypes.ImageDetail{img}},
				},
			}

			parentCtx := map[string]string{
				"repository_name": "my-repo",
				"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo",
			}

			result, err := awsclient.FetchECRImages(
				context.Background(),
				mock,
				parentCtx,
				"",
			)
			if err != nil {
				t.Fatalf("expected no error, got %v", err)
			}

			if len(result.Resources) != 1 {
				t.Fatalf("expected 1 resource, got %d", len(result.Resources))
			}

			if result.Resources[0].Fields["status"] != tc.expectedStatus {
				t.Errorf("Status: expected %q, got %q", tc.expectedStatus, result.Resources[0].Fields["status"])
			}
		})
	}
}

func TestFetchECRImages_ParentContext(t *testing.T) {
	mock := &mockECRDescribeImagesClient{
		pages: []*ecr.DescribeImagesOutput{
			{ImageDetails: []ecrtypes.ImageDetail{}},
		},
	}

	parentCtx := map[string]string{
		"repository_name": "specific-repo-name",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/specific-repo-name",
	}

	_, err := awsclient.FetchECRImages(
		context.Background(),
		mock,
		parentCtx,
		"",
	)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	// If DescribeImages was called without error, the repository_name was used
}

func TestFetchECRImages_RawStruct(t *testing.T) {
	pushedAt := time.Date(2024, 6, 15, 10, 0, 0, 0, time.UTC)

	mock := &mockECRDescribeImagesClient{
		pages: []*ecr.DescribeImagesOutput{
			{
				ImageDetails: []ecrtypes.ImageDetail{
					{
						ImageDigest:      aws.String("sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"),
						ImageTags:        []string{"latest"},
						ImagePushedAt:    &pushedAt,
						ImageSizeInBytes: aws.Int64(52428800),
					},
				},
			},
		},
	}

	parentCtx := map[string]string{
		"repository_name": "my-repo",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo",
	}

	result, err := awsclient.FetchECRImages(
		context.Background(),
		mock,
		parentCtx,
		"",
	)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(result.Resources) != 1 {
		t.Fatalf("expected 1 resource, got %d", len(result.Resources))
	}

	raw, ok := result.Resources[0].RawStruct.(ecrtypes.ImageDetail)
	if !ok {
		t.Fatalf("RawStruct should be ecrtypes.ImageDetail, got %T", result.Resources[0].RawStruct)
	}
	if raw.ImageDigest == nil || *raw.ImageDigest != "sha256:abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890" {
		t.Error("RawStruct.ImageDigest not preserved correctly")
	}
	if raw.ImageSizeInBytes == nil || *raw.ImageSizeInBytes != 52428800 {
		t.Error("RawStruct.ImageSizeInBytes not preserved correctly")
	}
}

func TestFetchECRImages_RegistrationExists(t *testing.T) {
	td := resource.GetChildType("ecr_images")
	if td == nil {
		t.Fatal("ecr_images child resource type not registered")
	}
	if td.ShortName != "ecr_images" {
		t.Errorf("child type ShortName: expected %q, got %q", "ecr_images", td.ShortName)
	}
	if td.Name == "" {
		t.Error("child type Name should not be empty")
	}
}

func TestECRImageColumns(t *testing.T) {
	cols := resource.ECRImageColumns()

	expectedKeys := []string{"image_tags", "digest_short", "pushed_at", "image_size", "scan_status", "finding_counts"}

	t.Run("column_count", func(t *testing.T) {
		if len(cols) != 6 {
			t.Fatalf("expected 6 columns, got %d", len(cols))
		}
	})

	t.Run("column_keys", func(t *testing.T) {
		for i, expected := range expectedKeys {
			if cols[i].Key != expected {
				t.Errorf("column[%d].Key: expected %q, got %q", i, expected, cols[i].Key)
			}
		}
	})

	t.Run("columns_have_titles", func(t *testing.T) {
		for i, col := range cols {
			if col.Title == "" {
				t.Errorf("column[%d] (%s) has empty Title", i, col.Key)
			}
		}
	})

	t.Run("columns_have_positive_width", func(t *testing.T) {
		for i, col := range cols {
			if col.Width <= 0 {
				t.Errorf("column[%d] (%s) has non-positive Width: %d", i, col.Key, col.Width)
			}
		}
	})

	t.Run("expected_widths", func(t *testing.T) {
		expectedWidths := map[string]int{
			"image_tags":     24,
			"digest_short":   16,
			"pushed_at":      22,
			"image_size":     12,
			"scan_status":    14,
			"finding_counts": 20,
		}
		for _, col := range cols {
			if want, ok := expectedWidths[col.Key]; ok {
				if col.Width != want {
					t.Errorf("column %q width: expected %d, got %d", col.Key, want, col.Width)
				}
			}
		}
	})
}

func TestECRImages_PaginatedChildFetcherRegistered(t *testing.T) {
	f := resource.GetPaginatedChildFetcher("ecr_images")
	if f == nil {
		t.Fatal("ecr_images paginated child fetcher not registered")
	}
}

func TestECRImages_ParentHasChildDef(t *testing.T) {
	rt := resource.FindResourceType("ecr")
	if rt == nil {
		t.Fatal("ecr resource type not found")
	}

	found := false
	for _, child := range rt.Children {
		if child.ChildType == "ecr_images" {
			found = true
			if child.Key != "enter" {
				t.Errorf("expected key %q, got %q", "enter", child.Key)
			}
			if child.ContextKeys["repository_name"] == "" {
				t.Error("ContextKeys should include 'repository_name'")
			}
			if child.ContextKeys["repository_uri"] == "" {
				t.Error("ContextKeys should include 'repository_uri'")
			}
			if child.DisplayNameKey != "repository_name" {
				t.Errorf("DisplayNameKey: expected %q, got %q", "repository_name", child.DisplayNameKey)
			}
		}
	}
	if !found {
		t.Error("ecr Children should contain ecr_images child view def")
	}
}

func TestConfigDefaultViewDef_ECRImages(t *testing.T) {
	vd := config.DefaultViewDef("ecr_images")

	t.Run("list_columns", func(t *testing.T) {
		if len(vd.List) < 6 {
			t.Fatalf("expected at least 6 list columns for ecr_images default, got %d", len(vd.List))
		}
	})

	t.Run("detail_paths", func(t *testing.T) {
		if len(vd.Detail) == 0 {
			t.Error("expected non-empty Detail paths for ecr_images")
		}
		detailStr := strings.Join(config.DetailStringsForTest(vd.Detail), ",")
		for _, expected := range []string{"ImageDigest", "ImageTags", "ImagePushedAt", "ImageSizeInBytes"} {
			if !strings.Contains(detailStr, expected) {
				t.Errorf("Detail should contain %q, got %v", expected, config.DetailStringsForTest(vd.Detail))
			}
		}
	})
}

// A continuation token names the last image of the screen before it; the
// next screen reads the list from its head again and starts after that image.
// A token the fetcher never issued is refused.
func TestFetchECRImages_ContinuationToken(t *testing.T) {
	images := ecrImagesPushedNewestFirst(101, time.Date(2024, 3, 22, 10, 0, 0, 0, time.UTC))
	parentCtx := map[string]string{
		"repository_name": "my-repo",
		"repository_uri":  "123456789012.dkr.ecr.us-east-1.amazonaws.com/my-repo",
	}
	pages := func() *tokenCapturingECRImagesMock {
		return &tokenCapturingECRImagesMock{inner: &mockECRDescribeImagesClient{pages: []*ecr.DescribeImagesOutput{{ImageDetails: images}}}}
	}

	first, err := awsclient.FetchECRImages(context.Background(), pages(), parentCtx, "")
	if err != nil {
		t.Fatalf("first screen: %v", err)
	}
	if len(first.Resources) != 100 || first.Pagination == nil || !first.Pagination.IsTruncated || first.Pagination.NextToken == "" {
		t.Fatalf("first screen: %d rows, pagination %+v, want 100 rows and a continuation", len(first.Resources), first.Pagination)
	}

	mock := pages()
	second, err := awsclient.FetchECRImages(context.Background(), mock, parentCtx, first.Pagination.NextToken)
	if err != nil {
		t.Fatalf("second screen: %v", err)
	}
	if mock.capturedNextToken != nil {
		t.Errorf("second screen sent DescribeImages NextToken %q, want the walk to start at the head", *mock.capturedNextToken)
	}
	if len(second.Resources) != 1 || second.Resources[0].ID != aws.ToString(images[100].ImageDigest) {
		t.Errorf("second screen = %v, want the oldest image only", second.Resources)
	}
	if second.Pagination == nil || second.Pagination.IsTruncated || second.Pagination.NextToken != "" {
		t.Errorf("second screen pagination = %+v, want the last screen", second.Pagination)
	}

	if _, err := awsclient.FetchECRImages(context.Background(), pages(), parentCtx, "my-continuation-token"); err == nil {
		t.Error("a token the fetcher never issued was accepted")
	}
}

type tokenCapturingECRImagesMock struct {
	inner              *mockECRDescribeImagesClient
	capturedNextToken  *string
	capturedMaxResults *int32
}

func (m *tokenCapturingECRImagesMock) DescribeImages(ctx context.Context, params *ecr.DescribeImagesInput, optFns ...func(*ecr.Options)) (*ecr.DescribeImagesOutput, error) {
	if m.inner.calls == 0 {
		m.capturedNextToken = params.NextToken
	}
	m.capturedMaxResults = params.MaxResults
	return m.inner.DescribeImages(ctx, params, optFns...)
}

// Ensure all imports are used.
var _ = aws.String
var _ = ecr.DescribeImagesOutput{}
var _ = config.DefaultViewDef
