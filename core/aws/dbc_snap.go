// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/docdb"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// dbcSnapFindings is a cluster snapshot's state finding from the dbc-snap
// table beside its age and encryption, for a DocumentDB and an RDS cluster
// snapshot alike.
func dbcSnapFindings(status string, created *time.Time, encrypted *bool) []domain.Finding {
	var posture []domain.Finding
	if created != nil {
		ageD := int(time.Since(*created).Hours() / 24)
		if ageD > dbcSnapManualUnusedAfterDays {
			posture = append(posture, wave1Finding(CodeDBCSnapManualUnused, strconv.Itoa(ageD)))
		}
	}
	if encrypted != nil && !*encrypted {
		posture = append(posture, wave1Finding(CodeDBCSnapUnencrypted))
	}
	return withState("dbc-snap", status, posture)
}

// FetchDocDBClusterSnapshotsPage fetches a single page of DocumentDB cluster
// snapshots. The DocumentDB endpoint is shared with RDS and Neptune and
// answers every engine's snapshots; its Filters parameter is documented as
// not supported, so a snapshot that names another engine is skipped here.
func FetchDocDBClusterSnapshotsPage(ctx context.Context, api DocDBDescribeDBClusterSnapshotsAPI, continuationToken string) (resource.FetchResult, error) {
	input := &docdb.DescribeDBClusterSnapshotsInput{
		MaxRecords: aws.Int32(DefaultPageSize),
	}
	if continuationToken != "" {
		input.Marker = &continuationToken
	}

	output, err := api.DescribeDBClusterSnapshots(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("fetching DocumentDB cluster snapshots: %w", err)
	}

	var resources []resource.Resource

	for _, snapshot := range output.DBClusterSnapshots {
		if e := aws.ToString(snapshot.Engine); e != "" && e != "docdb" {
			continue
		}
		snapshotID := ""
		if snapshot.DBClusterSnapshotIdentifier != nil {
			snapshotID = *snapshot.DBClusterSnapshotIdentifier
		}

		clusterID := ""
		if snapshot.DBClusterIdentifier != nil {
			clusterID = *snapshot.DBClusterIdentifier
		}

		findings := dbcSnapFindings(aws.ToString(snapshot.Status), snapshot.SnapshotCreateTime, snapshot.StorageEncrypted)

		engine := ""
		if snapshot.Engine != nil {
			engine = *snapshot.Engine
		}

		snapshotType := ""
		if snapshot.SnapshotType != nil {
			snapshotType = *snapshot.SnapshotType
		}

		snapshotCreateTime := ""
		if snapshot.SnapshotCreateTime != nil {
			snapshotCreateTime = snapshot.SnapshotCreateTime.Format("2006-01-02 15:04")
		}

		storageType := ""
		if snapshot.StorageType != nil {
			storageType = *snapshot.StorageType
		}

		storageEncrypted := "false"
		if snapshot.StorageEncrypted != nil {
			storageEncrypted = strconv.FormatBool(*snapshot.StorageEncrypted)
		}

		r := withWave1(resource.Resource{
			ID:   snapshotID,
			Name: snapshotID,
			Fields: map[string]string{
				"snapshot_id":          snapshotID,
				"cluster_id":           clusterID,
				"status":               aws.ToString(snapshot.Status),
				"engine":               engine,
				"snapshot_type":        snapshotType,
				"snapshot_create_time": snapshotCreateTime,
				"storage_type":         storageType,
				"storage_encrypted":    storageEncrypted,
			},
			RawStruct: snapshot,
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
