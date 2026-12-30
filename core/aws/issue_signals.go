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
	// start returns a per-row or keyed signal's read, or run, which makes an
	// Account read or its Batch calls; runAll calls run in declaration order,
	// or after the per-row reads when afterRows.
	start(ctx context.Context, p *signalPass) (read signalRead, rows map[string]bool, run func())
	afterRows() bool
	proves() bool
	declarationErr() error
}

// signalRead is one pass's read of one per-row or keyed signal: read makes
// one row's read and returns what settles it, and the error when the read
// found the row's resource unreachable; left settles a row whose resource an
// earlier read found unreachable, with that error and no call; finish
// records the failures once the rows are done.
type signalRead interface {
	read(ctx context.Context, r resource.Resource) (settle func(), gone error)
	left(r resource.Resource, gone error) func()
	finish()
}

func (s *Signal[T]) declared() (string, []domain.FindingCode, []string) {
	return s.Name, s.Codes, s.Fields
}

func (s *Signal[T]) afterRows() bool { return s.AfterRows }

func (s *Signal[T]) proves() bool { return s.Proves }

func (s *Signal[T]) declarationErr() error {
	switch {
	case (s.Read == nil) == (s.Account == nil):
		return fmt.Errorf("signal %q sets both or neither of Read and Account", s.Name)
	case s.Batch > 0 && s.Account == nil:
		return fmt.Errorf("signal %q batches without an Account read", s.Name)
	case s.AfterRows && s.Account == nil:
		return fmt.Errorf("signal %q runs after the rows without an Account read", s.Name)
	case s.Proves && (s.Read == nil || s.Key != nil):
		return fmt.Errorf("signal %q proves a row's resource without a read of its own per row", s.Name)
	}
	return nil
}

// Run is the one way the runtime runs an enricher. onDemand is the detail
// open's check of rows[0], which runs only the signals rowMarks holds at the
// cap (every signal when rowMarks is nil); a sweep passes false and nil.
func (e IssueEnricher) Run(ctx context.Context, clients *ServiceClients, rows []resource.Resource, cache resource.ResourceCache, onDemand bool, rowMarks map[string]string) (IssueEnricherResult, error) {
	switch {
	case len(e.Signals) == 0:
		return IssueEnricherResult{}, errNoSignals
	case onDemand && len(rows) == 1:
		return runSignalsOnDemand(ctx, clients, e.Signals, rows[0], cache, rowMarks)
	}
	return runSignals(ctx, clients, rows, cache, e.Signals...)
}

var errNoSignals = A9sFault("a check of this type declares nothing to read")

// OrderFindings orders fs, a row's findings, the one way every surface shows
// them: the row's own findings first, then each Wave 2 finding by the signal
// that raises it, whatever order they were judged or folded in. The list's
// Status cell names the first of a row's most severe findings, and the detail
// lists them in order.
func (e IssueEnricher) OrderFindings(fs []domain.Finding) {
	owner := map[domain.FindingCode]int{}
	for i, s := range e.Signals {
		_, codes, _ := s.declared()
		for _, c := range codes {
			owner[c] = i + 1
		}
	}
	slices.SortStableFunc(fs, func(a, b domain.Finding) int { return cmp.Compare(owner[a.Code], owner[b.Code]) })
}

// ProjectMarks is the one mark TruncatedIDs holds for a row with these
// per-signal marks (projectMarks), for a caller that changes the marks after
// the run.
func (e IssueEnricher) ProjectMarks(marks map[string]string) string {
	return projectMarks(e.Signals, marks)
}

// MarkedCodes is the codes the marked signals of marks own: what a row with
// these per-signal marks was not answered for.
func (e IssueEnricher) MarkedCodes(marks map[string]string) []domain.FindingCode {
	var codes []domain.FindingCode
	for _, s := range e.Signals {
		name, own, _ := s.declared()
		if _, marked := marks[name]; marked {
			codes = append(codes, own...)
		}
	}
	return codes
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
// of the signals it does not run; declined counts, per row and field, the
// signals declaring the field whose Applies dropped the row; left is, per
// row, the cause each codeless signal left it at, which marks nothing.
type signalPass struct {
	SignalPass
	mu       sync.Mutex
	result   IssueEnricherResult
	marks    map[string]map[string]string
	errs     []error
	fieldsOf map[string][]string
	carried  map[string]string
	recorded map[*sharedErr]bool
	declined map[string]map[string]int
	left     map[string]map[string]string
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
		SignalPass: SignalPass{Clients: clients, Cache: cache, Rows: rows, OnDemand: onDemand, all: rows, reads: &passReads{reads: map[string]*passRead{}}},
		result: IssueEnricherResult{
			Findings:         make(map[string][]domain.Finding),
			AttentionDetails: make(map[string]map[domain.FindingCode]domain.AttentionDetail),
			TruncatedIDs:     make(map[string]string),
			FieldUpdates:     make(map[string]map[string]string),
		},
		marks:    make(map[string]map[string]string),
		recorded: make(map[*sharedErr]bool),
		declined: make(map[string]map[string]int),
		left:     make(map[string]map[string]string),
	}
}

func inDeclarationOrder(result *IssueEnricherResult, signals []signal) {
	for _, fs := range result.Findings {
		IssueEnricher{Signals: signals}.OrderFindings(fs)
	}
}

func runSignals(ctx context.Context, clients *ServiceClients, rows []resource.Resource, cache resource.ResourceCache, signals ...signal) (IssueEnricherResult, error) {
	p := newSignalPass(clients, cache, rows, false, signals)
	p.runAll(ctx, signals)
	inDeclarationOrder(&p.result, signals)
	for id, marks := range p.marks {
		markUninspected(&p.result, id, projectMarks(signals, marks))
		p.result.Answered = setAnswered(p.result.Answered, id, answeredCodes(signals, marks))
	}
	if len(p.marks) > 0 {
		p.result.Marks = p.marks
	}
	return p.result, errors.Join(p.errs...)
}

// runSignalsOnDemand runs, for row alone, the signals marks holds at the cap,
// and with them every signal that declares no codes: such a signal never
// marks a row, and the cap that reached the row's checks reached its reads
// too. Every other signal keeps the mark and the codes it had: the row's
// marks come back merged, and Answered names only what this run answered, so
// the fold leaves the rest of the row as the sweep left it.
func runSignalsOnDemand(ctx context.Context, clients *ServiceClients, signals []signal, row resource.Resource, cache resource.ResourceCache, marks map[string]string) (IssueEnricherResult, error) {
	atCap := func(s signal) bool {
		name, codes, _ := s.declared()
		cause, ok := marks[name]
		return len(codes) > 0 && (marks == nil || ok && cause == CheckCap)
	}
	var capped []signal
	if slices.ContainsFunc(signals, atCap) {
		for _, s := range signals {
			if _, codes, _ := s.declared(); atCap(s) || len(codes) == 0 {
				capped = append(capped, s)
			}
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
	inDeclarationOrder(&p.result, signals)

	// A check a9s itself cut short is still owed: at the cap, the next open
	// runs it again, and no sweep reaches the row.
	id := p.Rows[0].ID
	for name, cause := range p.marks[id] {
		if cause == CheckDeadline {
			p.marks[id][name] = CheckCap
		}
	}
	maps.Copy(merged, p.marks[id])
	markUnreached(&p.result, id)
	p.result.Answered = setAnswered(p.result.Answered, id, answeredCodes(capped, p.marks[id]))
	if len(merged) > 0 {
		markUninspected(&p.result, id, projectMarks(signals, merged))
		p.result.Marks = map[string]map[string]string{id: merged}
	}
	return p.result, errors.Join(p.errs...)
}

// startedRead is one per-row or keyed signal of the pass and the rows it is to
// read. rank is its place among the pass's proving reads, or their number for
// a read that proves nothing.
type startedRead struct {
	name     string
	read     signalRead
	rows     map[string]bool
	writes   bool
	codeless bool
	proves   bool
	rank     int
}

// rowSignalRead is one signal's read of one row: the unit EnrichmentParallelism
// counts. proof is the row's proving reads by rank, for the reads that go
// after them; gone is the error of this one when it found the row's resource
// unreachable.
type rowSignalRead struct {
	signal  *startedRead
	row     resource.Resource
	proof   []*sharedWork
	started bool
	settle  func()
	gone    error
}

// runAll runs every Account and Batch signal in declaration order, then the
// per-row and keyed ones, then the AfterRows ones.
func (p *signalPass) runAll(ctx context.Context, signals []signal) {
	var reads []*startedRead
	var after []func()
	proving := 0
	for _, s := range signals {
		read, rows, run := s.start(ctx, p)
		switch {
		case run == nil:
		case s.afterRows():
			after = append(after, run)
		default:
			run()
		}
		if read != nil {
			name, codes, fields := s.declared()
			st := &startedRead{name: name, read: read, rows: rows, writes: len(fields) > 0, codeless: len(codes) == 0, proves: s.proves()}
			if st.proves {
				st.rank = proving
				proving++
			}
			reads = append(reads, st)
		}
	}
	for _, st := range reads {
		if !st.proves {
			st.rank = proving
		}
	}
	if len(reads) > 0 {
		p.settleRows(reads, p.readRows(ctx, reads, proving))
		for _, st := range reads {
			st.read.finish()
		}
	}
	for _, run := range after {
		run()
	}
}

// readRows makes the reads of every row, each on its own, and returns them by
// row. A row's read waits for no other but the row's proving ones: those go
// first, in declaration order, and a read that comes after one starts when
// that has answered, or when it is only waiting for the request quota. A row a
// proving read has reported gone has no more reads made.
func (p *signalPass) readRows(ctx context.Context, reads []*startedRead, proving int) map[string][]*rowSignalRead {
	byRow := make(map[string][]*rowSignalRead, len(p.Rows))
	proofs := make(map[string][]*sharedWork, len(p.Rows))
	var units []*rowSignalRead
	add := func(st *startedRead, r resource.Resource) {
		if !st.rows[r.ID] {
			return
		}
		u := &rowSignalRead{signal: st, row: r, proof: proofs[r.ID]}
		if st.proves {
			proofs[r.ID] = append(slices.Clone(u.proof), newSharedWork())
		}
		units = append(units, u)
		byRow[r.ID] = append(byRow[r.ID], u)
	}
	for _, st := range reads {
		if st.proves {
			for _, r := range p.Rows {
				add(st, r)
			}
		}
	}
	for _, r := range p.Rows {
		for _, st := range reads {
			if !st.proves {
				add(st, r)
			}
		}
	}
	isGone := func(id string) bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return slices.ContainsFunc(byRow[id], func(u *rowSignalRead) bool { return u.gone != nil })
	}
	loopErr := ForEachParallel(ctx, len(units), EnrichmentParallelism, func(ctx context.Context, i int) {
		u := units[i]
		if u.signal.proves {
			own := proofs[u.row.ID][len(u.proof)]
			ctx = own.lead(ctx)
			defer own.finish()
		}
		for _, w := range u.proof {
			w.reached()
		}
		u.started = true
		if isGone(u.row.ID) {
			return
		}
		settle, gone := u.signal.read.read(ctx, u.row)
		p.mu.Lock()
		defer p.mu.Unlock()
		u.settle, u.gone = settle, gone
	})
	p.errs = append(p.errs, loopErr)
	return byRow
}

// settleRows judges every row once all reads are in, the signals that write
// fields first: a field is a fact the other verdicts read (a function's
// lifecycle state, read once, gates the verdicts on its policy and its
// dead-letter queue), and every judge reads the row through judgedRow. A row
// whose resource is gone keeps only the answers of the proving reads before
// the one that said so; every other signal is marked with that cause.
func (p *signalPass) settleRows(reads []*startedRead, byRow map[string][]*rowSignalRead) {
	order := make(map[*startedRead]int, len(reads))
	for i, st := range reads {
		order[st] = i
		if !st.writes {
			order[st] += len(reads)
		}
	}
	for _, r := range p.Rows {
		units := byRow[r.ID]
		delete(byRow, r.ID)
		var goneAt *rowSignalRead
		for _, u := range units {
			if u.gone != nil && goneAt == nil {
				goneAt = u
			}
			if u.gone == nil && !u.started {
				p.mu.Lock()
				p.leaveLocked(u.signal.name, u.signal.codeless, r.ID, CheckDeadline)
				p.mu.Unlock()
			}
		}
		slices.SortStableFunc(units, func(a, b *rowSignalRead) int { return cmp.Compare(order[a.signal], order[b.signal]) })
		for _, u := range units {
			switch {
			case goneAt != nil && u.signal.rank > goneAt.signal.rank:
				u.signal.read.left(r, goneAt.gone)()
			case u.settle != nil:
				u.settle()
			}
		}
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
	var all []string
	for _, s := range signals {
		name, _, _ := s.declared()
		all = addCauses(all, marks[name])
	}
	var causes, lists []string
	for _, cause := range all {
		if isListIncomplete(cause) {
			lists = append(lists, cause)
		} else {
			causes = append(causes, cause)
		}
	}
	if len(causes) == 0 {
		causes = lists
	}
	return joinCauses(causes)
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

const signalFaultPrefix = "a9s fault in "

func (f signalFault) Error() string {
	return fmt.Sprintf("%s%s: %v", signalFaultPrefix, f.signal, f.value)
}

func isSignalFault(cause string) bool { return strings.HasPrefix(cause, signalFaultPrefix) }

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

// rowFailure is one failure a row's read or judge returned, with the shared
// read it came from when it came from one.
type rowFailure struct {
	Failure
	shared *sharedErr
}

// failuresOf is the failures among err's causes — a judge can return several
// reads' errors joined.
func failuresOf(id string, err error) []rowFailure {
	var failures []rowFailure
	for _, e := range leafErrors(err) {
		if _, failure, failed := skipCause(id, e); failed {
			shared, _ := errors.AsType[*sharedErr](e)
			failures = append(failures, rowFailure{failure, shared})
		}
	}
	return failures
}

// unread marks (id, sig) with every cause err carries and returns the
// failures among them.
func (p *signalPass) unread(sig, id string, err error) []rowFailure {
	var causes []string
	for _, e := range leafErrors(err) {
		cause, _, _ := skipCause(id, e)
		causes = addCauses(causes, cause)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.markLocked(sig, id, joinCauses(causes))
	return failuresOf(id, err)
}

// fieldUnknown is what a judge returns when its verdict needs field, which
// judgedRow left out because the signal that writes it did not answer the
// row: the verdict carries that signal's cause (writerCause), so the
// on-demand check that reruns the writer at the cap reruns the verdict with
// it.
func fieldUnknown(field string) error { return unknownFieldErr(field) }

type unknownFieldErr string

func (e unknownFieldErr) Error() string { return "field " + string(e) + " unknown" }

// writerCause replaces each fieldUnknown in err with the cause the signal
// declaring that field left row id at: its mark in this pass, the mark the
// on-demand check carried in, or the bound a codeless writer stopped at. A
// field no signal left unanswered is a judge's slip, so it is the judging
// signal's fault, never a mark with no cause.
func (p *signalPass) writerCause(sig, id string, err error) error {
	if _, ok := errors.AsType[unknownFieldErr](err); !ok {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []error
	for _, e := range leafErrors(err) {
		field, ok := errors.AsType[unknownFieldErr](e)
		if !ok {
			out = append(out, e)
			continue
		}
		cause := ""
		for _, marks := range []map[string]string{p.marks[id], p.carried, p.left[id]} {
			for name, c := range marks {
				if cause == "" && slices.Contains(p.fieldsOf[name], string(field)) {
					cause = c
				}
			}
		}
		if cause == "" {
			if faultsPanic {
				panic(fmt.Sprintf("signal %q judged field %s of %s unknown, and no signal left it unanswered", sig, field, id))
			}
			out = append(out, signalFault{signal: sig, value: e.Error()})
			continue
		}
		out = append(out, notInspected(cause))
	}
	return errors.Join(out...)
}

// firstRecordLocked reports whether err is to be recorded: a shared read's
// error is recorded by the first row or signal that records it.
func (p *signalPass) firstRecordLocked(err error) bool {
	shared, ok := errors.AsType[*sharedErr](err)
	if !ok {
		return true
	}
	if p.recorded[shared] {
		return false
	}
	p.recorded[shared] = true
	return true
}

// recordLocked adds err's failing causes to the pass's errors, each shared
// read's once.
func (p *signalPass) recordLocked(err error) {
	for _, e := range leafErrors(err) {
		if _, _, failed := skipCause("", e); failed && p.firstRecordLocked(e) {
			p.errs = append(p.errs, e)
		}
	}
}

// leaveLocked is the one rule for a row a signal could not answer for a
// reason of a9s's own — the cap, the deadline, a call the deadline cut: a
// signal that declares no codes leaves the row unreached, keeping the value
// an earlier answer wrote; any other marks it with cause.
func (p *signalPass) leaveLocked(sig string, codeless bool, id, cause string) {
	if codeless {
		markUnreached(&p.result, id)
		if p.left[id] == nil {
			p.left[id] = make(map[string]string, 1)
		}
		p.left[id][sig] = cause
		return
	}
	p.markLocked(sig, id, cause)
}

// refused leaves out the deadline: a call it cut refused nothing.
func refused(err error) bool {
	for _, e := range leafErrors(err) {
		if _, _, failed := skipCause("", e); failed && checkOf(e) != CheckDeadline {
			return true
		}
	}
	return false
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
			return struct{}{}, p.writerCause(s.Name, r.ID, judgeErr)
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
	var got []rowFailure
	switch {
	case len(s.Codes) == 0 && !refused(err):
		p.mu.Lock()
		p.leaveLocked(s.Name, true, r.ID, CheckDeadline)
		p.mu.Unlock()
		return
	case len(s.Codes) == 0:
		s.blank(p, r.ID)
		got = failuresOf(r.ID, err)
	default:
		got = p.unread(s.Name, r.ID, err)
	}
	if record || readErr == nil {
		p.mu.Lock()
		for _, f := range got {
			if f.shared == nil || p.firstRecordLocked(f.shared) {
				*failures = append(*failures, f.Failure)
			}
		}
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

// blankUnshared is blank for a row the signal does not apply to, for each
// field every signal declaring it dropped the row: a row two signals split
// between them is answered by the one that applies, and a signal this pass
// does not run keeps its field as it was.
func (s *Signal[T]) blankUnshared(p *signalPass, id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.declined[id] == nil {
		p.declined[id] = map[string]int{}
	}
	for _, k := range s.Fields {
		p.declined[id][k]++
		owners := 0
		for _, fields := range p.fieldsOf {
			if slices.Contains(fields, k) {
				owners++
			}
		}
		if p.declined[id][k] < owners {
			continue
		}
		if p.result.FieldUpdates[id] == nil {
			p.result.FieldUpdates[id] = map[string]string{}
		}
		if _, ok := p.result.FieldUpdates[id][k]; !ok {
			p.result.FieldUpdates[id][k] = ""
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

func (s *Signal[T]) start(ctx context.Context, p *signalPass) (signalRead, map[string]bool, func()) {
	var eligible []resource.Resource
	for _, r := range p.Rows {
		switch {
		case r.ID == "":
		case s.Applies != nil && !s.Applies(p.SignalPass, p.judgedRow(r)):
			s.blankUnshared(p, r.ID)
		default:
			eligible = append(eligible, r)
		}
	}
	if len(eligible) == 0 {
		return nil, nil, nil
	}
	if s.Account != nil && s.Batch == 0 {
		return nil, nil, func() { s.runAccount(ctx, p, eligible) }
	}
	if !p.OnDemand {
		eligible = s.capped(p, eligible)
	}
	if s.Batch > 0 {
		return nil, nil, func() { s.runBatches(ctx, p, eligible) }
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
				run.keys[s.Key(r)] = &sharedRead[T]{sharedWork: newSharedWork()}
			}
		}
		run.attempted = len(run.keys)
	}
	return run, rows, nil
}

// capped counts only the rows that cost a call: a Free row is answered from
// what the pass already holds, and a keyed row whose key a kept row already
// reads is answered by that read.
func (s *Signal[T]) capped(p *signalPass, eligible []resource.Resource) []resource.Resource {
	free := make([]bool, len(eligible))
	for i, r := range eligible {
		free[i] = s.Free != nil && s.Free(p.SignalPass, r)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var kept []resource.Resource
	keys := map[string]bool{}
	counted := 0
	for i, r := range eligible {
		shared := s.Key != nil && s.Batch == 0 && keys[s.Key(r)]
		switch {
		case free[i] || shared:
		case counted < EnrichmentCap:
			counted++
			if s.Key != nil {
				keys[s.Key(r)] = true
			}
		default:
			p.leaveLocked(s.Name, len(s.Codes) == 0, r.ID, CheckCap)
			continue
		}
		kept = append(kept, r)
	}
	return kept
}

// runBatches makes one Account call per Batch rows of each Key, in parallel.
// A row a call failed for is marked and recorded on its own, as the request
// named it; a call the deadline never started marks its rows.
func (s *Signal[T]) runBatches(ctx context.Context, p *signalPass, eligible []resource.Resource) {
	var chunks [][]resource.Resource
	byKey := map[string][]resource.Resource{}
	var keys []string
	for _, r := range eligible {
		k := ""
		if s.Key != nil {
			k = s.Key(r)
		}
		if _, seen := byKey[k]; !seen {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], r)
	}
	for _, k := range keys {
		chunks = append(chunks, slices.Collect(slices.Chunk(byKey[k], s.Batch))...)
	}
	var failures []Failure
	loopErr := forEachLeaving(ctx, len(chunks), EnrichmentParallelism, func(ctx context.Context, i int) {
		var zero T
		pass := p.SignalPass
		pass.Rows = chunks[i]
		answers, err := guarded(s.Name, func() (map[string]T, error) { return s.Account(ctx, pass) })
		unanswered := false
		for _, r := range chunks[i] {
			if a, ok := answers[r.ID]; ok {
				s.settle(p, r, a, nil, true, &failures)
				continue
			}
			unanswered = true
			s.settle(p, r, zero, err, true, &failures)
		}
		// An error beside an answer for every row is a read the answers
		// already account for; it is reported once.
		if err != nil && !unanswered {
			p.mu.Lock()
			p.recordLocked(err)
			p.mu.Unlock()
		}
	}, func(i int) {
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, r := range chunks[i] {
			p.leaveLocked(s.Name, len(s.Codes) == 0, r.ID, CheckDeadline)
		}
	})
	p.errs = append(p.errs, loopErr, AggregateFailures(s.Name, failures, len(eligible)))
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
		p.mu.Lock()
		p.recordLocked(err)
		p.mu.Unlock()
	}
	p.errs = append(p.errs, AggregateFailures(s.Name, failures, len(eligible)))
}

// sharedRead is one key's read, made once for every row that names the key;
// the first of them makes it and records its failure.
type sharedRead[T any] struct {
	*sharedWork
	begun  bool
	answer T
	err    error
}

type signalRun[T any] struct {
	s         *Signal[T]
	p         *signalPass
	keys      map[string]*sharedRead[T]
	attempted int
	failures  []Failure
}

// read reports the row's resource unreachable only for a per-row read: a
// keyed read answers for every row of its key, not for one resource.
func (run *signalRun[T]) read(ctx context.Context, r resource.Resource) (func(), error) {
	s, p := run.s, run.p
	read := func(ctx context.Context) (T, error) {
		return guarded(s.Name, func() (T, error) {
			a, err := s.Read(ctx, p.SignalPass, r)
			if _, gone := errors.AsType[unreachableErr](err); gone && !s.Proves {
				panic(fmt.Sprintf("signal %q reported %s gone, which it does not declare", s.Name, r.ID))
			}
			return a, err
		})
	}
	if run.keys == nil {
		a, err := read(ctx)
		var gone error
		if _, ok := errors.AsType[unreachableErr](err); ok {
			gone = err
		}
		return func() { s.settle(p, r, a, err, true, &run.failures) }, gone
	}
	k := run.keys[s.Key(r)]
	p.mu.Lock()
	first := !k.begun
	k.begun = true
	p.mu.Unlock()
	if first {
		func() {
			defer k.finish()
			k.answer, k.err = read(k.lead(ctx))
		}()
	}
	k.follow(ctx)
	return func() { s.settle(p, r, k.answer, k.err, first, &run.failures) }, nil
}

func (run *signalRun[T]) left(r resource.Resource, gone error) func() {
	var zero T
	return func() { run.s.settle(run.p, r, zero, gone, false, &run.failures) }
}

func (run *signalRun[T]) finish() {
	run.p.errs = append(run.p.errs, AggregateFailures(run.s.Name, run.failures, run.attempted))
}
