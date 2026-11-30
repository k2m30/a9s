// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit

import (
	"errors"
	"strings"
	"testing"

	"github.com/k2m30/a9s/v3/core/runtime/messages"
)

// A detail enrichment whose event names no type still reads as one sentence:
// the subject's words are separated by one space.
func TestT11bDev_EnrichFailureLineWithNoTypeHasNoDoubleSpace(t *testing.T) {
	ctrl := newTestController(t)
	ctrl.Handle(messages.EnrichDetailResult{ResourceID: "i-0acme1234567890ab", Err: errors.New("connection reset")})
	lines := ctrl.ErrorHistoryLines()
	if len(lines) == 0 {
		t.Fatal("the enrich failure left no error log entry")
	}
	if last := lines[len(lines)-1]; strings.Contains(last, "  ") || !strings.Contains(last, "enrich i-0acme1234567890ab: connection reset") {
		t.Errorf("enrich failure line %q, want \"enrich i-0acme1234567890ab: connection reset\"", last)
	}
}
