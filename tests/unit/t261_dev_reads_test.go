package unit_test

import (
	"context"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// S3 answers PermanentRedirect for a bucket of another Region: nothing was
// read, so the row must not read as a bucket with no policy. Where the bucket
// lives is no failure, so the error log stays empty.
func TestT261_S3_BucketOfAnotherRegionIsNotRead(t *testing.T) {
	f := &t261S3{before: func(_ context.Context, op string) error {
		return t261S3Fail(op, "PermanentRedirect", "The bucket you are attempting to access must be addressed using the specified endpoint")
	}}
	page := t261Open(t, "s3", t261Bucket())
	enriched, err := t261EnrichS3(t.Context(), f, t261Bucket())
	page.handle(enriched, err)
	page.wantNotRead(t, "Policy", "PermanentRedirect")
	if err != nil || len(page.ctrl.ErrorHistoryLines()) != 0 {
		t.Errorf("error %v, log %q, want neither", err, page.ctrl.ErrorHistoryLines())
	}
}

// The CORS and lifecycle rows are not on the default page, so the error log
// has to name every read that was refused, not the first one.
func TestT261_S3_ErrorLogNamesEveryRefusedRead(t *testing.T) {
	f := &t261S3{before: func(_ context.Context, op string) error { return t261S3Denied(op) }}
	page := t261Open(t, "s3", t261Bucket())
	page.handle(t261EnrichS3(t.Context(), f, t261Bucket()))
	log := strings.Join(page.ctrl.ErrorHistoryLines(), "\n")
	for _, action := range []string{"s3:GetBucketPolicy", "s3:GetBucketCors", "s3:GetBucketLifecycle"} {
		if !strings.Contains(log, action) {
			t.Errorf("error log = %q, want %s", log, action)
		}
	}
}

// A row that says why a role was not read is not a link to a role.
func TestT261_ANotReadRowIsNoLink(t *testing.T) {
	dctx, inj := t261Demo()
	inj.fail = t576DenyOp("DescribeStateMachine")
	arn := "arn:aws:states:us-east-1:123456789012:stateMachine:acme-orders"
	row := resource.Resource{ID: "acme-orders", Name: "acme-orders", Type: "sfn", RawStruct: sfntypes.StateMachineListItem{Name: aws.String("acme-orders"), StateMachineArn: aws.String(arn)}}
	page := t261Open(t, "sfn", row)
	page.handle(resource.GetDetailEnricher("sfn")(t.Context(), dctx, row))
	page.wantNotRead(t, "RoleArn", "not authorized")
	for _, f := range page.ctrl.Snapshot().Body.Detail.Fields {
		if f.Path == "RoleArn" && f.IsNavigable {
			t.Errorf("RoleArn row %q opens %s", f.Value, f.TargetType)
		}
	}
}

// ListPolicies names the default version too, so a role that may read a
// version but not the policy still sees the document of the listed one.
func TestT261_Policy_DocumentOfTheListedVersionWithGetPolicyRefused(t *testing.T) {
	rows := t261Rows(t)["policy"]
	if len(rows) == 0 {
		t.Fatal("the demo has no policy")
	}
	dctx, inj := t261Demo()
	inj.fail = t576DenyOp("GetPolicy")
	page := t261Open(t, "policy", rows[0])
	page.handle(resource.GetDetailEnricher("policy")(t.Context(), dctx, rows[0]))
	page.wantNotRead(t, "Description", "not authorized")
	page.wantShown(t, "Document", "Statement")
}
