// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"strconv"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"

	"github.com/k2m30/a9s/v3/core/app"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// TestSort_CacheRowsSortLikeLiveRows sorts the same rows twice on a column
// whose displayed text does not sort the way the value does: once with the
// AWS struct attached (the frame right after a fetch) and once with only the
// stored Fields (the warm-cache frame the list opens on). The operator sees
// one list, so the two frames must be in the same order — otherwise the rows
// re-order under the cursor the moment the fetch lands.
func TestSort_CacheRowsSortLikeLiveRows(t *testing.T) {
	for _, tc := range []struct {
		shortName string
		colTitle  string
		live      []resource.Resource
		wantFirst string
	}{
		{
			shortName: "ddb",
			colTitle:  "Size",
			live: []resource.Resource{
				sortDDBRow("table-big", 2048),
				sortDDBRow("table-small", 900),
			},
			wantFirst: "table-small",
		},
		{
			shortName: "dbi",
			colTitle:  "Status",
			// An instance that is "available" to AWS but publicly reachable
			// shows the finding phrase, not the raw status, so the two sort
			// the other way round from each other.
			live: []resource.Resource{
				sortDBIRow("db-creating", "creating", ""),
				sortDBIRow("db-exposed", "available", "publicly accessible"),
			},
			wantFirst: "db-exposed",
		},
	} {
		t.Run(tc.shortName, func(t *testing.T) {
			key := sortColKeyByTitle(t, tc.shortName, tc.colTitle)

			live := sortRowOrder(t, tc.shortName, key, tc.live)
			cached := sortRowOrder(t, tc.shortName, key, sortStripRawStruct(tc.live))

			if live[0] != tc.wantFirst {
				t.Errorf("live rows sorted by %q start with %q, want %q", tc.colTitle, live[0], tc.wantFirst)
			}
			if cached[0] != live[0] {
				t.Errorf("the cached frame sorted by %q starts with %q but the live frame starts with %q — the list re-orders under the operator when the fetch lands",
					tc.colTitle, cached[0], live[0])
			}
		})
	}
}

func sortColKeyByTitle(t *testing.T, shortName, title string) string {
	t.Helper()
	ctrl := newTestController(t)
	for _, c := range ctrl.ResolveColumnsForType(shortName) {
		if c.Title == title {
			return c.SortColKey()
		}
	}
	t.Fatalf("%s has no column titled %q", shortName, title)
	return ""
}

// sortRowOrder opens a list of shortName, sorts it on key and returns the row
// IDs in rendered order.
func sortRowOrder(t *testing.T, shortName, key string, rows []resource.Resource) []string {
	t.Helper()
	ctrl := newTestController(t)
	sortOpenList(ctrl, shortName)
	ctrl.ApplyResourcesLoaded(shortName, rows, nil, false)
	ctrl.Apply(app.Action{Kind: app.ActionSort, Arg: key})
	body := ctrl.Snapshot().Body.List
	if body == nil {
		t.Fatalf("%s: no list body", shortName)
	}
	ids := make([]string, 0, len(body.Rows))
	for _, row := range body.Rows {
		ids = append(ids, row.Cells[body.IdentityCol])
	}
	if len(ids) != len(rows) {
		t.Fatalf("%s: sorted %d rows, want %d", shortName, len(ids), len(rows))
	}
	return ids
}

// sortStripRawStruct is the warm-cache shape of the same rows: the stored
// Fields survive a restart, the AWS struct does not.
func sortStripRawStruct(rows []resource.Resource) []resource.Resource {
	out := make([]resource.Resource, len(rows))
	for i, r := range rows {
		r.RawStruct = nil
		out[i] = r
	}
	return out
}

func sortDDBRow(name string, sizeBytes int64) resource.Resource {
	return resource.Resource{
		ID: name, Name: name,
		Fields: map[string]string{
			"table_name": name, "status": "ACTIVE", "size_bytes": strconv.FormatInt(sizeBytes, 10),
		},
		RawStruct: &ddbtypes.TableDescription{
			TableName: aws.String(name), TableSizeBytes: aws.Int64(sizeBytes),
		},
	}
}

func sortDBIRow(name, status, phrase string) resource.Resource {
	var findings []domain.Finding
	if phrase != "" {
		findings = []domain.Finding{{Code: "TEST", Phrase: phrase, Severity: domain.SevWarn, Source: "wave1"}}
	}
	return resource.Resource{
		ID: name, Name: name, Findings: findings,
		Fields: map[string]string{
			"db_identifier": name, "status": status,
		},
		RawStruct: &rdstypes.DBInstance{
			DBInstanceIdentifier: aws.String(name), DBInstanceStatus: aws.String(status),
		},
	}
}
