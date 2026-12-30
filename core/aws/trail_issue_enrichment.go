// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// trail_issue_enrichment.go — Wave 2 issue enrichment for the trail resource type.
package aws

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// EnrichTrail runs trailSignals: each trail's logging health and the posture
// of the bucket it delivers to. They are independent reads, so a refused one
// leaves only its own signals unread.
func EnrichTrail(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, trailSignals...)
}

// trailBucketPublicAnswer is the public verdict of the bucket one trail
// delivers to; read is false when the session has no client that serves it.
// owned and known say whether the session's account owns the bucket, which
// the verdict needs only when it differs for a foreign bucket.
type trailBucketPublicAnswer struct {
	read         bool
	pub          s3PublicRead
	ownerNeeded  bool
	owned, known bool
}

var trailSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// GetTrailStatus is the only source of a trail's logging health.
	&Signal[*cloudtrail.GetTrailStatusOutput]{
		Name:    "GetTrailStatus",
		Codes:   []domain.FindingCode{CodeTrailNotLogging, CodeTrailDeliveryError, CodeTrailDeliveryStale},
		Fields:  []string{"is_logging", "latest_delivery_error", "latest_delivery_time"},
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.Fields["trail_arn"] != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*cloudtrail.GetTrailStatusOutput, error) {
			if p.Clients.CloudTrail == nil {
				return nil, nil
			}
			return p.Clients.CloudTrail.GetTrailStatus(ctx, &cloudtrail.GetTrailStatusInput{Name: aws.String(r.Fields["trail_arn"])})
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, status *cloudtrail.GetTrailStatusOutput) error {
			if status == nil {
				return nil
			}
			fields := map[string]string{"is_logging": "", "latest_delivery_error": aws.ToString(status.LatestDeliveryError), "latest_delivery_time": ""}
			if status.IsLogging != nil {
				fields["is_logging"] = strconv.FormatBool(*status.IsLogging)
			}
			if status.LatestDeliveryTime != nil {
				fields["latest_delivery_time"] = domain.TimeValue(*status.LatestDeliveryTime)
			}
			out.FieldUpdates[r.ID] = fields
			for _, f := range trailStatusFindings(fields["is_logging"], fields["latest_delivery_error"], fields["latest_delivery_time"]) {
				addWave2Finding(out, r.ID, f, nil)
			}
			return nil
		},
	},
	// The bucket is asked directly rather than joined to the s3 resource
	// cache: a join only answers once the operator has opened the bucket
	// list, so in production it would be silent exactly when nobody has
	// looked, which is when the audit trail sitting in a public bucket
	// matters most.
	&Signal[trailBucketPublicAnswer]{
		Name:    "log bucket public access",
		Codes:   []domain.FindingCode{CodeTrailLogBucketPublic},
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.Fields["s3_bucket"] != "" },
		Key:     trailBucket,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (trailBucketPublicAnswer, error) {
			bucket := r.Fields["s3_bucket"]
			api, err := trailBucketAPI[s3PublicAPI](ctx, p, bucket)
			if err != nil {
				return trailBucketPublicAnswer{}, err
			}
			if api == nil {
				return trailBucketPublicAnswer{}, nil
			}
			a := trailBucketPublicAnswer{read: true, pub: s3PublicVerdict(ctx, p.Clients, api, bucket)}
			// The verdict that holds only if the session's account owns the
			// bucket needs that fact; one both readings agree on does not.
			ownDecided, public := a.pub.public(false)
			if foreignDecided, foreignPublic := a.pub.public(true); foreignDecided != ownDecided || foreignPublic != public {
				a.ownerNeeded = true
				a.owned, a.known = trailBucketOwned(p.Cache, bucket)
			}
			return a, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a trailBucketPublicAnswer) error {
			if !a.read {
				return nil
			}
			bucket := r.Fields["s3_bucket"]
			// A read that failed leaves the trail's posture unknown, not clean. A
			// deleted bucket is an answer about the trail rather than a row that
			// went away: there is no bucket posture to report, and
			// GetTrailStatus's delivery error says what it costs the trail.
			var errs []error
			for _, err := range append(slices.Clone(a.pub.failures), a.pub.unreachable) {
				if err != nil && !IsNotFoundErr(err) {
					errs = append(errs, err)
				}
			}
			_, public := a.pub.public(false)
			if a.ownerNeeded {
				foreignDecided, foreignPublic := a.pub.public(true)
				switch {
				case !a.known:
					public = false
					errs = append(errs, notInspected(checkListIncomplete("s3")))
				case !a.owned:
					public = foreignPublic
					if !foreignDecided && a.pub.foreignPABRead {
						errs = append(errs, notInspected(checkOwnerBlockUnknown))
					}
				}
			}
			if public {
				setWave2Finding(out, r.ID, CodeTrailLogBucketPublic, []domain.DetailRow{{Label: "Bucket", Value: bucket, Tier: tierOf(CodeTrailLogBucketPublic)}})
			}
			return errors.Join(errs...)
		},
	},
	&Signal[*s3.GetBucketLoggingOutput]{
		Name:    "GetBucketLogging",
		Codes:   []domain.FindingCode{CodeTrailLogBucketNoAccessLogging},
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.Fields["s3_bucket"] != "" },
		Key:     trailBucket,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*s3.GetBucketLoggingOutput, error) {
			bucket := r.Fields["s3_bucket"]
			api, err := trailBucketAPI[S3GetBucketLoggingAPI](ctx, p, bucket)
			if err != nil {
				return nil, err
			}
			if api == nil {
				return nil, nil
			}
			logging, err := api.GetBucketLogging(ctx, &s3.GetBucketLoggingInput{Bucket: aws.String(bucket)})
			if IsNotFoundErr(err) {
				return nil, nil
			}
			return logging, err
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, logging *s3.GetBucketLoggingOutput) error {
			if logging != nil && logging.LoggingEnabled == nil {
				bucket := r.Fields["s3_bucket"]
				setWave2Finding(out, r.ID, CodeTrailLogBucketNoAccessLogging, []domain.DetailRow{{Label: "Bucket", Value: bucket, Tier: tierOf(CodeTrailLogBucketNoAccessLogging)}})
			}
			return nil
		},
	},
}

// trailBucket is the bucket a trail delivers to: every trail that names it
// is answered by one read in a pass.
func trailBucket(r resource.Resource) string { return r.Fields["s3_bucket"] }

// trailBucketAPI is the S3 client of the region a trail's bucket lives in,
// which is commonly not the one the session is browsing, resolved once per
// bucket for the pass; nil when it cannot serve the read A.
func trailBucketAPI[A comparable](ctx context.Context, p SignalPass, bucket string) (api A, err error) {
	if p.Clients.S3 == nil {
		return api, nil
	}
	client, err := bucketFor(ctx, p, bucket)
	api, _ = client.(A)
	return api, err
}

// trailBucketOwned reports whether the session's account owns bucket, read
// off the loaded s3 list: ListBuckets "Returns a list of all buckets owned by
// the authenticated sender of the request", so a bucket on it is the
// account's, and one absent from a complete list belongs to another account.
// known is false when the list is not loaded in full. The account-level
// public access block applies only to the account's own buckets.
func trailBucketOwned(cache resource.ResourceCache, bucket string) (owned, known bool) {
	rows, check := completeIDList(cache, "s3")
	if slices.ContainsFunc(rows, func(r resource.Resource) bool { return r.ID == bucket }) {
		return true, true
	}
	return false, check == ""
}
