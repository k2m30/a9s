// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit

import (
	"testing"

	"github.com/k2m30/a9s/v3/core/domain"
)

// r3601OnlyCode fails unless findings is exactly one finding of code: a
// parent's newest item that is not in a normal state raises the finding of
// its class, and no other.
func r3601OnlyCode(t *testing.T, where string, findings []domain.Finding, code string) {
	t.Helper()
	if len(findings) != 1 || string(findings[0].Code) != code {
		t.Errorf("%s: findings = %+v, want exactly %s", where, findings, code)
	}
}
