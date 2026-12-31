// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// BucketEnriched wraps s3types.Bucket with the per-bucket configuration the
// list call (ListBuckets) never carries: resource policy, CORS rules, and
// lifecycle rules.
type BucketEnriched struct {
	s3types.Bucket
	Policy         any                     `json:"Policy,omitempty" yaml:"Policy,omitempty"`
	CORSRules      []s3types.CORSRule      `json:"CORSRules,omitempty" yaml:"CORSRules,omitempty"`
	LifecycleRules []s3types.LifecycleRule `json:"LifecycleRules,omitempty" yaml:"LifecycleRules,omitempty"`
}

// enrichS3 fetches the bucket's resource policy, CORS configuration, and
// lifecycle configuration. Uncached: three cheap per-bucket calls, and any
// of the three can change mid-session as an operator (or another engineer)
// edits bucket configuration — the case this detail view exists to surface.
func enrichS3(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[BucketEnriched]{
		id: func(b BucketEnriched, _ resource.Resource) (string, error) {
			return firstID("bucket has no name", b.Name)
		},
		reads: []detailRead[BucketEnriched]{
			{
				op: "GetBucketPolicy", members: []string{"Policy"}, absent: []string{"NoSuchBucketPolicy"},
				read: readBucket(func(ctx context.Context, api S3GetBucketPolicyAPI, bucket string, b *BucketEnriched) error {
					out, err := api.GetBucketPolicy(ctx, &s3.GetBucketPolicyInput{Bucket: &bucket})
					if err == nil && out.Policy != nil {
						b.Policy = parseJSONOrRaw(*out.Policy)
					}
					return err
				}),
			},
			{
				op: "GetBucketCors", members: []string{"CORSRules"}, absent: []string{"NoSuchCORSConfiguration"},
				read: readBucket(func(ctx context.Context, api S3GetBucketCorsAPI, bucket string, b *BucketEnriched) error {
					out, err := api.GetBucketCors(ctx, &s3.GetBucketCorsInput{Bucket: &bucket})
					if err == nil {
						b.CORSRules = out.CORSRules
					}
					return err
				}),
			},
			{
				op: "GetBucketLifecycleConfiguration", members: []string{"LifecycleRules"}, absent: []string{"NoSuchLifecycleConfiguration"},
				read: readBucket(func(ctx context.Context, api S3GetBucketLifecycleAPI, bucket string, b *BucketEnriched) error {
					out, err := api.GetBucketLifecycleConfiguration(ctx, &s3.GetBucketLifecycleConfigurationInput{Bucket: &bucket})
					if err == nil {
						b.LifecycleRules = out.Rules
					}
					return err
				}),
			},
		},
	})
}

// readBucket is readWith through the client of the bucket's own Region.
func readBucket[A any](read func(ctx context.Context, api A, bucket string, b *BucketEnriched) error) func(context.Context, *ServiceClients, string, *BucketEnriched) error {
	return func(ctx context.Context, c *ServiceClients, bucket string, b *BucketEnriched) error {
		return readWith(func(c *ServiceClients) any { return c.s3For(ctx, bucket) }, read)(ctx, c, bucket, b)
	}
}
