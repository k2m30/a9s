// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/internal/tui"
)

func t12FunctionRows(from, to int) []resource.Resource {
	var rows []resource.Resource
	for i := from; i <= to; i++ {
		name := fmt.Sprintf("acme-worker-%02d", i)
		rows = append(rows, resource.Resource{ID: name, Name: name, Type: "lambda", Fields: map[string]string{
			"function_name": name,
			"runtime":       "python3.12",
			"arn":           "arn:aws:lambda:us-east-1:123456789012:function:" + name,
		}})
	}
	return rows
}

// t12Ledger records every row the lambda enricher is asked about. The first
// sweep it serves waits on release, so it is still running while the test
// loads more and reopens the list.
type t12Ledger struct {
	mu      sync.Mutex
	asked   map[string]int
	calls   int
	started chan struct{}
	release chan struct{}
}

func (l *t12Ledger) enrich(_ context.Context, _ *awsclient.ServiceClients, rows []resource.Resource, _ resource.ResourceCache) (awsclient.IssueEnricherResult, error) {
	l.mu.Lock()
	l.calls++
	first := l.calls == 1
	for _, r := range rows {
		l.asked[r.ID]++
	}
	l.mu.Unlock()
	if first {
		close(l.started)
		<-l.release
	}
	return awsclient.IssueEnricherResult{
		Findings:         map[string][]domain.Finding{},
		AttentionDetails: map[string]map[domain.FindingCode]domain.AttentionDetail{},
		TruncatedIDs:     map[string]string{},
		FieldUpdates:     map[string]map[string]string{},
	}, nil
}

func (l *t12Ledger) snapshot() (map[string]int, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[string]int, len(l.asked))
	for k, v := range l.asked {
		out[k] = v
	}
	return out, l.calls
}

// t12Background runs every command off the update loop, the way the Bubble
// Tea runtime does; their messages are not fed back, and wg counts them.
func t12Background(cmds []tea.Cmd, wg *sync.WaitGroup) {
	for _, c := range cmds {
		wg.Go(func() {
			msg := c()
			if batch, ok := msg.(tea.BatchMsg); ok {
				t12Background(batch, wg)
			}
		})
	}
}

// t12Deliver runs a fetch command and feeds the page it loads back through
// Update, returning the command Update answered the page with.
func t12Deliver(t *testing.T, m tui.Model, cmd tea.Cmd) (tui.Model, []tea.Cmd) {
	t.Helper()
	var follow []tea.Cmd
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, inner := range msg {
				walk(inner)
			}
		case messages.ResourcesLoaded:
			var next tea.Cmd
			m, next = rootApplyMsg(m, msg)
			if next != nil {
				follow = append(follow, next)
			}
		}
	}
	walk(cmd)
	return m, follow
}

func t12Command(t *testing.T, m tui.Model, name string) (tui.Model, tea.Cmd) {
	t.Helper()
	m, _ = rootApplyMsg(m, rootKeyPress(":"))
	for _, ch := range name {
		m, _ = rootApplyMsg(m, rootKeyPress(string(ch)))
	}
	m, cmd := rootApplyMsg(m, rootSpecialKey(tea.KeyEnter))
	if cmd == nil {
		t.Fatalf(":%s returned no command", name)
	}
	nav, ok := cmd().(messages.Navigate)
	if !ok {
		t.Fatalf(":%s did not navigate", name)
	}
	return rootApplyMsg(m, nav)
}

// A whole-type sweep is the same work as a whole-type sweep already running
// over the same rows: a list reopened while its first sweep runs does not
// ask AWS about those rows again, whatever sweeps were dispatched in
// between. A load-more page's sweep is work of its own and runs. Each row is
// asked once.
func TestT12_ReopenWhileTheWholeSweepRunsAsksEachRowOnce(t *testing.T) {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	resource.SetPaginatedForTest("lambda", func(_ context.Context, _ any, token string) (resource.FetchResult, error) {
		if token == "" {
			return resource.FetchResult{Resources: t12FunctionRows(1, 50), Pagination: &resource.PaginationMeta{IsTruncated: true, NextToken: "page-2", PageSize: 50, TotalHint: -1}}, nil
		}
		return resource.FetchResult{Resources: t12FunctionRows(51, 80), Pagination: &resource.PaginationMeta{PageSize: 30, TotalHint: 80}}, nil
	})
	t.Cleanup(func() { resource.CleanupPaginatedForTest("lambda") })
	ledger := &t12Ledger{asked: map[string]int{}, started: make(chan struct{}), release: make(chan struct{})}
	awsclient.SetWave2EnricherForTest(t, "lambda", awsclient.IssueEnricher{Signals: awsclient.CannedSignalsForTest(ledger.enrich, awsclient.CodeLambdaNoDLQ)})

	var wg sync.WaitGroup
	released := false
	t.Cleanup(func() {
		if !released {
			close(ledger.release)
		}
		wg.Wait()
	})

	const profile, region = "example-readonly", "us-east-1"
	m := newBlessedModel(t, profile, region,
		tui.WithClients(&awsclient.ServiceClients{}),
		tui.WithNoCache(true),
		tui.WithProfileForTest(profile),
		tui.WithRegionForTest(region))
	m, _ = rootApplyMsg(m, tea.WindowSizeMsg{Width: 160, Height: 100})
	ready := m.Init()()
	if _, ok := ready.(messages.ClientsReady); !ok {
		t.Fatalf("Init produced %T, want messages.ClientsReady", ready)
	}
	m, _ = rootApplyMsg(m, ready)

	m, fetch := t12Command(t, m, "lambda")
	m, follow := t12Deliver(t, m, fetch)
	t12Background(follow, &wg)
	select {
	case <-ledger.started:
	case <-time.After(10 * time.Second):
		t.Fatal("opening the lambda list started no Wave 2 sweep")
	}

	m, more := rootApplyMsg(m, rootKeyPress("m"))
	if more == nil {
		t.Fatal("load more returned no command")
	}
	m, fetchMore := rootApplyMsg(m, more())
	m, follow = t12Deliver(t, m, fetchMore)
	var pageWG sync.WaitGroup
	t12Background(follow, &pageWG)
	pageWG.Wait()

	_, fetch = t12Command(t, m, "lambda")
	_, follow = t12Deliver(t, m, fetch)
	var reopenWG sync.WaitGroup
	t12Background(follow, &reopenWG)
	reopenWG.Wait()

	close(ledger.release)
	released = true
	wg.Wait()

	asked, calls := ledger.snapshot()
	for _, r := range t12FunctionRows(1, 80) {
		if n := asked[r.ID]; n != 1 {
			t.Errorf("%s was asked about %d times across %d sweeps, want once", r.ID, n, calls)
		}
	}
}
