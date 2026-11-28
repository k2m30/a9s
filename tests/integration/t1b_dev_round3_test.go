//go:build integration

package integration

import (
	"testing"

	demofixtures "github.com/k2m30/a9s/v3/core/demo/fixtures"
)

// A parent's newest-item cell is written by its Wave-2 answer, which a fresh
// list fetch does not repeat when the fetch is partial (the cb list leaves one
// project's details unread), so the rendered list keeps the answer's cell.
func TestT1bDev3_ParentListsShowTheirNewestItemAfterTheListFetch(t *testing.T) {
	scenario := fullIntegrationNewDemoScenario(t)
	runDemoStartup(t, scenario)
	for _, tc := range []struct{ list, id, want string }{
		{"cb", "acme-api-build", "in progress"},
		{"glue", demofixtures.GlueInFlightNewest, "running"},
		{"sfn", demofixtures.SFNInFlightNewest, "running"},
	} {
		scenario.OpenList(tc.list)
		scenario.ExpectRowStatusEquals(tc.id, tc.want)
		scenario.Back()
	}
}
