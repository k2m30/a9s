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

// Only a newer enrichment of the whole type, in the same pair, takes over from
// a running sweep.
func TestTquotaDevSweepSupersedesOnlyOlderWorkOfItsType(t *testing.T) {
	old := sweepWork{profile: "example-readonly", region: "us-east-1", shortName: "ses", sweepGens: sweepGens{gen: 2, typeGen: 4}, whole: true}
	with := func(change func(*sweepWork)) sweepWork {
		w := old
		w.typeGen++
		change(&w)
		return w
	}
	for name, tc := range map[string]struct {
		w    sweepWork
		want bool
	}{
		"the list refreshed":     {with(func(*sweepWork) {}), true},
		"every type refreshed":   {with(func(w *sweepWork) { w.gen, w.typeGen = 3, 0 }), true},
		"the rows changed":       {with(func(w *sweepWork) { w.typeGen, w.rows = 4, "x" }), false},
		"an older sweep, queued": {with(func(w *sweepWork) { w.typeGen = 3 }), false},
		"an appended page":       {with(func(w *sweepWork) { w.whole = false }), false},
		"another type":           {with(func(w *sweepWork) { w.shortName = "waf" }), false},
		"another Region":         {with(func(w *sweepWork) { w.region = "eu-west-1" }), false},
		"another profile":        {with(func(w *sweepWork) { w.profile = "example-other" }), false},
	} {
		if got := tc.w.supersedes(old); got != tc.want {
			t.Errorf("%s: supersedes %v, want %v", name, got, tc.want)
		}
	}
}
