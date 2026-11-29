// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// kinesis_issue_enrichment.go — Wave 2 issue enrichment for the kinesis
// resource type. ListStreams returns kinesistypes.StreamSummary, which
// carries neither EncryptionType nor RetentionPeriodHours; both live on
// StreamDescriptionSummary, so both signals need DescribeStreamSummary and
// are wave 2 rather than wave 1.
package aws

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	kinesissvc "github.com/aws/aws-sdk-go-v2/service/kinesis"
	kinesistypes "github.com/aws/aws-sdk-go-v2/service/kinesis/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// kinesis canonical FindingCodes.
const (
	kinesisCodeUnencrypted  domain.FindingCode = "kinesis.unencrypted"
	kinesisCodeMinRetention domain.FindingCode = "kinesis.min-retention"
)

// kinesisDefaultRetentionHours is the retention a stream is created with. At
// or below it, a day-long consumer outage is data loss.
const kinesisDefaultRetentionHours int32 = 24

// EnrichKinesisStreamSummary runs kinesisSignals: DescribeStreamSummary per
// stream, for encryption-at-rest and retention posture.
func EnrichKinesisStreamSummary(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, kinesisSignals...)
}

var kinesisSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[*kinesistypes.StreamDescriptionSummary]{
		Name:    "DescribeStreamSummary",
		Codes:   []domain.FindingCode{kinesisCodeUnencrypted, kinesisCodeMinRetention},
		Applies: func(_ SignalPass, r resource.Resource) bool { return kinesisStreamName(r) != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*kinesistypes.StreamDescriptionSummary, error) {
			if p.Clients.Kinesis == nil {
				return nil, nil
			}
			api, ok := p.Clients.Kinesis.(KinesisDescribeStreamSummaryAPI)
			if !ok {
				return nil, nil
			}
			out, err := api.DescribeStreamSummary(ctx, &kinesissvc.DescribeStreamSummaryInput{StreamName: aws.String(kinesisStreamName(r))})
			if err != nil {
				// A stream that vanished between the listing and this call is
				// a race, not a failure to log.
				if isKinesisStreamGone(err) {
					return nil, notInspected(checkOf(err))
				}
				return nil, err
			}
			if out.StreamDescriptionSummary == nil {
				return nil, UnusableAnswerErr{Call: "DescribeStreamSummary", Field: "stream summary", Wording: "no stream summary in response"}
			}
			return out.StreamDescriptionSummary, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, sum *kinesistypes.StreamDescriptionSummary) error {
			if sum == nil {
				return nil
			}
			// AWS omits EncryptionType for an unencrypted stream and returns
			// NONE for others; both are the same fact.
			if sum.EncryptionType == "" || sum.EncryptionType == kinesistypes.EncryptionTypeNone {
				setWave2Finding(out, r.ID, kinesisCodeUnencrypted, []domain.DetailRow{{Label: "Encryption key", Value: "none", Tier: tierOf(kinesisCodeUnencrypted)}})
			}
			if h := sum.RetentionPeriodHours; h != nil && *h <= kinesisDefaultRetentionHours {
				setWave2Finding(out, r.ID, kinesisCodeMinRetention, []domain.DetailRow{{Label: "Records kept", Value: fmt.Sprintf("%dh", *h), Tier: tierOf(kinesisCodeMinRetention)}})
			}
			return nil
		},
	},
}

func kinesisStreamName(r resource.Resource) string {
	return cmp.Or(r.Fields["stream_name"], r.ID)
}

// isKinesisStreamGone reports whether err is Kinesis saying the stream no
// longer exists — the expected race between listing and describing.
func isKinesisStreamGone(err error) bool {
	var notFound *kinesistypes.ResourceNotFoundException
	return errors.As(err, &notFound)
}
