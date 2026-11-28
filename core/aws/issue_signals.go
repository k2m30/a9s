// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// signal is a Signal[T] with its answer type erased, so one type can declare
// reads that answer in different shapes.
type signal interface {
	declared() (name string, codes []domain.FindingCode, fields []string)
	// start filters the pass's rows and applies the cap. An Account signal
	// runs whole here and returns no read; any other returns the read for one
	// row and the rows to read.
	start(ctx context.Context, p *signalPass) (signalRead, map[string]bool)
}

// signalRead is one pass's read of one per-row or keyed signal: read makes
// one row's read and returns what settles it; finish records the failures
// once the rows are done.
type signalRead interface {
	read(ctx context.Context, r resource.Resource) func()
	finish()
}

func (s *Signal[T]) declared() (string, []domain.FindingCode, []string) {
	return s.Name, s.Codes, s.Fields
}

// Run is the one way the runtime runs an enricher. onDemand is the detail
// open's check of rows[0], which runs only the signals rowMarks holds at the
// cap (every signal when rowMarks is nil); a sweep passes false and nil.
func (e IssueEnricher) Run(ctx context.Context, clients *ServiceClients, rows []resource.Resource, cache resource.ResourceCache, onDemand bool, rowMarks map[string]string) (IssueEnricherResult, error) {
	switch {
	case len(e.Signals) == 0:
		return legacyRun(ctx, e.Fn, clients, rows, cache)
	case onDemand && len(rows) == 1:
		return runSignalsOnDemand(ctx, clients, e.Signals, rows[0], cache, rowMarks)
	}
	return runSignals(ctx, clients, rows, cache, e.Signals...)
}

// ProjectMarks is the one mark TruncatedIDs holds for a row with these
// per-signal marks (projectMarks), for a caller that changes the marks after
// the run.
func (e IssueEnricher) ProjectMarks(marks map[string]string) string {
	return projectMarks(e.Signals, marks)
}

// legacyRun is the adapter for a type whose Wave 2 pass is one Fn: its
// result carries one mark per row and no per-signal answer, and the fold
// reads those marks alone. It is the runtime's one caller of an enricher's Fn.
func legacyRun(ctx context.Context, fn IssueEnricherFunc, clients *ServiceClients, rows []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return fn(ctx, clients, rows, cache)
}

// signalFields is the IssueEnricherFieldKeys of a type that declares signals.
func signalFields(signals ...signal) []string {
	var keys []string
	for _, s := range signals {
		_, _, fields := s.declared()
		keys = append(keys, fields...)
	}
	return keys
}

// signalPass is one run's shared state, written under mu: the result, the
// per-(row, signal) marks and the errors the run returns. fieldsOf is every
// signal's declared fields; carried is, for the on-demand check, the marks
// of the signals it does not run.
type signalPass struct {
	SignalPass
	mu       sync.Mutex
	result   IssueEnricherResult
	marks    map[string]map[string]string
	errs     []error
	fieldsOf map[string][]string
	carried  map[string]string
}

// A row listed without an ID is answered under its name, the one other
// identity a row carries.
func newSignalPass(clients *ServiceClients, cache resource.ResourceCache, rows []resource.Resource, onDemand bool, signals []signal) *signalPass {
	rows = slices.Clone(rows)
	for i := range rows {
		rows[i].ID = cmp.Or(rows[i].ID, rows[i].Name)
	}
	fieldsOf := make(map[string][]string, len(signals))
	for _, s := range signals {
		name, _, fields := s.declared()
		fieldsOf[name] = fields
	}
	return &signalPass{
		fieldsOf:   fieldsOf,
		SignalPass: SignalPass{Clients: clients, Cache: cache, Rows: rows, OnDemand: onDemand},
		result: IssueEnricherResult{
			Findings:         make(map[string][]domain.Finding),
			AttentionDetails: make(map[string]map[domain.FindingCode]domain.AttentionDetail),
			TruncatedIDs:     make(map[string]string),
			FieldUpdates:     make(map[string]map[string]string),
		},
		marks: make(map[string]map[string]string),
	}
}

func runSignals(ctx context.Context, clients *ServiceClients, rows []resource.Resource, cache resource.ResourceCache, signals ...signal) (IssueEnricherResult, error) {
	p := newSignalPass(clients, cache, rows, false, signals)
	p.runAll(ctx, signals)
	for id, marks := range p.marks {
		markUninspected(&p.result, id, projectMarks(signals, marks))
		p.result.Answered = setAnswered(p.result.Answered, id, answeredCodes(signals, marks))
	}
	if len(p.marks) > 0 {
		p.result.Marks = p.marks
	}
	return p.result, errors.Join(p.errs...)
}

// runSignalsOnDemand runs, for row alone, the signals marks holds at the cap.
// Every other signal keeps the mark and the codes it had: the row's marks come
// back merged, and Answered names only what this run answered, so the fold
// leaves the rest of the row as the sweep left it.
func runSignalsOnDemand(ctx context.Context, clients *ServiceClients, signals []signal, row resource.Resource, cache resource.ResourceCache, marks map[string]string) (IssueEnricherResult, error) {
	var capped []signal
	for _, s := range signals {
		name, _, _ := s.declared()
		if cause, ok := marks[name]; marks == nil || ok && cause == CheckCap {
			capped = append(capped, s)
		}
	}
	p := newSignalPass(clients, cache, []resource.Resource{row}, true, signals)
	merged := maps.Clone(marks)
	if merged == nil {
		merged = make(map[string]string)
	}
	for _, s := range capped {
		name, _, _ := s.declared()
		delete(merged, name)
	}
	p.carried = maps.Clone(merged)
	p.runAll(ctx, capped)

	id := p.Rows[0].ID
	maps.Copy(merged, p.marks[id])
	markUnreached(&p.result, id)
	p.result.Answered = setAnswered(p.result.Answered, id, answeredCodes(capped, p.marks[id]))
	if len(merged) > 0 {
		markUninspected(&p.result, id, projectMarks(signals, merged))
		p.result.Marks = map[string]map[string]string{id: merged}
	}
	return p.result, errors.Join(p.errs...)
}

// runAll runs every Account signal over the pass, then the per-row and keyed
// ones in one loop over the rows: a row's reads all run, in declaration
// order, on that row's own goroutine, so no row waits on another's round
// trip. Its verdicts are judged after them, the signals that write fields
// first: a field is a fact the other verdicts read (a function's lifecycle
// state, read once, gates the verdicts on its policy and its dead-letter
// queue), and every judge reads the row through judgedRow.
func (p *signalPass) runAll(ctx context.Context, signals []signal) {
	type started struct {
		name   string
		read   signalRead
		rows   map[string]bool
		writes bool
	}
	var reads []started
	for _, s := range signals {
		read, rows := s.start(ctx, p)
		if read != nil {
			name, _, fields := s.declared()
			reads = append(reads, started{name, read, rows, len(fields) > 0})
		}
	}
	judgeOrder := slices.Clone(reads)
	slices.SortStableFunc(judgeOrder, func(a, b started) int {
		switch {
		case a.writes == b.writes:
			return 0
		case a.writes:
			return -1
		}
		return 1
	})
	if len(reads) == 0 {
		return
	}
	var rows []resource.Resource
	for _, r := range p.Rows {
		if slices.ContainsFunc(reads, func(st started) bool { return st.rows[r.ID] }) {
			rows = append(rows, r)
		}
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	loopErr := forEachRowLeaving(ctx, ids, EnrichmentParallelism, func(i int) {
		r := rows[i]
		settles := make(map[string]func(), len(reads))
		for _, st := range reads {
			if st.rows[r.ID] {
				settles[st.name] = st.read.read(ctx, r)
			}
		}
		for _, st := range judgeOrder {
			if settle, ok := settles[st.name]; ok {
				settle()
			}
		}
	}, func(id string) {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, st := range reads {
			if st.rows[id] {
				p.markLocked(st.name, id, CheckDeadline)
			}
		}
	})
	p.errs = append(p.errs, loopErr)
	for _, st := range reads {
		st.read.finish()
	}
}

// setAnswered records codes for id, keeping the entry present when codes is
// empty: presence is what tells the fold the row is answered in part.
func setAnswered(answered map[string][]domain.FindingCode, id string, codes []domain.FindingCode) map[string][]domain.FindingCode {
	if answered == nil {
		answered = make(map[string][]domain.FindingCode)
	}
	if codes == nil {
		codes = []domain.FindingCode{}
	}
	answered[id] = codes
	return answered
}

func answeredCodes(signals []signal, marks map[string]string) []domain.FindingCode {
	var codes []domain.FindingCode
	for _, s := range signals {
		name, own, _ := s.declared()
		if _, marked := marks[name]; !marked {
			codes = append(codes, own...)
		}
	}
	return codes
}

// projectMarks is TruncatedIDs' one mark for a row: every distinct cause of
// its marked signals, in declaration order, the way markUninspected ranks
// them: an incomplete sibling list names no call, so it is named only when no
// other cause is.
func projectMarks(signals []signal, marks map[string]string) string {
	var causes, lists []string
	for _, s := range signals {
		name, _, _ := s.declared()
		cause, ok := marks[name]
		switch {
		case !ok || cause == "" || slices.Contains(causes, cause) || slices.Contains(lists, cause):
		case isListIncomplete(cause):
			lists = append(lists, cause)
		default:
			causes = append(causes, cause)
		}
	}
	if len(causes) == 0 {
		causes = lists
	}
	return strings.Join(causes, ", ")
}

// judgedRow is r as a judge of this pass reads it: the fields this pass
// wrote, blanks included, over the listed ones, and without the fields of a
// signal that could not answer the row in this pass or holds a mark it does
// not rerun, whose value is unknown.
func (p *signalPass) judgedRow(r resource.Resource) resource.Resource {
	p.mu.Lock()
	defer p.mu.Unlock()
	fields := maps.Clone(r.Fields)
	if fields == nil {
		fields = make(map[string]string)
	}
	maps.Copy(fields, p.result.FieldUpdates[r.ID])
	for _, marks := range []map[string]string{p.marks[r.ID], p.carried} {
		for name := range marks {
			for _, k := range p.fieldsOf[name] {
				delete(fields, k)
			}
		}
	}
	r.Fields = fields
	return r
}

// leafErrors flattens err through every join, so each wrapped call keeps its
// own cause.
func leafErrors(err error) []error {
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return []error{err}
	}
	var leaves []error
	for _, e := range joined.Unwrap() {
		leaves = append(leaves, leafErrors(e)...)
	}
	return leaves
}

// signalFault is a read or a judge that panicked: a fault in a9s, not in the
// account. The row is marked with it and it is recorded as a failure, so the
// operator is told.
type signalFault struct {
	signal string
	value  any
}

func (f signalFault) Error() string { return fmt.Sprintf("a9s fault in %s: %v", f.signal, f.value) }

// faultsPanic makes guarded panic again instead of recording the fault: set
// in a test binary, so a declaration slip fails the test that meets it.
var faultsPanic = testing.Testing() //nolint:gochecknoglobals // set once from the binary kind; a test of the recovery clears it

func guarded[T any](name string, fn func() (T, error)) (answer T, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			if faultsPanic {
				panic(rec)
			}
			err = signalFault{signal: name, value: rec}
		}
	}()
	return fn()
}

// unread marks (id, sig) with every cause err carries — a judge can return
// several reads' errors joined — and returns the failures among them.
func (p *signalPass) unread(sig, id string, err error) []Failure {
	var causes []string
	var failures []Failure
	for _, e := range leafErrors(err) {
		cause, failure, failed := skipCause(id, e)
		if cause != "" && !slices.Contains(causes, cause) {
			causes = append(causes, cause)
		}
		if failed {
			failures = append(failures, failure)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.markLocked(sig, id, strings.Join(causes, ", "))
	return failures
}

func (p *signalPass) markLocked(sig, id, cause string) {
	if p.marks[id] == nil {
		p.marks[id] = make(map[string]string, 1)
	}
	p.marks[id][sig] = cause
}

// settle lands one row's answer for s: the judge's verdict on the row as
// judgedRow shows it, checked against the declaration, then every declared
// field it left unset written empty. An error from the read or the judge
// marks the row; record says whether the read's failures are this row's to
// report, which for a shared read is only the row that made it. A judge's
// own failures are always the row's.
func (s *Signal[T]) settle(p *signalPass, r resource.Resource, answer T, readErr error, record bool, failures *[]Failure) {
	err := readErr
	if err == nil {
		out := newRowResult()
		_, err = guarded(s.Name, func() (struct{}, error) {
			judgeErr := s.Judge(&out, p.judgedRow(r), answer)
			s.check(out)
			return struct{}{}, judgeErr
		})
		if _, fault := errors.AsType[signalFault](err); !fault {
			// A shared judging helper (a policy reading's unknown own
			// account) marks the row itself; the mark is this signal's.
			if cause, marked := out.TruncatedIDs[r.ID]; marked {
				err = errors.Join(err, notInspected(cause))
			}
			out.TruncatedIDs, out.Unreached = map[string]string{}, nil
			var none []Failure
			mergeRowResult(&p.mu, &p.result, &none, out, nil)
		}
		if err == nil {
			s.blank(p, r.ID)
			return
		}
	}
	got := p.unread(s.Name, r.ID, err)
	if record || readErr == nil {
		p.mu.Lock()
		*failures = append(*failures, got...)
		p.mu.Unlock()
	}
}

// blank writes every field of s that the row's answer left unset as empty, so
// a value an earlier answer wrote does not outlive this one.
func (s *Signal[T]) blank(p *signalPass, id string) {
	if len(s.Fields) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	fields := p.result.FieldUpdates[id]
	if fields == nil {
		fields = make(map[string]string, len(s.Fields))
		p.result.FieldUpdates[id] = fields
	}
	for _, k := range s.Fields {
		if _, ok := fields[k]; !ok {
			fields[k] = ""
		}
	}
}

// check panics on a verdict that raises a code or writes a field its signal
// does not declare: the fold replaces a signal's codes by its answer, so a
// code raised under the wrong signal would be cleared by a read that never
// judged it.
func (s *Signal[T]) check(out IssueEnricherResult) {
	for id, fs := range out.Findings {
		for _, f := range fs {
			if !slices.Contains(s.Codes, f.Code) {
				panic(fmt.Sprintf("signal %q raised %s on %s, which it does not declare", s.Name, f.Code, id))
			}
		}
	}
	for id, fields := range out.FieldUpdates {
		for k := range fields {
			if !slices.Contains(s.Fields, k) {
				panic(fmt.Sprintf("signal %q wrote field %s on %s, which it does not declare", s.Name, k, id))
			}
		}
	}
}

func (s *Signal[T]) start(ctx context.Context, p *signalPass) (signalRead, map[string]bool) {
	var eligible []resource.Resource
	for _, r := range p.Rows {
		switch {
		case r.ID == "":
		case s.Applies != nil && !s.Applies(p.judgedRow(r)):
			s.blank(p, r.ID)
		default:
			eligible = append(eligible, r)
		}
	}
	if len(eligible) == 0 {
		return nil, nil
	}
	if s.Account != nil {
		s.runAccount(ctx, p, eligible)
		return nil, nil
	}
	if !p.OnDemand && len(eligible) > EnrichmentCap {
		p.mu.Lock()
		for _, r := range eligible[EnrichmentCap:] {
			p.markLocked(s.Name, r.ID, CheckCap)
		}
		p.mu.Unlock()
		eligible = eligible[:EnrichmentCap]
	}
	run := &signalRun[T]{s: s, p: p, attempted: len(eligible)}
	rows := make(map[string]bool, len(eligible))
	for _, r := range eligible {
		rows[r.ID] = true
	}
	if s.Key != nil {
		run.keys = make(map[string]*sharedRead[T])
		for _, r := range eligible {
			if run.keys[s.Key(r)] == nil {
				run.keys[s.Key(r)] = &sharedRead[T]{}
			}
		}
		run.attempted = len(run.keys)
	}
	return run, rows
}

// runAccount makes the one read and settles every eligible row from it. The
// read's error is returned once, as the read returned it; a judge's failures
// are each row's own.
func (s *Signal[T]) runAccount(ctx context.Context, p *signalPass, eligible []resource.Resource) {
	var zero T
	var failures, none []Failure
	pass := p.SignalPass
	pass.Rows = eligible
	answers, err := guarded(s.Name, func() (map[string]T, error) { return s.Account(ctx, pass) })
	for _, r := range eligible {
		if a, ok := answers[r.ID]; ok {
			s.settle(p, r, a, nil, true, &failures)
			continue
		}
		s.settle(p, r, zero, err, false, &none)
	}
	if err != nil {
		if _, _, failed := skipCause("", err); failed {
			p.errs = append(p.errs, err)
		}
	}
	p.errs = append(p.errs, AggregateFailures(s.Name, failures, len(eligible)))
}

// sharedRead is one key's read, made once for every row that names the key;
// reported is set once the first of them has recorded its failure.
type sharedRead[T any] struct {
	once     sync.Once
	answer   T
	err      error
	reported bool
}

type signalRun[T any] struct {
	s         *Signal[T]
	p         *signalPass
	keys      map[string]*sharedRead[T]
	attempted int
	failures  []Failure
}

func (run *signalRun[T]) read(ctx context.Context, r resource.Resource) func() {
	s, p := run.s, run.p
	read := func() (T, error) { return s.Read(ctx, p.SignalPass, r) }
	if run.keys == nil {
		a, err := guarded(s.Name, read)
		return func() { s.settle(p, r, a, err, true, &run.failures) }
	}
	k := run.keys[s.Key(r)]
	k.once.Do(func() { k.answer, k.err = guarded(s.Name, read) })
	p.mu.Lock()
	first := !k.reported
	k.reported = true
	p.mu.Unlock()
	return func() { s.settle(p, r, k.answer, k.err, first, &run.failures) }
}

func (run *signalRun[T]) finish() {
	run.p.errs = append(run.p.errs, AggregateFailures(run.s.Name, run.failures, run.attempted))
}
