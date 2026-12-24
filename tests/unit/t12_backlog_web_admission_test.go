// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/web"
)

// t12WebLedger counts, once armed, the sweeps the enricher serves and the
// rows each asks about; the first armed sweep waits on release.
type t12WebLedger struct {
	mu      sync.Mutex
	armed   bool
	sweeps  int
	asked   map[string]int
	started chan struct{}
	release chan struct{}
}

func (l *t12WebLedger) enrich(_ context.Context, _ *awsclient.ServiceClients, rows []resource.Resource, _ resource.ResourceCache) (awsclient.IssueEnricherResult, error) {
	l.mu.Lock()
	block := false
	if l.armed {
		l.sweeps++
		block = l.sweeps == 1
		for _, r := range rows {
			l.asked[r.ID]++
		}
	}
	l.mu.Unlock()
	if block {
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

func t12WebFunctionRows(from, to int) []resource.Resource {
	var rows []resource.Resource
	for i := from; i <= to; i++ {
		name := fmt.Sprintf("acme-worker-%02d", i)
		rows = append(rows, resource.Resource{ID: name, Name: name, Type: "lambda", Fields: map[string]string{
			"function_name": name,
			"arn":           "arn:aws:lambda:us-east-1:123456789012:function:" + name,
		}})
	}
	return rows
}

func t12WebSweep(rows []string) runtime.TaskRequest {
	return runtime.TaskRequest{
		Key:     runtime.TaskKey{Kind: runtime.TaskKindProbeEnrich, Scope: "lambda"},
		Payload: runtime.ProbeEnrichPayload{Rows: rows},
	}
}

// On the web host, a page's sweep dispatched while the type's whole sweep
// runs is admitted, and a second whole sweep over the same rows is not: the
// executor admits a sweep by its work, and the host's dedup by task key
// leaves every sweep to it.
func TestT12Backlog_WebHostAdmitsSweepsByWork(t *testing.T) {
	resource.SetPaginatedForTest("lambda", func(_ context.Context, _ any, token string) (resource.FetchResult, error) {
		if token == "" {
			return resource.FetchResult{Resources: t12WebFunctionRows(1, 50), Pagination: &resource.PaginationMeta{IsTruncated: true, NextToken: "page-2", PageSize: 50, TotalHint: -1}}, nil
		}
		return resource.FetchResult{Resources: t12WebFunctionRows(51, 80), Pagination: &resource.PaginationMeta{PageSize: 30, TotalHint: 80}}, nil
	})
	t.Cleanup(func() { resource.CleanupPaginatedForTest("lambda") })
	ledger := &t12WebLedger{asked: map[string]int{}, started: make(chan struct{}), release: make(chan struct{})}
	awsclient.SetWave2EnricherForTest(t, "lambda", awsclient.IssueEnricher{Signals: awsclient.CannedSignalsForTest(ledger.enrich, awsclient.CodeLambdaNoDLQ)})

	apply, drain, wait := web.ActionHostForTest(t)
	apply(app.Action{Kind: app.ActionCommand, Arg: "lambda"})
	wait()
	apply(app.Action{Kind: app.ActionLoadMore})
	wait()
	ledger.mu.Lock()
	ledger.armed = true
	ledger.mu.Unlock()
	released := false
	t.Cleanup(func() {
		if !released {
			close(ledger.release)
		}
	})

	var page []string
	for _, r := range t12WebFunctionRows(51, 80) {
		page = append(page, r.ID)
	}
	drain([]runtime.TaskRequest{t12WebSweep(nil)})
	select {
	case <-ledger.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the whole sweep did not start")
	}
	// One batch runs in order: once the page's sweep has asked, the second
	// whole sweep has already been refused, or admitted, beside the first.
	drain([]runtime.TaskRequest{t12WebSweep(nil), t12WebSweep(page)})
	deadline := time.Now().Add(10 * time.Second)
	for {
		ledger.mu.Lock()
		paged := ledger.asked["acme-worker-80"]
		ledger.mu.Unlock()
		if paged >= 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(ledger.release)
	released = true
	wait()

	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	if ledger.sweeps != 2 {
		t.Errorf("the enricher served %d sweeps, want 2: the whole sweep and the page's", ledger.sweeps)
	}
	for _, r := range t12WebFunctionRows(1, 80) {
		want := 1
		if r.ID >= "acme-worker-51" {
			want = 2
		}
		if n := ledger.asked[r.ID]; n != want {
			t.Errorf("%s was asked about %d times, want %d", r.ID, n, want)
		}
	}
}

// Two page sweeps of one type share a task key. Whichever order they reach
// the web host in, both run: the host leaves every sweep to the executor.
// The later page's sweep arrives first here.
func TestT12Backlog_WebHostRunsPageSweepsInAnyOrder(t *testing.T) {
	resource.SetPaginatedForTest("lambda", func(_ context.Context, _ any, token string) (resource.FetchResult, error) {
		switch token {
		case "":
			return resource.FetchResult{Resources: t12WebFunctionRows(1, 50), Pagination: &resource.PaginationMeta{IsTruncated: true, NextToken: "page-2", PageSize: 50, TotalHint: -1}}, nil
		case "page-2":
			return resource.FetchResult{Resources: t12WebFunctionRows(51, 80), Pagination: &resource.PaginationMeta{IsTruncated: true, NextToken: "page-3", PageSize: 30, TotalHint: -1}}, nil
		}
		return resource.FetchResult{Resources: t12WebFunctionRows(81, 99), Pagination: &resource.PaginationMeta{PageSize: 19, TotalHint: 99}}, nil
	})
	t.Cleanup(func() { resource.CleanupPaginatedForTest("lambda") })
	ledger := &t12WebLedger{asked: map[string]int{}, started: make(chan struct{}), release: make(chan struct{})}
	awsclient.SetWave2EnricherForTest(t, "lambda", awsclient.IssueEnricher{Signals: awsclient.CannedSignalsForTest(ledger.enrich, awsclient.CodeLambdaNoDLQ)})

	apply, drain, wait := web.ActionHostForTest(t)
	apply(app.Action{Kind: app.ActionCommand, Arg: "lambda"})
	wait()
	apply(app.Action{Kind: app.ActionLoadMore})
	wait()
	apply(app.Action{Kind: app.ActionLoadMore})
	wait()
	ledger.mu.Lock()
	ledger.armed = true
	ledger.mu.Unlock()
	released := false
	t.Cleanup(func() {
		if !released {
			close(ledger.release)
		}
	})

	ids := func(from, to int) []string {
		var out []string
		for _, r := range t12WebFunctionRows(from, to) {
			out = append(out, r.ID)
		}
		return out
	}
	later, earlier := t12WebSweep(ids(81, 99)), t12WebSweep(ids(51, 80))
	drain([]runtime.TaskRequest{later})
	select {
	case <-ledger.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the later page's sweep did not start")
	}
	drain([]runtime.TaskRequest{earlier})
	deadline := time.Now().Add(5 * time.Second)
	for {
		ledger.mu.Lock()
		asked := ledger.asked["acme-worker-51"]
		ledger.mu.Unlock()
		if asked > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(ledger.release)
	released = true
	wait()

	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	for _, r := range t12WebFunctionRows(51, 99) {
		if n := ledger.asked[r.ID]; n != 1 {
			t.Errorf("%s was asked about %d times, want once", r.ID, n)
		}
	}
}
