// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Pins two facts about what the controller does
// on a caller's goroutine:
//
//   - reading a warm screen is a read. Two readers of the same session must
//     overlap, not queue behind each other.
//   - persisting a fetch result is not the caller's work. The marshal of the
//     whole row set must not sit in the latency of the absorption that
//     triggered it, and moving it off must leave the same file on disk.
package unit

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/k2m30/a9s/v3/core/app"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
)

// TestWarmSnapshot_TwoReadersOverlap: building a warm screen reads state it
// does not change, so two web requests against one session must not take
// turns. The first reader is held inside its snapshot, at the console-link
// lookup every list snapshot makes, until the second has returned: a reader
// that takes the write lock cannot return while the first still holds it.
// The deadline is only how long the test waits for a reader that is blocked;
// an overlapping one returns at once on any machine.
func TestWarmSnapshot_TwoReadersOverlap(t *testing.T) {
	const child = "wipfix_gated_child"
	var armed atomic.Bool
	entered, release := make(chan struct{}), make(chan struct{})
	resource.SetChildTypeForTest(resource.ResourceTypeDef{
		Name:      "Gated Child",
		ShortName: child,
		Columns:   []resource.Column{{Key: "id", Title: "ID", Width: 20}},
		ConsoleURL: func(domain.Resource, string, string) string {
			if armed.CompareAndSwap(true, false) {
				close(entered)
				<-release
			}
			return ""
		},
	})
	t.Cleanup(func() { resource.CleanupChildTypeForTest(child) })

	c := newTestController(t)
	c.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: runtime.ScreenChildList, Context: runtime.ScreenContext{ResourceType: child}}})
	c.EnsureListState()
	c.ApplyResourcesLoaded(child, []resource.Resource{
		{ID: "acme-item-1", Name: "acme-item-1", Fields: map[string]string{"id": "acme-item-1"}},
		{ID: "acme-item-2", Name: "acme-item-2", Fields: map[string]string{"id": "acme-item-2"}},
	}, &domain.PaginationMeta{}, false)
	if body := c.Snapshot().Body.List; body == nil || len(body.Rows) != 2 {
		t.Fatalf("precondition: the child list renders %v, want its 2 rows", body)
	}

	armed.Store(true)
	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		c.Snapshot()
	}()
	select {
	case <-entered:
	case <-time.After(20 * time.Second):
		close(release)
		t.Fatal("the first warm snapshot never asked for the console link")
	}

	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		c.Snapshot()
	}()
	select {
	case <-secondDone:
	case <-time.After(20 * time.Second):
		t.Error("a second warm snapshot did not return while the first was still inside its own — " +
			"reading a screen that changes nothing takes the write lock")
	}
	close(release)
	<-firstDone
	<-secondDone
}

// TestColdSnapshot_ConcurrentFirstReadsAreWellFormed is the negative half:
// whatever lock a warm read takes, the FIRST read of a screen still has to
// build the memo, which is a mutation. Two goroutines arriving on a cold
// controller together are the hazard the write lock exists for — a read lock
// alone races that build, and under -race this is the probe that says so.
// Both readers must come back with the whole list.
//
// Correctness, not timing: under the detector a memo build is a small
// fraction of a snapshot, so "warm is faster than cold" is not measurable
// there and would only add a flake.
func TestColdSnapshot_ConcurrentFirstReadsAreWellFormed(t *testing.T) {
	c := newTestController(t)
	_, _ = c.Apply(app.Action{Kind: app.ActionCommand, Arg: "ec2"})
	_, _ = handlePage(c, messages.ResourcesLoaded{
		ResourceType: "ec2",
		Resources:    wipfixEC2Rows(6000),
		Pagination:   &domain.PaginationMeta{IsTruncated: false},
		Provenance:   messages.FetchProvenanceCanonicalList,
	})

	got := make([]int, 2)
	var wg sync.WaitGroup
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if body := c.Snapshot().Body.List; body != nil {
				got[i] = len(body.Rows)
			}
		}()
	}
	wg.Wait()

	for i, n := range got {
		if n != 6000 {
			t.Errorf("cold reader %d rendered %d rows, want 6000 — the first read of a screen "+
				"still has to build its memo, and two arriving together must both get a whole list",
				i, n)
		}
	}
	if body := c.Snapshot().Body.List; body == nil || len(body.Rows) != 6000 {
		t.Errorf("the read after them rendered %v rows, want 6000", body)
	}
}

// wipfixEC2TypeFiles returns the ec2 type files under this test's config
// folder. Nothing else in the test writes one, so its presence is the save
// having run and nothing else.
func wipfixEC2TypeFiles(t *testing.T) []string {
	t.Helper()
	pattern := filepath.Join(os.Getenv("A9S_CONFIG_FOLDER"), "cache", "*", "ec2.yaml")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("globbing %s: %v", pattern, err)
	}
	return matches
}

// TestLargeFetchAbsorb_CallerDoesNotWaitForTheMarshal asks what has happened
// when the caller comes back, rather than
// how long it took to come back. The marshal of a 12000-row set is work the
// save lane owns: the caller returns with it still outstanding, and it lands
// when the queue drains. A build that marshals on the caller's goroutine has
// written the file by the time Handle returns, which is what this reads.
//
// No clock, so nothing here is faster or slower on a loaded machine.
func TestLargeFetchAbsorb_CallerDoesNotWaitForTheMarshal(t *testing.T) {
	c := newTestController(t)
	_, _ = c.Apply(app.Action{Kind: app.ActionCommand, Arg: "ec2"})

	_, _ = handlePage(c, messages.ResourcesLoaded{
		ResourceType: "ec2",
		Resources:    wipfixEC2Rows(12000),
		Pagination:   &domain.PaginationMeta{IsTruncated: false},
		Provenance:   messages.FetchProvenanceCanonicalList,
	})

	if written := wipfixEC2TypeFiles(t); len(written) != 0 {
		t.Errorf("the ec2 type file %v was already on disk when the absorption returned — the row "+
			"set's YAML marshal ran in the latency of the fetch that triggered it, and every key "+
			"press waits behind it", written)
	}

	c.WaitForCacheWrites()

	if written := wipfixEC2TypeFiles(t); len(written) != 1 {
		t.Errorf("the queue drained and %d ec2 type files exist, want 1 — a save the caller does not "+
			"wait for still has to land", len(written))
	}
	if body := c.Snapshot().Body.List; body == nil || len(body.Rows) != 12000 {
		got := 0
		if body != nil {
			got = len(body.Rows)
		}
		t.Errorf("the list holds %d rows after absorbing 12000 — a caller that waits for less must "+
			"not come back with less", got)
	}
}

// TestLargeFetchAbsorb_StillWritesTheSameFile: the file the save lane writes
// off the caller's goroutine must match the golden a synchronous marshal of
// this bench produces.
func TestLargeFetchAbsorb_StillWritesTheSameFile(t *testing.T) {
	c := newTestController(t)
	cfg := os.Getenv("A9S_CONFIG_FOLDER")
	_, _ = c.Apply(app.Action{Kind: app.ActionCommand, Arg: "ec2"})
	_, _ = handlePage(c, messages.ResourcesLoaded{
		ResourceType: "ec2",
		Resources:    wipfixEC2Rows(50),
		Pagination:   &domain.PaginationMeta{IsTruncated: false},
		Provenance:   messages.FetchProvenanceCanonicalList,
	})

	// Both save lanes drain through the one queue WaitForCacheWrites waits on,
	// so ask the queue instead of racing it — a poll would pass on whatever
	// version happened to be on disk when it looked.
	c.WaitForCacheWrites()

	pattern := filepath.Join(cfg, "cache", "*", "ec2.yaml")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("globbing %s: %v", pattern, err)
	}
	if len(matches) != 1 {
		t.Fatalf("found %d ec2 type files under %s, want 1 — a save moved off the caller's "+
			"goroutine must still land", len(matches), pattern)
	}
	written, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("reading %s: %v", matches[0], err)
	}

	golden, err := os.ReadFile(filepath.Join("testdata", "wipfix_ec2_50rows.yaml"))
	if err != nil {
		t.Fatalf("reading the golden: %v", err)
	}
	if got, want := wipfixWithoutSavedAt(written), wipfixWithoutSavedAt(golden); got != want {
		t.Errorf("the ec2 type file differs from the one this tree writes today "+
			"(%d bytes against %d); first difference at %s",
			len(got), len(want), wipfixFirstDiff(got, want))
	}
}

// wipfixWithoutSavedAt drops the save timestamp, the one line that cannot be
// identical across two runs.
func wipfixWithoutSavedAt(b []byte) string {
	var kept []string
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "saved_at:") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// wipfixFirstDiff names the first line at which got and want part company.
func wipfixFirstDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range max(len(g), len(w)) {
		gl, wl := "<absent>", "<absent>"
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			return "line " + strconv.Itoa(i+1) + ": got " + gl + ", want " + wl
		}
	}
	return "<none>"
}
