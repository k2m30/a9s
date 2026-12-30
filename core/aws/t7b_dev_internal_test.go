package aws

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"
	cptypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"
	docdbtypes "github.com/aws/aws-sdk-go-v2/service/docdb/types"
	ec2svc "github.com/aws/aws-sdk-go-v2/service/ec2"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

func t7bDevRows(n int) []resource.Resource {
	rows := make([]resource.Resource, n)
	for i := range rows {
		rows[i] = resource.Resource{ID: fmt.Sprintf("r-%03d", i), Type: "ec2", Fields: map[string]string{"group": "g"}}
	}
	return rows
}

func TestT7bDev_SharedReadIsOneCallAndOneFailure(t *testing.T) {
	var calls atomic.Int32
	shared := func(ctx context.Context, p SignalPass, r resource.Resource) (int, error) {
		return passOnce(ctx, p, "shared/"+r.ID, func(context.Context) (int, error) {
			calls.Add(1)
			return 0, t7aDevOpErr("GetShared")
		})
	}
	a := &Signal[int]{Name: "a", Codes: []domain.FindingCode{"x.a"}, Read: shared, Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil }}
	b := &Signal[int]{Name: "b", Codes: []domain.FindingCode{"x.b"}, Read: shared, Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil }}
	res, err := runSignals(context.Background(), &ServiceClients{}, t7bDevRows(1), nil, a, b)
	if calls.Load() != 1 {
		t.Errorf("calls = %d, want 1", calls.Load())
	}
	if !slices.Equal(res.Marks["r-000"]["a"], []string{"GetShared"}) || !slices.Equal(res.Marks["r-000"]["b"], []string{"GetShared"}) {
		t.Errorf("marks = %v, want both signals marked GetShared", res.Marks["r-000"])
	}
	if err == nil || strings.Count(err.Error(), "failed for") != 1 {
		t.Errorf("error = %v, want one recorded failure", err)
	}
}

func TestT7bDev_BatchIsOneCallPerBatchOfAKey(t *testing.T) {
	var calls atomic.Int32
	var judged sync.Map
	rows := t7bDevRows(60)
	for i := range rows {
		rows[i].Fields["group"] = fmt.Sprint(i % 2)
	}
	s := &Signal[bool]{
		Name:  "batch",
		Codes: []domain.FindingCode{"x.batch"},
		Key:   func(r resource.Resource) string { return r.Fields["group"] },
		Batch: 10,
		Account: func(_ context.Context, p SignalPass) (map[string]bool, error) {
			calls.Add(1)
			if p.Rows[0].Fields["group"] == "1" {
				return nil, t7aDevOpErr("DescribeBatch")
			}
			for _, r := range p.Rows {
				if r.Fields["group"] != "0" {
					return nil, errors.New("a batch mixed keys")
				}
			}
			return map[string]bool{p.Rows[0].ID: true}, nil
		},
		Judge: func(_ *IssueEnricherResult, r resource.Resource, a bool) error {
			judged.Store(r.ID, a)
			return nil
		},
	}
	res, err := runSignals(context.Background(), &ServiceClients{}, rows, nil, s)
	if calls.Load() != 6 {
		t.Errorf("calls = %d, want 6 (50 capped rows, 25 per key, 10 per call)", calls.Load())
	}
	if got := res.Marks["r-001"]["batch"]; !slices.Equal(got, []string{"DescribeBatch"}) {
		t.Errorf("r-001 mark = %q, want DescribeBatch", got)
	}
	if got := res.Marks["r-055"]["batch"]; !slices.Equal(got, []string{CheckCap}) {
		t.Errorf("r-055 mark = %q, want the cap", got)
	}
	if _, marked := res.Marks["r-002"]; marked {
		t.Errorf("r-002 is marked %v, want it judged on the batch's answer", res.Marks["r-002"])
	}
	if a, ok := judged.Load("r-002"); !ok || a != false {
		t.Errorf("r-002 judged %v (judged %t), want judged on the zero answer", a, ok)
	}
	if err == nil || !strings.Contains(err.Error(), "25 of 50") {
		t.Errorf("error = %v, want each refused row recorded", err)
	}
}

func TestT7bDev_FieldOnlyReads(t *testing.T) {
	quiet := &Signal[string]{
		Name: "quiet", Fields: []string{"col"},
		Read: func(_ context.Context, _ SignalPass, r resource.Resource) (string, error) {
			if r.ID == "r-000" {
				return "", t7aDevOpErr("GetCol")
			}
			return "v", nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, v string) error {
			out.FieldUpdates[r.ID] = map[string]string{"col": v}
			return nil
		},
	}
	res, err := runSignals(context.Background(), &ServiceClients{}, t7bDevRows(EnrichmentCap+2), nil, quiet)
	if len(res.Marks) != 0 {
		t.Errorf("marks = %v, want none", res.Marks)
	}
	if v, ok := res.FieldUpdates["r-000"]["col"]; !ok || v != "" {
		t.Errorf("refused row col = %q (written %t), want blank", v, ok)
	}
	if _, unreached := res.Unreached[fmt.Sprintf("r-%03d", EnrichmentCap)]; !unreached {
		t.Error("the row past the cap is not unreached")
	}
	if err == nil || !strings.Contains(err.Error(), "GetCol") {
		t.Errorf("error = %v, want the refusal recorded", err)
	}
}

func TestT7bDev_SplitFieldIsLeftToTheSignalThatApplies(t *testing.T) {
	writes := func(v string) func(out *IssueEnricherResult, r resource.Resource, _ int) error {
		return func(out *IssueEnricherResult, r resource.Resource, _ int) error {
			out.FieldUpdates[r.ID] = map[string]string{"col": v}
			return nil
		}
	}
	refused := &Signal[int]{
		Name: "applies", Codes: []domain.FindingCode{"x.applies"}, Fields: []string{"col"},
		Read:  func(context.Context, SignalPass, resource.Resource) (int, error) { return 0, t7aDevOpErr("GetCol") },
		Judge: writes("x"),
	}
	other := &Signal[int]{
		Name: "other", Fields: []string{"col"},
		Applies: func(SignalPass, resource.Resource) bool { return false },
		Read:    func(context.Context, SignalPass, resource.Resource) (int, error) { return 0, nil },
		Judge:   writes("y"),
	}
	res, _ := runSignals(context.Background(), &ServiceClients{}, t7bDevRows(1), nil, refused, other)
	if v, ok := res.FieldUpdates["r-000"]["col"]; ok {
		t.Errorf("col = %q, want it kept: the signal that applies was refused", v)
	}
}

func TestT7bDev_FindingsInDeclarationOrder(t *testing.T) {
	raise := func(code domain.FindingCode) func(out *IssueEnricherResult, r resource.Resource, _ int) error {
		return func(out *IssueEnricherResult, r resource.Resource, _ int) error {
			out.Findings[r.ID] = append(out.Findings[r.ID], domain.Finding{Code: code})
			return nil
		}
	}
	read := func(context.Context, SignalPass, resource.Resource) (int, error) { return 0, nil }
	first := &Signal[int]{Name: "first", Codes: []domain.FindingCode{"x.first"}, Read: read, Judge: raise("x.first")}
	writer := &Signal[int]{Name: "writer", Codes: []domain.FindingCode{"x.second"}, Fields: []string{"f"}, Read: read, Judge: raise("x.second")}
	res, _ := runSignals(context.Background(), &ServiceClients{}, t7bDevRows(1), nil, first, writer)
	if fs := res.Findings["r-000"]; len(fs) != 2 || fs[0].Code != "x.first" || fs[1].Code != "x.second" {
		t.Errorf("findings = %v, want x.first before x.second", fs)
	}
}

func TestT7bDev_CappedRowsMergeIntoOneCount(t *testing.T) {
	var many []domain.DetailRow
	for i := range FindingRowCap + 5 {
		many = append(many, domain.DetailRow{Value: fmt.Sprint(i)})
	}
	capped := capRows(nil, many)
	merged := capRows(nil, capped)
	if last := merged[len(merged)-1].Value; last != "… +5 more" || len(merged) != FindingRowCap+1 {
		t.Errorf("merged rows end %q (%d rows), want %d rows closing with +5", last, len(merged), FindingRowCap+1)
	}
	if last := capRows(capped, capped)[FindingRowCap].Value; last != "… +20 more" {
		t.Errorf("two capped sets close with %q, want +20", last)
	}
}

func TestT7bDev_SkipCauseClassifies(t *testing.T) {
	for _, c := range []struct {
		name   string
		err    error
		failed bool
	}{
		{"vanished", &smithy.GenericAPIError{Code: "ValidationError", Message: "Stack with id acme-gone does not exist"}, false},
		{"malformed", &smithy.GenericAPIError{Code: "ValidationError", Message: "1 validation error detected: Value '' at 'stackName'"}, true},
		{"refused", &smithy.GenericAPIError{Code: "AccessDenied", Message: "not authorized"}, true},
		{"shared", &sharedErr{&smithy.GenericAPIError{Code: "AccessDenied"}}, true},
	} {
		if _, _, failed := skipCause("acme", c.err); failed != c.failed {
			t.Errorf("%s: failed = %t, want %t", c.name, failed, c.failed)
		}
	}
}

func TestT7bDev_FieldOnlyCutByTheDeadlineKeepsItsValue(t *testing.T) {
	cut := &Signal[string]{
		Name: "cut", Fields: []string{"col"},
		Read: func(context.Context, SignalPass, resource.Resource) (string, error) {
			return "", fmt.Errorf("DescribeCol: %w", context.DeadlineExceeded)
		},
		Judge: func(*IssueEnricherResult, resource.Resource, string) error { return nil },
	}
	res, err := runSignals(context.Background(), &ServiceClients{}, t7bDevRows(1), nil, cut)
	if _, written := res.FieldUpdates["r-000"]["col"]; written {
		t.Error("col is written, want the earlier value kept")
	}
	if _, unreached := res.Unreached["r-000"]; !unreached || len(res.Marks) != 0 {
		t.Errorf("unreached %v, marks %v; want unreached and unmarked", res.Unreached, res.Marks)
	}
	if err != nil {
		t.Errorf("error = %v, want none: the deadline refused nothing", err)
	}
}

func TestT7bDev_FreeRowsSpendNoCap(t *testing.T) {
	rows := t7bDevRows(EnrichmentCap + 31)
	s := &Signal[int]{
		Name:  "free",
		Codes: []domain.FindingCode{"x.free"},
		Free:  func(_ SignalPass, r resource.Resource) bool { return r.ID < "r-030" },
		Read:  func(context.Context, SignalPass, resource.Resource) (int, error) { return 0, nil },
		Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	res, _ := runSignals(context.Background(), &ServiceClients{}, rows, nil, s)
	last := fmt.Sprintf("r-%03d", EnrichmentCap+30)
	if len(res.Marks) != 1 || !slices.Equal(res.Marks[last]["free"], []string{CheckCap}) {
		t.Errorf("marks = %v, want only %s at the cap", res.Marks, last)
	}
}

// A signal's read starts when the reads it needs have ended, takes their
// answers, and is marked with their cause for a row they could not answer;
// the call that failed is reported by the signal that made it alone.
func TestT7bDev_AReadTakesTheAnswersItNeeds(t *testing.T) {
	row := &Signal[int]{
		Name: "row",
		Read: func(_ context.Context, _ SignalPass, r resource.Resource) (int, error) {
			if r.ID == "r-001" {
				return 0, t7aDevOpErr("GetRow")
			}
			return 7, nil
		},
		Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	got := map[string]int{}
	batch := &Signal[error]{
		Name: "batch", Codes: []domain.FindingCode{"x.batch"}, Batch: 10, Needs: []string{"row"},
		Account: func(_ context.Context, p SignalPass) (map[string]error, error) {
			answers := map[string]error{}
			for _, r := range p.Rows {
				got[r.ID], answers[r.ID] = needed[int](p, "row", r.ID)
			}
			return answers, nil
		},
		Judge: func(_ *IssueEnricherResult, _ resource.Resource, err error) error { return err },
	}
	res, err := runSignals(context.Background(), &ServiceClients{}, t7bDevRows(3), nil, row, batch)
	if fmt.Sprint(got) != "map[r-000:7 r-001:0 r-002:7]" {
		t.Errorf("answers taken = %v", got)
	}
	if fmt.Sprint(res.Marks) != "map[r-001:map[batch:[GetRow]]]" {
		t.Errorf("marks = %v, want r-001 marked with the read it needs", res.Marks)
	}
	if err == nil || strings.Count(err.Error(), "GetRow") != 1 {
		t.Errorf("error = %v, want GetRow once", err)
	}
}

// A row check runs the signal at the cap, and with it the one whose answer
// that takes, though its own mark is no cap.
func TestT7bDev_ARowCheckRunsWhatTheCappedSignalNeeds(t *testing.T) {
	judge := func(*IssueEnricherResult, resource.Resource, int) error { return nil }
	row := &Signal[int]{
		Name: "row", Codes: []domain.FindingCode{"x.row"}, Judge: judge,
		Read: func(context.Context, SignalPass, resource.Resource) (int, error) { return 7, nil },
	}
	taker := &Signal[int]{
		Name: "taker", Codes: []domain.FindingCode{"x.taker"}, Needs: []string{"row"}, Judge: judge,
		Read: func(_ context.Context, p SignalPass, r resource.Resource) (int, error) {
			return needed[int](p, "row", r.ID)
		},
	}
	res, err := runSignalsOnDemand(context.Background(), &ServiceClients{}, []signal{row, taker}, t7bDevRows(1)[0], nil, map[string][]string{"taker": {CheckCap}})
	if err != nil || len(res.Marks) != 0 {
		t.Errorf("marks = %v, error %v, want the check answered", res.Marks, err)
	}
}

func TestT7bDev_AnAnswerTakenWithoutTheDeclarationPanics(t *testing.T) {
	taker := &Signal[int]{
		Name: "taker",
		Read: func(_ context.Context, p SignalPass, r resource.Resource) (int, error) {
			return needed[int](p, "row", r.ID)
		},
		Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	defer func() {
		if recover() == nil {
			t.Error("an undeclared need did not panic")
		}
	}()
	_, _ = runSignals(context.Background(), &ServiceClients{}, t7bDevRows(1), nil, taker)
}

func TestT7bDev_AccountErrorJoinedWithASharedOneRecordsBoth(t *testing.T) {
	shared := func(p SignalPass, r resource.Resource) error {
		_, err := passOnce(context.Background(), p, "shared/"+r.ID, func(context.Context) (int, error) { return 0, t7aDevOpErr("GetShared") })
		return err
	}
	perRow := &Signal[int]{
		Name:  "row",
		Read:  func(_ context.Context, p SignalPass, r resource.Resource) (int, error) { return 0, shared(p, r) },
		Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	account := &Signal[int]{
		Name:  "account",
		Needs: []string{"row"},
		Account: func(_ context.Context, p SignalPass) (map[string]int, error) {
			return nil, errors.Join(shared(p, p.Rows[0]), t7aDevOpErr("ListOther"))
		},
		Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	_, err := runSignals(context.Background(), &ServiceClients{}, t7bDevRows(1), nil, perRow, account)
	if err == nil || !strings.Contains(err.Error(), "ListOther") || strings.Count(err.Error(), "GetShared") != 1 {
		t.Errorf("error = %v, want ListOther and GetShared once", err)
	}
}

func TestT7bDev_PassReadOfTwoTypesPanics(t *testing.T) {
	p := newSignalPass(&ServiceClients{}, nil, nil, false, nil).SignalPass
	_, _ = passOnce(context.Background(), p, "k", func(context.Context) (int, error) { return 1, nil })
	defer func() {
		if recover() == nil {
			t.Error("a key read as two types did not panic")
		}
	}()
	_, _ = passOnce(context.Background(), p, "k", func(context.Context) (string, error) { return "", nil })
}

func TestT7bDev_SharedFieldBlankedOnlyWhenEveryOwnerDeclines(t *testing.T) {
	declining := func(name string) *Signal[int] {
		return &Signal[int]{
			Name: name, Fields: []string{"col"},
			Applies: func(SignalPass, resource.Resource) bool { return false },
			Read:    func(context.Context, SignalPass, resource.Resource) (int, error) { return 0, nil },
			Judge:   func(*IssueEnricherResult, resource.Resource, int) error { return nil },
		}
	}
	res, _ := runSignals(context.Background(), &ServiceClients{}, t7bDevRows(1), nil, declining("a"), declining("b"))
	if v, ok := res.FieldUpdates["r-000"]["col"]; !ok || v != "" {
		t.Errorf("col = %q (written %t), want blank: no owner applies", v, ok)
	}
}

func TestT7bDev_StoredOverflowNeedsTheClosingShape(t *testing.T) {
	text := []domain.DetailRow{{Label: "Description", Value: "… +3 more"}}
	if got := capRows(nil, text); len(got) != 1 || got[0].Label != "Description" {
		t.Errorf("capRows = %v, want the labelled row kept as content", got)
	}
}

func TestT7bDev_EveryCatalogEnricherDeclaresItsSignals(t *testing.T) {
	for _, e := range AllWave2() {
		if len(e.Enricher.Signals) == 0 {
			t.Errorf("%s registers an enricher with no signals", e.ShortName)
		}
		for _, s := range e.Enricher.Signals {
			if err := s.declarationErr(); err != nil {
				t.Errorf("%s: %v", e.ShortName, err)
			}
		}
	}
}

func TestT7bDev_OverdueMaintenanceShowsOnlyTheOverdueAction(t *testing.T) {
	judge := dbcSignals[1].(*Signal[[]docdbtypes.ResourcePendingMaintenanceActions]).Judge
	past, future := time.Now().Add(-48*time.Hour), time.Now().Add(48*time.Hour)
	out := newRowResult()
	out.AttentionDetails = map[string]map[domain.FindingCode]domain.AttentionDetail{}
	err := judge(&out, resource.Resource{ID: "docs"}, []docdbtypes.ResourcePendingMaintenanceActions{{
		PendingMaintenanceActionDetails: []docdbtypes.PendingMaintenanceAction{
			{Action: aws.String("system-update"), AutoAppliedAfterDate: &past},
			{Action: aws.String("db-upgrade"), AutoAppliedAfterDate: &future},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range out.AttentionDetails["docs"][dbcCodeMaintenanceOverdue].Rows {
		if row.Value == "db-upgrade" {
			t.Errorf("rows = %v, want the action still ahead of its date left out", out.AttentionDetails["docs"][dbcCodeMaintenanceOverdue].Rows)
		}
	}
}

func TestT7bDev_CutJobWalkStatesTheTotalAsAFloor(t *testing.T) {
	out := newRowResult()
	out.AttentionDetails = map[string]map[domain.FindingCode]domain.AttentionDetail{}
	_ = judgeBackupPlanJobs(&out, resource.Resource{ID: "plan"}, backupPlanJobs{partial: []backuptypes.BackupJob{{}}, total: 1, cut: CheckCap})
	rows := out.AttentionDetails["plan"][backupCodeJobPartial].Rows
	if len(rows) != 2 || rows[1].Value != "1+" {
		t.Errorf("rows = %v, want the total shown as 1+", rows)
	}
}

func TestT7bDev_PipelineErrorIsTheFirstFailedActionWithAMessage(t *testing.T) {
	judge := pipelineSignals[0].(*Signal[[]cptypes.StageState]).Judge
	failed := func(msg string) cptypes.ActionState {
		return cptypes.ActionState{ActionName: aws.String("a"), LatestExecution: &cptypes.ActionExecution{
			Status: cptypes.ActionExecutionStatusFailed, ErrorDetails: &cptypes.ErrorDetails{Message: aws.String(msg)},
		}}
	}
	out := newRowResult()
	out.AttentionDetails = map[string]map[domain.FindingCode]domain.AttentionDetail{}
	_ = judge(&out, resource.Resource{ID: "deploy", Name: "deploy"}, []cptypes.StageState{{
		StageName:       aws.String("Build"),
		LatestExecution: &cptypes.StageExecution{Status: cptypes.StageExecutionStatusFailed},
		ActionStates:    []cptypes.ActionState{failed(""), failed("compile error")},
	}})
	rows := out.AttentionDetails["deploy"][pipelineCodeStageFailed].Rows
	if !slices.ContainsFunc(rows, func(r domain.DetailRow) bool { return r.Label == "Error" && r.Value == "compile error" }) {
		t.Errorf("rows = %v, want the second action's message", rows)
	}
}

func TestT7bDev_DanglingRecordNamesTheAddressThatDangles(t *testing.T) {
	got := r53DanglingRecords([]r53types.ResourceRecordSet{{
		Name: aws.String("app.example.com."), Type: r53types.RRTypeA,
		ResourceRecords: []r53types.ResourceRecord{{Value: aws.String("54.0.0.1")}, {Value: aws.String("54.0.0.2")}},
	}}, map[string]string{"54.0.0.1": R53AddrHeld, "54.0.0.2": R53AddrUnattached})
	if len(got) != 1 || got[0].target != "54.0.0.2" {
		t.Errorf("dangling = %+v, want 54.0.0.2", got)
	}
}

type t7bDevVolumes struct {
	EC2API
	asked []string
}

func (v *t7bDevVolumes) DescribeVolumeStatus(_ context.Context, in *ec2svc.DescribeVolumeStatusInput, _ ...func(*ec2svc.Options)) (*ec2svc.DescribeVolumeStatusOutput, error) {
	v.asked = in.VolumeIds
	return &ec2svc.DescribeVolumeStatusOutput{}, nil
}

func TestT7bDev_OnDemandVolumeStatusAsksForTheVolume(t *testing.T) {
	ec2 := &t7bDevVolumes{}
	p := newSignalPass(&ServiceClients{EC2: ec2}, nil, []resource.Resource{{ID: "vol-0abc"}}, true, nil).SignalPass
	if _, err := ebsVolumeStatuses(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ec2.asked, []string{"vol-0abc"}) {
		t.Errorf("VolumeIds = %v, want the volume alone", ec2.asked)
	}
}

func TestT7bDev_UnreachableRowMakesNoFurtherRead(t *testing.T) {
	var later atomic.Int32
	gone := &Signal[int]{
		Name:   "first",
		Proves: true,
		Codes:  []domain.FindingCode{"x.first"},
		Read: func(_ context.Context, _ SignalPass, r resource.Resource) (int, error) {
			if r.ID == "r-000" {
				return 0, unreachable(&smithy.GenericAPIError{Code: "NotFound", Message: "gone"})
			}
			return 0, nil
		},
		Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	next := &Signal[int]{
		Name:  "next",
		Codes: []domain.FindingCode{"x.next"},
		Read: func(context.Context, SignalPass, resource.Resource) (int, error) {
			later.Add(1)
			return 0, nil
		},
		Judge: func(*IssueEnricherResult, resource.Resource, int) error { return nil },
	}
	res, err := runSignals(context.Background(), &ServiceClients{}, t7bDevRows(2), nil, gone, next)
	if later.Load() != 1 {
		t.Errorf("later reads = %d, want only the reachable row's", later.Load())
	}
	if _, first := res.Marks["r-000"]["first"]; !first || !slices.Equal(res.Marks["r-000"]["next"], res.Marks["r-000"]["first"]) {
		t.Errorf("marks = %v, want both signals marked with one cause", res.Marks["r-000"])
	}
	if _, marked := res.Marks["r-001"]; marked {
		t.Errorf("r-001 marked %v, want it answered", res.Marks["r-001"])
	}
	if err != nil {
		t.Errorf("error = %v, want none: a resource that went away is no failure", err)
	}
}
