// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"strings"
	"testing"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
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
