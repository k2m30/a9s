package aws

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

func t7aDevRows(ids ...string) []resource.Resource {
	rows := make([]resource.Resource, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, resource.Resource{ID: id, Type: "ec2", Fields: map[string]string{"tier": "stale"}})
	}
	return rows
}

func t7aDevOpErr(op string) error {
	return &smithy.OperationError{ServiceID: "EC2", OperationName: op, Err: errors.New("denied")}
}

// A judge that panics outside a test binary marks its (row, signal) and is
// recorded as a failure; the other signals of the row still answer.
func TestT7aDev_PanickingJudgeMarksItsRow(t *testing.T) {
	faultsPanic = false
	t.Cleanup(func() { faultsPanic = true })
	broken := &Signal[int]{
		Name:  "broken",
		Codes: []domain.FindingCode{"x.broken"},
		Read:  func(context.Context, SignalPass, resource.Resource) (int, error) { return 1, nil },
		Judge: func(*IssueEnricherResult, resource.Resource, int) error { panic("slip") },
	}
	fine := &Signal[int]{
		Name:  "fine",
		Codes: []domain.FindingCode{"x.fine"},
		Read:  func(context.Context, SignalPass, resource.Resource) (int, error) { return 1, nil },
		Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	res, err := runSignals(context.Background(), &ServiceClients{}, t7aDevRows("i-1"), nil, broken, fine)
	if err == nil || !strings.Contains(err.Error(), "a9s fault in broken") {
		t.Errorf("error = %v, want the fault recorded as a failure", err)
	}
	if cause := strings.Join(res.Marks["i-1"]["broken"], causeSep); !strings.Contains(cause, "a9s fault in broken") {
		t.Errorf("broken mark = %q, want the fault", cause)
	}
	if _, marked := res.Marks["i-1"]["fine"]; marked {
		t.Errorf("fine is marked: %v", res.Marks["i-1"])
	}
}

// A panic in an account read is recorded the same way.
func TestT7aDev_PanickingAccountReadMarksEveryRow(t *testing.T) {
	faultsPanic = false
	t.Cleanup(func() { faultsPanic = true })
	s := &Signal[int]{
		Name:    "walk",
		Codes:   []domain.FindingCode{"x.walk"},
		Account: func(context.Context, SignalPass) (map[string]int, error) { panic("slip") },
		Judge:   func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	res, _ := runSignals(context.Background(), &ServiceClients{}, t7aDevRows("i-1", "i-2"), nil, s)
	for _, id := range []string{"i-1", "i-2"} {
		if !strings.Contains(strings.Join(res.Marks[id]["walk"], causeSep), "a9s fault in walk") {
			t.Errorf("%s marks = %v, want the fault", id, res.Marks[id])
		}
	}
}

// Every cause of a nested join reaches the mark.
func TestT7aDev_NestedJoinKeepsEveryCause(t *testing.T) {
	s := &Signal[int]{
		Name:  "two",
		Codes: []domain.FindingCode{"x.two"},
		Read:  func(context.Context, SignalPass, resource.Resource) (int, error) { return 0, nil },
		Judge: func(*IssueEnricherResult, resource.Resource, int) error {
			return errors.Join(errors.Join(t7aDevOpErr("GetA"), t7aDevOpErr("GetB")), notInspected("sg list incomplete"))
		},
	}
	res, err := runSignals(context.Background(), &ServiceClients{}, t7aDevRows("i-1"), nil, s)
	cause := strings.Join(res.Marks["i-1"]["two"], causeSep)
	for _, want := range []string{"GetA", "GetB", "sg list incomplete"} {
		if !strings.Contains(cause, want) {
			t.Errorf("mark %q lacks %s", cause, want)
		}
	}
	if err == nil || !strings.Contains(err.Error(), "GetA") || !strings.Contains(err.Error(), "GetB") {
		t.Errorf("error = %v, want both failed calls recorded", err)
	}
}

// After a shared read answers, each row's own judge failure is recorded.
func TestT7aDev_JudgeFailureAfterASharedReadIsEachRows(t *testing.T) {
	s := &Signal[int]{
		Name: "shared",
		Key:  func(resource.Resource) string { return "k" },
		Read: func(context.Context, SignalPass, resource.Resource) (int, error) { return 1, nil },
		Judge: func(*IssueEnricherResult, resource.Resource, int) error {
			return UnusableAnswerErr{Call: "GetThing", Field: "thing"}
		},
	}
	_, err := runSignals(context.Background(), &ServiceClients{}, t7aDevRows("i-1", "i-2", "i-3"), nil, s)
	if err == nil || !strings.Contains(err.Error(), "3 of") {
		t.Errorf("error = %v, want three failures, one per row", err)
	}
}

// An account read with no eligible row is not made.
func TestT7aDev_NoAccountReadWithoutAnEligibleRow(t *testing.T) {
	called := false
	s := &Signal[int]{
		Name:    "walk",
		Applies: func(SignalPass, resource.Resource) bool { return false },
		Account: func(context.Context, SignalPass) (map[string]int, error) { called = true; return nil, nil },
		Judge:   func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	if _, err := runSignals(context.Background(), &ServiceClients{}, t7aDevRows("i-1"), nil, s); err != nil || called {
		t.Errorf("account read made = %t, err %v; want no read", called, err)
	}
}

// A later judge reads the fields this pass decided: an account signal's
// value, a blank for a field whose signal did not apply, and nothing for a
// field whose signal could not answer.
func TestT7aDev_LaterJudgesReadThePassFields(t *testing.T) {
	account := &Signal[string]{
		Name:   "acct",
		Fields: []string{"zone"},
		Account: func(context.Context, SignalPass) (map[string]string, error) {
			return map[string]string{"i-1": "a"}, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, v string) error {
			out.FieldUpdates[r.ID] = map[string]string{"zone": v}
			return nil
		},
	}
	skipped := &Signal[int]{
		Name:    "skipped",
		Fields:  []string{"tier"},
		Applies: func(SignalPass, resource.Resource) bool { return false },
		Read:    func(context.Context, SignalPass, resource.Resource) (int, error) { return 0, nil },
		Judge:   func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	failed := &Signal[int]{
		Name:   "failed",
		Codes:  []domain.FindingCode{"x.failed"},
		Fields: []string{"state"},
		Read:   func(context.Context, SignalPass, resource.Resource) (int, error) { return 0, t7aDevOpErr("GetState") },
		Judge:  func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	var seen map[string]string
	reader := &Signal[int]{
		Name: "reader",
		Read: func(context.Context, SignalPass, resource.Resource) (int, error) { return 0, nil },
		Judge: func(_ *IssueEnricherResult, r resource.Resource, _ int) error {
			seen = r.Fields
			return nil
		},
	}
	rows := t7aDevRows("i-1")
	rows[0].Fields["state"] = "Active"
	if _, err := runSignals(context.Background(), &ServiceClients{}, rows, nil, account, skipped, failed, reader); err == nil {
		t.Fatal("want the refused GetState in the error")
	}
	if seen["zone"] != "a" {
		t.Errorf("zone = %q, want the account signal's value", seen["zone"])
	}
	if v, ok := seen["tier"]; !ok || v != "" {
		t.Errorf("tier = %q (present %t), want the blank the skipped signal wrote", v, ok)
	}
	if v, ok := seen["state"]; ok {
		t.Errorf("state = %q, want no value: its signal did not answer", v)
	}
}
