// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package runtime

import (
	"testing"

	"github.com/k2m30/a9s/v3/core/resource"
)

// A sweep's work is its rows as a judge reads them: a reload that hands the
// same IDs with the same fields is the running sweep's work, and one whose
// fields changed is new work, since the running sweep judges the old rows.
func TestT12SweepWorkIsTheRowsAsJudged(t *testing.T) {
	snap := DispatchSnapshot{Profile: "example-readonly", Region: "us-east-1"}
	rows := func(state string) []resource.Resource {
		return []resource.Resource{
			{ID: "i-0acme2222bbbb3333", Fields: map[string]string{"state": "running"}},
			{ID: "i-0acme1111aaaa2222", Fields: map[string]string{"state": state}},
		}
	}
	running := newSweepWork(snap, "ec2", true, rows("stopped"))
	if same := newSweepWork(snap, "ec2", true, rows("stopped")); same != running {
		t.Error("the same rows in the same state are other work")
	}
	if changed := newSweepWork(snap, "ec2", true, rows("running")); changed == running {
		t.Error("a reload that changed a row's state is the running sweep's work, so its answer would land on rows it never judged")
	}
}
