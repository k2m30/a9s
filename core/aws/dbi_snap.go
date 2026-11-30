// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// dbiSnapFindings is a snapshot's state finding from the dbi-snap table
// beside its encryption; a creating snapshot's phrase carries its progress.
func dbiSnapFindings(snap rdstypes.DBSnapshot) []domain.Finding {
	var posture []domain.Finding
	if isSnapUnencrypted(snap) {
		posture = append(posture, wave1Finding(CodeDBISnapUnencrypted))
	}
	status := aws.ToString(snap.Status)
	if _, code := catalog.LifecycleOf("dbi-snap", status); code == CodeDBISnapCreating {
		return withState("dbi-snap", status, posture, strconv.Itoa(int(aws.ToInt32(snap.PercentProgress))))
	}
	return withState("dbi-snap", status, posture)
}

// isSnapUnencrypted returns true when the snapshot's Encrypted field is
// explicitly false. nil (field not set) is treated as encrypted (no signal).
func isSnapUnencrypted(snap rdstypes.DBSnapshot) bool {
	return snap.Encrypted != nil && !*snap.Encrypted
}

// FetchDBISnapshotsPage fetches a single page of RDS snapshots.
func FetchDBISnapshotsPage(ctx context.Context, api RDSDescribeDBSnapshotsAPI, continuationToken string) (resource.FetchResult, error) {
	input := &rds.DescribeDBSnapshotsInput{
		MaxRecords: aws.Int32(DefaultPageSize),
	}
	if continuationToken != "" {
		input.Marker = &continuationToken
	}

	output, err := api.DescribeDBSnapshots(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("fetching RDS snapshots: %w", err)
	}

	var resources []resource.Resource

	for _, snap := range output.DBSnapshots {
		snapshotID := ""
		if snap.DBSnapshotIdentifier != nil {
			snapshotID = *snap.DBSnapshotIdentifier
		}

		dbInstance := ""
		if snap.DBInstanceIdentifier != nil {
			dbInstance = *snap.DBInstanceIdentifier
		}

		engine := ""
		if snap.Engine != nil {
			engine = *snap.Engine
		}

		snapshotType := ""
		if snap.SnapshotType != nil {
			snapshotType = *snap.SnapshotType
		}

		created := ""
		if snap.SnapshotCreateTime != nil {
			created = snap.SnapshotCreateTime.UTC().Format(time.RFC3339)
		}

		snapARN := ""
		if snap.DBSnapshotArn != nil {
			snapARN = *snap.DBSnapshotArn
		}

		encryptedStr := strconv.FormatBool(!isSnapUnencrypted(snap))

		findings := dbiSnapFindings(snap)

		r := withWave1(resource.Resource{
			ID:   snapshotID,
			Name: snapshotID,
			Fields: map[string]string{
				"snapshot_id":   snapshotID,
				"db_instance":   dbInstance,
				"status":        aws.ToString(snap.Status),
				"encrypted":     encryptedStr,
				"engine":        engine,
				"snapshot_type": snapshotType,
				"created":       created,
				"arn":           snapARN,
			},
			RawStruct: snap,
		}, findings...)

		resources = append(resources, r)
	}

	nextToken := ""
	isTruncated := false
	if output.Marker != nil {
		nextToken = *output.Marker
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
