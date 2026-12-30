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
	needs() []string
	declarationErr() error
	// start returns the signal's reads for the rows of p it applies to, nil
	// when there are none.
	start(p *signalPass) *startedSignal
}

// startedSignal is one signal of a pass and its reads. perRow says its reads
// wait for the proofs of their rows; finish records what failed once every row
// is judged.
type startedSignal struct {
	name     string
	writes   bool
	codeless bool
	proves   bool
	perRow   bool
	needs    []string
	reads    []*signalRead
	finish   func()
}

// signalRead is one read of a signal and the rows it answers: a row's, a
// key's, a batch's or the pass's. It is the unit EnrichmentParallelism counts.
// It starts when every read in after has ended, and done is closed when it has
// ended itself. made is false for a read ctx stopped before it started; gone
// is the error of a proving read that found the row's resource unreachable.
type signalRead struct {
	of     *startedSignal
	rows   []resource.Resource
	after  []*signalRead
	done   chan struct{}
	made   bool
	gone   error
	read   func(ctx context.Context, rows []resource.Resource)
	answer func(id string) (any, error)
	// settle judges a row on the read's answer, leave on the error of the
	// proof that found the row's resource unreachable.
	settle func(r resource.Resource)
	leave  func(r resource.Resource, gone error)
}

func (s *Signal[T]) declared() (string, []domain.FindingCode, []string) {
	return s.Name, s.Codes, s.Fields
}

func (s *Signal[T]) needs() []string { return s.Needs }

func (s *Signal[T]) declarationErr() error {
	switch {
	case (s.Read == nil) == (s.Account == nil):
		return fmt.Errorf("signal %q sets both or neither of Read and Account", s.Name)
	case s.Batch > 0 && s.Account == nil:
		return fmt.Errorf("signal %q batches without an Account read", s.Name)
	case s.Proves && (s.Read == nil || s.Key != nil):
		return fmt.Errorf("signal %q proves a row's resource without a read of its own per row", s.Name)
	case s.Proves && len(s.Needs) > 0:
		return fmt.Errorf("signal %q proves a row's resource and waits for another signal", s.Name)
	}
	return nil
}

// Run is the one way the runtime runs an enricher. onDemand is the detail
// open's check of rows[0], which runs only the signals rowMarks holds at the
// cap (every signal when rowMarks is nil); a sweep passes false and nil.
func (e IssueEnricher) Run(ctx context.Context, clients *ServiceClients, rows []resource.Resource, cache resource.ResourceCache, onDemand bool, rowMarks map[string][]string) (IssueEnricherResult, error) {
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
func (e IssueEnricher) ProjectMarks(marks map[string][]string) string {
	return projectMarks(e.Signals, marks)
}

// MarkedCodes is the codes the marked signals of marks own: what a row with
// these per-signal marks was not answered for.
func (e IssueEnricher) MarkedCodes(marks map[string][]string) []domain.FindingCode {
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
	marks    map[string]map[string][]string
	errs     []error
	fieldsOf map[string][]string
	carried  map[string][]string
	recorded map[*sharedErr]bool
	declined map[string]map[string]int
	left     map[string]map[string][]string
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
		marks:    make(map[string]map[string][]string),
		recorded: make(map[*sharedErr]bool),
		declined: make(map[string]map[string]int),
		left:     make(map[string]map[string][]string),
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
// and with them those whose answers they need, and every signal that declares
// no codes: such a signal never marks a row, and the cap that reached the
// row's checks reached its reads too. Every other signal keeps the mark and
// the codes it had: the row's marks come back merged, and Answered names only
// what this run answered, so the fold leaves the rest of the row as the sweep
// left it.
func runSignalsOnDemand(ctx context.Context, clients *ServiceClients, signals []signal, row resource.Resource, cache resource.ResourceCache, marks map[string][]string) (IssueEnricherResult, error) {
	owed := map[string]bool{}
	var codeless []string
	for _, s := range slices.Backward(signals) {
		name, codes, _ := s.declared()
		switch {
		case len(codes) == 0:
			codeless = append(codeless, name)
		case marks == nil || slices.Contains(marks[name], CheckCap):
			owed[name] = true
		}
		if owed[name] {
			for _, n := range s.needs() {
				owed[n] = true
			}
		}
	}
	if len(owed) > 0 {
		for _, name := range codeless {
			owed[name] = true
		}
	}
	p := newSignalPass(clients, cache, []resource.Resource{row}, true, signals)
	merged := maps.Clone(marks)
	if merged == nil {
		merged = make(map[string][]string)
	}
	var run []signal
	for _, s := range signals {
		if name, _, _ := s.declared(); owed[name] {
			run = append(run, s)
			delete(merged, name)
		}
	}
	p.carried = maps.Clone(merged)
	p.runAll(ctx, run)
	inDeclarationOrder(&p.result, signals)

	// A check a9s itself cut short is still owed: at the cap, the next open
	// runs it again, and no sweep reaches the row.
	id := p.Rows[0].ID
	for _, causes := range p.marks[id] {
		if i := slices.Index(causes, CheckDeadline); i >= 0 {
			causes[i] = CheckCap
		}
	}
	maps.Copy(merged, p.marks[id])
	markUnreached(&p.result, id)
	p.result.Answered = setAnswered(p.result.Answered, id, answeredCodes(run, p.marks[id]))
	if len(merged) > 0 {
		markUninspected(&p.result, id, projectMarks(signals, merged))
		p.result.Marks = map[string]map[string][]string{id: merged}
	}
	return p.result, errors.Join(p.errs...)
}

// runAll makes every read of signals in one loop, then judges every row.
func (p *signalPass) runAll(ctx context.Context, signals []signal) {
	var started []*startedSignal
	for _, s := range signals {
		if st := s.start(p); st != nil {
			started = append(started, st)
		}
	}
	reads, byRow := p.inOrder(started)
	p.errs = append(p.errs, ForEachParallel(ctx, len(reads), EnrichmentParallelism, func(ctx context.Context, i int) { reads[i].run(ctx) }))
	p.settleRows(byRow)
	for _, st := range started {
		st.finish()
	}
}

// inOrder is the reads of started in the order they start, and by row in
// declaration order, with what each waits for (after). The reads go by their
// first row, so that the calls of a row's checks reach their quotas together:
// were every proof to go first, the other quotas would lie unused meanwhile.
func (p *signalPass) inOrder(started []*startedSignal) (reads []*signalRead, byRow map[string][]*signalRead) {
	byRow = make(map[string][]*signalRead, len(p.Rows))
	proofs := make(map[string][]*signalRead)
	for _, st := range started {
		for _, u := range st.reads {
			if st.proves {
				u.after = slices.Clone(proofs[u.rows[0].ID])
				proofs[u.rows[0].ID] = append(proofs[u.rows[0].ID], u)
			}
			for _, r := range u.rows {
				byRow[r.ID] = append(byRow[r.ID], u)
			}
			reads = append(reads, u)
		}
	}
	for _, u := range reads {
		if u.of.proves {
			continue
		}
		for _, r := range u.rows {
			if u.of.perRow {
				u.after = append(u.after, proofs[r.ID]...)
			}
			for _, v := range byRow[r.ID] {
				if slices.Contains(u.of.needs, v.of.name) && !slices.Contains(u.after, v) {
					u.after = append(u.after, v)
				}
			}
		}
	}
	place := make(map[string]int, len(p.Rows))
	for i, r := range slices.Backward(p.Rows) {
		place[r.ID] = 2 * i
	}
	at := func(u *signalRead) int {
		if u.of.proves {
			return place[u.rows[0].ID]
		}
		return place[u.rows[0].ID] + 1
	}
	slices.SortStableFunc(reads, func(a, b *signalRead) int { return cmp.Compare(at(a), at(b)) })
	return reads, byRow
}

// run makes u's read once what it waits for has ended, for the rows whose
// resource no proof found unreachable.
func (u *signalRead) run(ctx context.Context) {
	defer close(u.done)
	for _, w := range u.after {
		if await(ctx, w.done) != nil {
			return
		}
	}
	u.made = true
	rows := u.rows
	if u.of.perRow {
		rows = slices.DeleteFunc(slices.Clone(rows), func(r resource.Resource) bool { return u.unreachable(r.ID) != nil })
		if len(rows) == 0 {
			return
		}
	}
	u.read(ctx, rows)
}

// unreachable is the error of the proof u waited for that found row id's
// resource unreachable, nil when none did.
func (u *signalRead) unreachable(id string) error {
	for _, w := range u.after {
		if w.gone != nil && w.rows[0].ID == id {
			return w.gone
		}
	}
	return nil
}

// needed is the answer for row id of a signal u's signal Needs. One it does
// not declare is a declaration error and panics.
func (u *signalRead) needed(name, id string) (any, error) {
	if !slices.Contains(u.of.needs, name) {
		panic(fmt.Sprintf("signal %q takes an answer of signal %q, which it does not declare", u.of.name, name))
	}
	for _, w := range u.after {
		if w.of.name == name && slices.ContainsFunc(w.rows, func(r resource.Resource) bool { return r.ID == id }) {
			return w.answer(id)
		}
	}
	return nil, notInspected(CheckCap)
}

// settleRows judges every row once all reads are in, the signals that write
// fields first: a field is a fact the other verdicts read (a function's
// lifecycle state, read once, gates the verdicts on its policy and its
// dead-letter queue), and every judge reads the row through judgedRow. A row
// whose resource is gone keeps the answers of the reads that waited for no
// proof that says so; every other signal is marked with that cause.
func (p *signalPass) settleRows(byRow map[string][]*signalRead) {
	for _, r := range p.Rows {
		reads := byRow[r.ID]
		delete(byRow, r.ID)
		slices.SortStableFunc(reads, func(a, b *signalRead) int {
			switch {
			case a.of.writes == b.of.writes:
				return 0
			case a.of.writes:
				return -1
			}
			return 1
		})
		for _, u := range reads {
			gone := u.unreachable(r.ID)
			switch {
			case gone != nil:
				u.leave(r, gone)
			case !u.made:
				p.mu.Lock()
				p.leaveLocked(u.of.name, u.of.codeless, r.ID, CheckDeadline)
				p.mu.Unlock()
			default:
				u.settle(r)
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

func answeredCodes(signals []signal, marks map[string][]string) []domain.FindingCode {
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
func projectMarks(signals []signal, marks map[string][]string) string {
	var all []string
	for _, s := range signals {
		name, _, _ := s.declared()
		all = addCauses(all, marks[name]...)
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
	return strings.Join(causes, causeSep)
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
	for _, marks := range []map[string][]string{p.marks[r.ID], p.carried} {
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
	if err == nil {
		return nil
	}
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
	p.markLocked(sig, id, causes...)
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
		var causes []string
		for _, marks := range []map[string][]string{p.marks[id], p.carried, p.left[id]} {
			for name, c := range marks {
				if causes == nil && slices.Contains(p.fieldsOf[name], string(field)) {
					causes = c
				}
			}
		}
		if causes == nil {
			if faultsPanic {
				panic(fmt.Sprintf("signal %q judged field %s of %s unknown, and no signal left it unanswered", sig, field, id))
			}
			out = append(out, signalFault{signal: sig, value: e.Error()})
			continue
		}
		for _, cause := range causes {
			out = append(out, notInspected(cause))
		}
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
			p.left[id] = make(map[string][]string, 1)
		}
		p.left[id][sig] = []string{cause}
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

func (p *signalPass) markLocked(sig, id string, causes ...string) {
	if p.marks[id] == nil {
		p.marks[id] = make(map[string][]string, 1)
	}
	p.marks[id][sig] = causes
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

func (s *Signal[T]) start(p *signalPass) *startedSignal {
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
		return nil
	}
	if !p.OnDemand && (s.Account == nil || s.Batch > 0) {
		eligible = s.capped(p, eligible)
	}
	st := &startedSignal{name: s.Name, writes: len(s.Fields) > 0, codeless: len(s.Codes) == 0, proves: s.Proves, perRow: s.Read != nil, needs: s.Needs}
	var failures []Failure
	var records []func()
	calls := s.calls(eligible)
	for _, rows := range calls {
		u, record := s.startRead(p, st, rows, &failures)
		st.reads = append(st.reads, u)
		records = append(records, record)
	}
	attempted := len(eligible)
	if s.Read != nil {
		attempted = len(calls)
	}
	st.finish = func() {
		for _, record := range records {
			record()
		}
		p.errs = append(p.errs, AggregateFailures(s.Name, failures, attempted))
	}
	return st
}

// calls splits eligible into the rows of each read: all of them for an
// Account read, otherwise by Key, a row without one alone, and at most Batch.
func (s *Signal[T]) calls(eligible []resource.Resource) [][]resource.Resource {
	if s.Account != nil && s.Batch == 0 {
		return [][]resource.Resource{eligible}
	}
	size := cmp.Or(s.Batch, len(eligible))
	if s.Read != nil && s.Key == nil {
		size = 1
	}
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
	var calls [][]resource.Resource
	for _, k := range keys {
		calls = slices.AppendSeq(calls, slices.Chunk(byKey[k], size))
	}
	return calls
}

// startRead is the read that answers rows. A failing per-row read is recorded
// by its row, a keyed one by the first row it was made for, a batch's by every
// row it named, and an account's once, as the read returned it (record); so is
// an error beside an answer for every row of a batch, which the answers
// already account for.
func (s *Signal[T]) startRead(p *signalPass, st *startedSignal, rows []resource.Resource, failures *[]Failure) (u *signalRead, record func()) {
	var answers map[string]T
	var err error
	var madeFor string
	u = &signalRead{of: st, rows: rows, done: make(chan struct{})}
	pass := p.SignalPass
	pass.needed = u.needed
	u.read = func(ctx context.Context, rows []resource.Resource) {
		madeFor = rows[0].ID
		answers, err = guarded(s.Name, func() (map[string]T, error) {
			if s.Account != nil {
				pass.Rows = rows
				return s.Account(ctx, pass)
			}
			a, readErr := s.Read(ctx, pass, rows[0])
			if _, gone := errors.AsType[unreachableErr](readErr); gone {
				if !s.Proves {
					panic(fmt.Sprintf("signal %q reported %s gone, which it does not declare", s.Name, rows[0].ID))
				}
				u.gone = readErr
			}
			if readErr != nil {
				return nil, readErr
			}
			all := make(map[string]T, len(rows))
			for _, r := range rows {
				all[r.ID] = a
			}
			return all, nil
		})
	}
	u.answer = func(id string) (any, error) {
		a, ok := answers[id]
		if !ok && err != nil {
			return nil, err
		}
		return a, nil
	}
	u.settle = func(r resource.Resource) {
		a, ok := answers[r.ID]
		readErr := err
		if ok {
			readErr = nil
		}
		s.settle(p, r, a, readErr, s.Batch > 0 || s.Read != nil && r.ID == madeFor, failures)
	}
	u.leave = func(r resource.Resource, gone error) {
		var zero T
		s.settle(p, r, zero, gone, false, failures)
	}
	return u, func() {
		unanswered := slices.ContainsFunc(rows, func(r resource.Resource) bool { _, ok := answers[r.ID]; return !ok })
		if err != nil && s.Account != nil && (s.Batch == 0 || !unanswered) {
			p.mu.Lock()
			defer p.mu.Unlock()
			p.recordLocked(err)
		}
	}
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
