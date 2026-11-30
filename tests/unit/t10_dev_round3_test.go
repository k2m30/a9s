// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"regexp"
	"testing"
)

var t10DevShownTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$`)

// A value of a declared kind other than text is never a credential, so the
// detail shows an IAM user's password-last-used time though the key names a
// password.
func TestT10Dev_PasswordLastUsedIsShownAsATime(t *testing.T) {
	shown := 0
	for _, row := range t9bDemoRows(t) {
		if row.typ != "iam-user" || row.res.Fields["password_last_used"] == "" {
			continue
		}
		for _, f := range aws6DetailRows(t, row.res, "iam-user") {
			if f.Path != "password_last_used" {
				continue
			}
			shown++
			if !t10DevShownTime.MatchString(f.Value) {
				t.Errorf("iam-user %s: detail password_last_used = %q, want the time", row.res.ID, f.Value)
			}
		}
	}
	if shown == 0 {
		t.Fatal("no demo iam-user detail row shows password_last_used")
	}
}
