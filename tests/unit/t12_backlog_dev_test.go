// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"strings"
	"testing"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// A row's mark joins the causes of its marked signals. Each declared cause
// keeps its own sentence, and the call names among them share the one
// sentence that names them.
func TestT12Backlog_JoinedCausesReadEachCausesSentence(t *testing.T) {
	got := awsclient.NotInspectedSentence("GetPolicy, " + awsclient.CheckCap + ", ListFunctionUrlConfigs")
	if want := awsclient.NotInspectedSentence(awsclient.CheckCap); !strings.Contains(got, want) {
		t.Errorf("sentence %q does not carry the cap's own sentence %q", got, want)
	}
	if !strings.Contains(got, "GetPolicy or ListFunctionUrlConfigs") {
		t.Errorf("sentence %q does not name both calls in the one call sentence", got)
	}
	if strings.Contains(got, awsclient.CheckCap) {
		t.Errorf("sentence %q repeats the cap's cause text", got)
	}
}

// A routine phrase states no verdict, so a row whose verdict is undecided
// reads "not inspected" over it; an issue phrase is a verdict and keeps the
// cell.
func TestT12Backlog_UndecidedRowReadsNotInspectedOverARoutinePhrase(t *testing.T) {
	for _, tc := range []struct {
		sev  domain.Severity
		want string
	}{
		{domain.SevDim, domain.NotInspectedPhrase},
		{domain.SevOK, domain.NotInspectedPhrase},
		{domain.SevWarn, "acme phrase"},
	} {
		c, core := newTestControllerAndCore(t)
		c.Apply(app.Action{Kind: app.ActionCommand, Arg: "ec2"})
		rows := uninspectedEC2Rows()
		rows[0].Findings = []domain.Finding{{Code: "ec2.acme", Phrase: "acme phrase", Severity: tc.sev, Source: "wave1"}}
		c.ApplyResourcesLoaded("ec2", rows, nil, false)
		core.ObserveRows("ec2", rows, &resource.PaginationMeta{}, session.OriginFetch, false)
		intents, _ := core.HandleEvent(messages.EnrichmentChecked{
			ResourceType: "ec2",
			TruncatedIDs: map[string]string{rows[0].ID: uninspectedCheck},
		})
		c.ApplyIntents(intents)
		if got := statusCellFor(t, *c.Snapshot().Body.List, rows[0].ID); got != tc.want {
			t.Errorf("severity %v: Status cell = %q, want %q", tc.sev, got, tc.want)
		}
	}
}
