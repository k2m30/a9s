// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/kinesis"
	kinesistypes "github.com/aws/aws-sdk-go-v2/service/kinesis/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// StreamEnriched wraps kinesistypes.StreamSummary, the list's row, with what
// only the stream's own summary says.
type StreamEnriched struct {
	kinesistypes.StreamSummary
	OpenShardCount       *int32                      `json:"OpenShardCount,omitempty" yaml:"OpenShardCount,omitempty"`
	RetentionPeriodHours *int32                      `json:"RetentionPeriodHours,omitempty" yaml:"RetentionPeriodHours,omitempty"`
	ConsumerCount        *int32                      `json:"ConsumerCount,omitempty" yaml:"ConsumerCount,omitempty"`
	EncryptionType       kinesistypes.EncryptionType `json:"EncryptionType,omitempty" yaml:"EncryptionType,omitempty"`
	KeyId                *string                     `json:"KeyId,omitempty" yaml:"KeyId,omitempty"`
}

func enrichKinesis(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[StreamEnriched]{
		id: func(s StreamEnriched, _ resource.Resource) (string, error) {
			return firstID("stream has no name", s.StreamName)
		},
		reads: []detailRead[StreamEnriched]{{
			op: "DescribeStreamSummary", members: []string{"OpenShardCount", "RetentionPeriodHours", "ConsumerCount", "EncryptionType", "KeyId"},
			read: readWith(func(c *ServiceClients) any { return c.Kinesis }, func(ctx context.Context, api KinesisDescribeStreamSummaryAPI, id string, s *StreamEnriched) error {
				out, err := api.DescribeStreamSummary(ctx, &kinesis.DescribeStreamSummaryInput{StreamName: &id})
				if err != nil {
					return err
				}
				if d := out.StreamDescriptionSummary; d != nil {
					s.OpenShardCount, s.RetentionPeriodHours, s.ConsumerCount = d.OpenShardCount, d.RetentionPeriodHours, d.ConsumerCount
					s.EncryptionType, s.KeyId = d.EncryptionType, d.KeyId
				}
				return nil
			}),
		}},
	})
}
