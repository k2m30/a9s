package unit_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
)

// cutScanECR lists n images without scan summaries, as Basic Scanning does,
// and answers their scans through scan.
type cutScanECR struct {
	awsclient.ECRAPI
	n    int
	scan func(ctx context.Context, token *string) (*ecr.DescribeImageScanFindingsOutput, error)
}

func (f *cutScanECR) DescribeImages(_ context.Context, _ *ecr.DescribeImagesInput, _ ...func(*ecr.Options)) (*ecr.DescribeImagesOutput, error) {
	out := &ecr.DescribeImagesOutput{}
	for i := range f.n {
		out.ImageDetails = append(out.ImageDetails, ecrtypes.ImageDetail{
			ImageDigest:   aws.String(fmt.Sprintf("sha256:%04d", i)),
			ImageTags:     []string{fmt.Sprintf("v%d", i)},
			ImagePushedAt: aws.Time(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC).Add(-time.Duration(i) * time.Minute)),
		})
	}
	return out, nil
}

func (f *cutScanECR) DescribeImageScanFindings(ctx context.Context, in *ecr.DescribeImageScanFindingsInput, _ ...func(*ecr.Options)) (*ecr.DescribeImageScanFindingsOutput, error) {
	return f.scan(ctx, in.NextToken)
}

// Every image DescribeImages listed is a row of its own, also when the time
// for the list ended before its scan was asked for.
func TestTlist_ImagesWhoseScanWasNeverAskedForKeepTheirRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		f := &cutScanECR{n: 50, scan: func(ctx context.Context, _ *string) (*ecr.DescribeImageScanFindingsOutput, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		res, err := awsclient.FetchECRImages(ctx, f, map[string]string{"repository_name": "app"}, "")
		if err == nil || !strings.Contains(err.Error(), "50 of 50") {
			t.Errorf("err = %v, want all 50 scans reported", err)
		}
		for i, r := range res.Resources {
			if want := fmt.Sprintf("sha256:%04d", i); r.ID != want || r.Fields["finding_counts"] != "?" {
				t.Fatalf("row %d: ID %q, counts %q, want %q and ?", i, r.ID, r.Fields["finding_counts"], want)
			}
		}
		if len(res.Resources) != 50 {
			t.Errorf("%d rows, want 50", len(res.Resources))
		}
	})
}

// The object behind the row is what the detail, YAML and JSON print, where a
// count reads as exact: a scan read in part gives it none.
func TestTlist_AScanReadInPartIsNotAnExactCountInTheDetail(t *testing.T) {
	f := &cutScanECR{n: 1, scan: func(_ context.Context, token *string) (*ecr.DescribeImageScanFindingsOutput, error) {
		if token != nil {
			return nil, errors.New("connection reset")
		}
		return &ecr.DescribeImageScanFindingsOutput{
			ImageScanStatus:   &ecrtypes.ImageScanStatus{Status: ecrtypes.ScanStatusComplete},
			ImageScanFindings: &ecrtypes.ImageScanFindings{Findings: []ecrtypes.ImageScanFinding{{Severity: ecrtypes.FindingSeverityCritical}}},
			NextToken:         aws.String("2"),
		}, nil
	}}
	res, err := awsclient.FetchECRImages(t.Context(), f, map[string]string{"repository_name": "app"}, "")
	if err == nil || len(res.Resources) != 1 {
		t.Fatalf("%d rows, err %v, want the image and the failure", len(res.Resources), err)
	}
	r := res.Resources[0]
	img, ok := r.RawStruct.(ecrtypes.ImageDetail)
	if !ok || img.ImageScanFindingsSummary != nil || img.ImageScanStatus == nil {
		t.Errorf("object = %+v, want the scan status and no counts", r.RawStruct)
	}
	if got := r.Fields["finding_counts"]; !strings.Contains(got, "+") {
		t.Errorf("counts in the list = %q, want a lower bound", got)
	}
}
