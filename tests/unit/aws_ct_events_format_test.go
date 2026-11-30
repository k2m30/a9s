package unit

import (
	"testing"
	"time"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/semantics/ctevent"
)

// The TIME column of a CloudTrail event is a time: it reads in the one time
// layout every time column reads in, and fits its column.
func TestFormatCTTimestamp(t *testing.T) {
	td := resource.FindResourceType("ct-events")
	kind := td.ColumnKind("time", "")
	var width int
	for _, c := range td.Columns {
		if c.Key == "time" {
			width = c.Width
		}
	}
	cases := []struct {
		rfc3339 string
		want    string
	}{
		{"2026-04-07T17:00:59Z", "2026-04-07 17:00"},
		{"2026-01-01T00:00:00Z", "2026-01-01 00:00"},
		{"2026-12-31T23:59:59Z", "2026-12-31 23:59"},
	}

	for _, c := range cases {
		got := domain.FormatValue(kind, c.rfc3339, time.Now())
		if got != c.want {
			t.Errorf("ct-events TIME of %q reads %q, want %q", c.rfc3339, got, c.want)
		}
		if len(got) > width {
			t.Errorf("ct-events TIME %q (len %d) does not fit its %d-wide column", got, len(got), width)
		}
	}
}

// FormatCTTarget strips ARN noise; a cross-account ARN keeps its account ID inline.

func TestFormatCTTarget(t *testing.T) {
	const localAccount = "123456789012"

	cases := []struct {
		rawARN string
		want   string
	}{
		// S3 global bucket ARN — no account segment, always strip.
		{"arn:aws:s3:::webapp-assets-prod", "webapp-assets-prod"},
		// IAM user — same account, strip account.
		{"arn:aws:iam::123456789012:user/alice", "user/alice"},
		// Lambda function — same account, strip account.
		{"arn:aws:lambda:us-east-1:123456789012:function:my-fn", "function:my-fn"},
		// EC2 instance — same account, strip account.
		{"arn:aws:ec2:us-east-1:123456789012:instance/i-0abc", "instance/i-0abc"},
		// Cross-account IAM role — ARN account differs from local → retain account inline.
		{"arn:aws:iam::999988887777:role/Admin", "999988887777:role/Admin"},
		// S3 cross-account bucket ARN — no account segment, always strip regardless of "cross".
		{"arn:aws:s3:::shared-bucket", "shared-bucket"},
		{"not-an-arn", "not-an-arn"},
		{"", ""},
	}

	for _, c := range cases {
		got := ctevent.FormatCTTarget(c.rawARN, localAccount)
		if got != c.want {
			t.Errorf("FormatCTTarget(%q, %q) = %q, want %q per §5",
				c.rawARN, localAccount, got, c.want)
		}
	}
}
