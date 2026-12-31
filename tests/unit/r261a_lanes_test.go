package unit

// What reaches an open detail late, partly or after a switch, in the terminal
// and in the web lane.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
	"github.com/k2m30/a9s/v3/internal/tui"
)

// r261aLane is an open detail of one instance in one host. checks starts the
// related checks of a pass and returns their answers undelivered, by row name.
type r261aLane interface {
	open() map[string]r261aAnswer
	recheck() map[string]r261aAnswer
	refresh() map[string]r261aAnswer
	deliver(r261aAnswer)
	// row is the count badge of a row, "error" for a failed one.
	row(name string) string
	log() string
	// reopened is row in a new open that asks AWS nothing.
	reopened(name string) string
}

// r261aAnswer is one row's answer, and the web lane's batch it came in.
type r261aAnswer struct {
	messages.RelatedCheckResult
	batch messages.RelatedCheckBatch
}

func r261aRow(vs app.ViewState, name string) string {
	for _, r := range vs.Body.Detail.Related {
		if r.Name != name {
			continue
		}
		switch {
		case r.Err:
			return "error"
		case r.Loading:
			return "loading"
		}
		return r.CountDisplay
	}
	return "no such row"
}

type r261aHeadless struct {
	t    *testing.T
	ctrl *app.Controller
	core *runtime.Core
}

func newR261aHeadless(t *testing.T) r261aLane {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	s := session.New()
	s.Profile, s.Region, s.Clients = "example-readonly", "us-east-1", demo.NewServiceClients()
	core := runtime.New(s, nil)
	return &r261aHeadless{t, newBlessedController(t, core), core}
}

func (h *r261aHeadless) run(tasks []runtime.TaskRequest) map[string]r261aAnswer {
	h.t.Helper()
	out := map[string]r261aAnswer{}
	for _, req := range tasks {
		if req.Key.Kind != runtime.KindRelatedCheck {
			continue
		}
		ev, err := h.core.ExecuteTaskAt(context.Background(), req, h.core.CaptureDispatch())
		batch, ok := ev.(messages.RelatedCheckBatch)
		if err != nil || !ok {
			h.t.Fatalf("the related checks answered %T, %v", ev, err)
		}
		for _, r := range batch.Results {
			out[r.DefDisplayName] = r261aAnswer{r, batch}
		}
	}
	return out
}

func (h *r261aHeadless) push() []runtime.TaskRequest {
	res := pushDetailResource()
	h.ctrl.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: runtime.ScreenDetail, Context: runtime.ScreenContext{ResourceType: "ec2", ResourceID: res.ID}}})
	h.ctrl.EnsureDetailState(res, "ec2")
	h.ctrl.InitDetailRelatedRows("ec2")
	_, tasks := h.ctrl.BeginDetailWorkload("ec2", res, false, false)
	return tasks
}
func (h *r261aHeadless) open() map[string]r261aAnswer { return h.run(h.push()) }
func (h *r261aHeadless) recheck() map[string]r261aAnswer {
	h.ctrl.Apply(app.Action{Kind: app.ActionOpenYAML})
	_, tasks := h.ctrl.Apply(app.Action{Kind: app.ActionBack})
	return h.run(tasks)
}
func (h *r261aHeadless) refresh() map[string]r261aAnswer {
	_, tasks := h.ctrl.Apply(app.Action{Kind: app.ActionRefresh})
	return h.run(tasks)
}

// deliver hands the answer over in its batch, whose other rows are left out.
func (h *r261aHeadless) deliver(r r261aAnswer) {
	r.batch.Results = []messages.RelatedCheckResult{r.RelatedCheckResult}
	h.ctrl.Handle(r.batch)
}
func (h *r261aHeadless) row(name string) string { return r261aRow(h.ctrl.Snapshot(), name) }
func (h *r261aHeadless) log() string            { return strings.Join(h.ctrl.ErrorHistoryLines(), "\n") }
func (h *r261aHeadless) reopened(name string) string {
	h.push()
	return h.row(name)
}

type r261aTUI struct {
	t *testing.T
	m tui.Model
}

func newR261aTUI(t *testing.T) r261aLane {
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	clients := demo.NewServiceClients()
	m := newBlessedModel(t, "example-readonly", "us-east-1", tui.WithNoCache(true), tui.WithClients(clients))
	m, _ = rootApplyMsg(m, tea.WindowSizeMsg{Width: 160, Height: 40})
	m, _ = rootApplyMsg(m, messages.ClientsReady{Clients: clients, Region: "us-east-1", Gen: 1})
	return &r261aTUI{t, m}
}

func r261aAnswers(cmd tea.Cmd) map[string]r261aAnswer {
	out := map[string]r261aAnswer{}
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			for _, sub := range msg {
				walk(sub)
			}
		case messages.RelatedCheckResult:
			out[msg.DefDisplayName] = r261aAnswer{RelatedCheckResult: msg}
		}
	}
	walk(cmd)
	return out
}

func (h *r261aTUI) send(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	h.m, cmd = rootApplyMsg(h.m, msg)
	return cmd
}
func (h *r261aTUI) push() tea.Cmd {
	res := pushDetailResource()
	return h.send(messages.Navigate{Target: messages.TargetDetail, ResourceType: "ec2", Resource: &res})
}
func (h *r261aTUI) open() map[string]r261aAnswer { return r261aAnswers(h.push()) }
func (h *r261aTUI) recheck() map[string]r261aAnswer {
	if msg := h.send(rootKeyPress("y"))(); msg != nil {
		h.send(msg)
	}
	return r261aAnswers(h.send(rootSpecialKey(tea.KeyEscape)))
}
func (h *r261aTUI) refresh() map[string]r261aAnswer {
	return r261aAnswers(h.send(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}))
}
func (h *r261aTUI) deliver(r r261aAnswer) { h.send(r.RelatedCheckResult) }

// row reads the painted panel, where a failed row has no badge.
func (h *r261aTUI) row(name string) string {
	screen := stripANSI(rootViewContent(h.m))
	_, after, shown := strings.Cut(screen, name)
	if !shown {
		h.t.Fatalf("the panel has no %s row:\n%s", name, screen)
	}
	line, _, _ := strings.Cut(after, "\n")
	if badge := r261aBadge.FindString(line); badge != "" {
		return strings.TrimSpace(badge)
	}
	return "error"
}

// log leaves the detail for the error log, so it is the last thing a test asks.
func (h *r261aTUI) log() string {
	h.send(rootKeyPress("!"))
	return stripANSI(rootViewContent(h.m))
}
func (h *r261aTUI) reopened(name string) string {
	h.push()
	return h.row(name)
}

var r261aBadge = regexp.MustCompile(`^\s*\(\d+\+?\)`)

var r261aLanes = []struct {
	name string
	open func(*testing.T) r261aLane
}{{"terminal", newR261aTUI}, {"web", newR261aHeadless}}

const (
	r261aRolesRow = "IAM Roles"
	r261aSGRow    = "Security Groups"
)

var errR261aRefused = errors.New("operation error EC2: DescribeSecurityGroups, api error RequestLimitExceeded: r261a refused")

// r261aFound answers with n rows of target.
func r261aFound(target string, n int) resource.RelatedCheckResult {
	return resource.KnownRelated(target, []string{"acme-a", "acme-b", "acme-c"}[:n], false)
}

// A re-check runs under the open's own operation, so an answer of the first
// pass can land after the re-check's, for whatever reason it was slow.
func TestR261a_Related_ALateAnswerOfAnEarlierPassIsRefused(t *testing.T) {
	for _, newer := range []struct {
		name   string
		check  func() resource.RelatedCheckResult
		target func(ctx context.Context) error // the prefetch of the target's list
		want   string
	}{
		{"found one", func() resource.RelatedCheckResult { return r261aFound("sg", 1) }, nil, "(1)"},
		{"failed", func() resource.RelatedCheckResult { return awsclient.ReadFailed("sg", errR261aRefused) }, nil, "error"},
		{"panicked", func() resource.RelatedCheckResult { panic("r261a checker") }, nil, "error"},
		{"could not read the target's list", nil, func(ctx context.Context) error {
			if awsclient.DetailPassFromContext(ctx) > 0 {
				return errR261aRefused
			}
			return nil
		}, "error"},
	} {
		for _, lane := range r261aLanes {
			t.Run(lane.name+"/the re-check "+newer.name, func(t *testing.T) {
				if newer.target != nil {
					resource.SetPaginatedForTest("sg", func(ctx context.Context, _ any, _ string) (resource.FetchResult, error) {
						return resource.FetchResult{Resources: []resource.Resource{}, Pagination: &resource.PaginationMeta{}}, newer.target(ctx)
					})
					t.Cleanup(func() { resource.CleanupPaginatedForTest("sg") })
				}
				replaceEC2Related(t, []resource.RelatedDef{{
					TargetType: "sg", DisplayName: r261aSGRow, NeedsTargetCache: newer.target != nil,
					Checker: func(ctx context.Context, _ any, _ resource.Resource, _ resource.ResourceCache) resource.RelatedCheckResult {
						if awsclient.DetailPassFromContext(ctx) == 0 || newer.check == nil {
							return r261aFound("sg", 3)
						}
						return newer.check()
					},
				}})
				h := lane.open(t)
				first := h.open()
				second := h.recheck()
				if len(first) != 1 || len(second) != 1 {
					t.Fatalf("the two passes answered %d and %d rows, want 1 each", len(first), len(second))
				}
				h.deliver(second[r261aSGRow])
				if got := h.row(r261aSGRow); got != newer.want {
					t.Fatalf("after the re-check the row reads %q, want %q", got, newer.want)
				}
				h.deliver(first[r261aSGRow])
				if got := h.row(r261aSGRow); got != newer.want {
					t.Errorf("a late answer of the first pass turned the row into %q, want %q", got, newer.want)
				}
				if got := h.reopened(r261aSGRow); newer.want != "error" && got != newer.want {
					t.Errorf("reopened, the row reads %q, want %q", got, newer.want)
				}
			})
		}
	}
}

// A late failure is no news either: neither the row nor the error log has it.
func TestR261a_Related_ALateFailureIsNotReported(t *testing.T) {
	replaceEC2Related(t, []resource.RelatedDef{{TargetType: "sg", DisplayName: r261aSGRow,
		Checker: func(ctx context.Context, _ any, _ resource.Resource, _ resource.ResourceCache) resource.RelatedCheckResult {
			if awsclient.DetailPassFromContext(ctx) == 0 {
				return awsclient.ReadFailed("sg", errR261aRefused)
			}
			return r261aFound("sg", 1)
		}}})
	for _, lane := range r261aLanes {
		t.Run(lane.name, func(t *testing.T) {
			h := lane.open(t)
			first := h.open()
			h.deliver(h.recheck()[r261aSGRow])
			h.deliver(first[r261aSGRow])
			if got := h.row(r261aSGRow); got != "(1)" {
				t.Errorf("the row reads %q, want the re-check's (1)", got)
			}
			if strings.Contains(h.log(), "r261a refused") {
				t.Errorf("the error log reports a check that a newer one answered: %q", h.log())
			}
		})
	}
}

// The pass is compared row by row: what the re-check has not answered yet, the
// first pass may, and a new operation starts from its own first pass.
func TestR261a_Related_AnEarlierAnswerFillsARowTheRecheckHasNot(t *testing.T) {
	byPass := func(target string) resource.RelatedChecker {
		return func(ctx context.Context, _ any, _ resource.Resource, _ resource.ResourceCache) resource.RelatedCheckResult {
			return r261aFound(target, min(2, int(awsclient.DetailPassFromContext(ctx))+1)) //nolint:gosec // a pass counts a few key presses
		}
	}
	for _, lane := range r261aLanes {
		t.Run(lane.name, func(t *testing.T) {
			replaceEC2Related(t, []resource.RelatedDef{
				{TargetType: "sg", DisplayName: r261aSGRow, Checker: byPass("sg")},
				{TargetType: "role", DisplayName: r261aRolesRow, Checker: byPass("role")},
			})
			h := lane.open(t)
			first, second := h.open(), h.recheck()
			h.deliver(second[r261aSGRow])
			h.deliver(first[r261aRolesRow])
			if got := h.row(r261aRolesRow); got != "(1)" {
				t.Errorf("%s reads %q, want the first pass's (1): nothing newer has answered it", r261aRolesRow, got)
			}
			h.deliver(first[r261aSGRow])
			h.deliver(second[r261aRolesRow])
			for _, name := range []string{r261aSGRow, r261aRolesRow} {
				if got := h.row(name); got != "(2)" {
					t.Errorf("%s reads %q, want the re-check's (2)", name, got)
				}
			}
			fresh := h.refresh()
			h.deliver(second[r261aSGRow])
			h.deliver(fresh[r261aSGRow])
			if got := h.row(r261aSGRow); got != "(1)" {
				t.Errorf("after Ctrl+R %s reads %q, want its own answer (1)", r261aSGRow, got)
			}
		})
	}
}

// ListTables answered and DescribeTable was denied for some of the tables: the
// rows it has are counted and the denial is told.
func TestR261a_Related_ATargetListReadInPartReportsItsError(t *testing.T) {
	for _, denied := range []bool{true, false} {
		for _, lane := range r261aLanes {
			t.Run(fmt.Sprintf("%s/denied %v", lane.name, denied), func(t *testing.T) {
				resource.SetPaginatedForTest("ddb", func(context.Context, any, string) (resource.FetchResult, error) {
					res := resource.FetchResult{Resources: []resource.Resource{{ID: "acme-a", Name: "acme-a", Type: "ddb"}}, Pagination: &resource.PaginationMeta{PageSize: 1, TotalHint: 1}}
					if !denied {
						return res, nil
					}
					return res, awsclient.AggregateFailures("DescribeTable", []awsclient.Failure{awsclient.FailedCall("acme-b", t577Denied("DynamoDB", "DescribeTable", "dynamodb:DescribeTable"))}, 2)
				})
				t.Cleanup(func() { resource.CleanupPaginatedForTest("ddb") })
				replaceEC2Related(t, []resource.RelatedDef{{TargetType: "ddb", DisplayName: "DynamoDB Tables", NeedsTargetCache: true,
					Checker: func(_ context.Context, _ any, _ resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
						entry := cache["ddb"]
						var ids []string
						for _, r := range entry.Resources {
							ids = append(ids, r.ID)
						}
						return resource.KnownRelated("ddb", ids, entry.IsTruncated)
					}}})
				h := lane.open(t)
				h.deliver(h.open()["DynamoDB Tables"])
				if got := h.row("DynamoDB Tables"); !strings.HasPrefix(got, "(1") {
					t.Errorf("the row reads %q, want the one table that was read", got)
				}
				if told := strings.Contains(h.log(), "DescribeTable"); told != denied {
					t.Errorf("denied %v: error log = %q", denied, h.log())
				}
			})
		}
	}
}
