package unit_test

// One open of a detail asks AWS once for one thing, whoever asks: the detail,
// its row check, a related pivot.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"
	cptypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/app"
	"github.com/k2m30/a9s/v3/core/app/apptest"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/session"
)

// t261oneRepeats is every type one open of which may send an equal read twice,
// the one operation that is, and the reason. Two readers of a faulting read
// share one call when they ask at the same time and send two when they do not,
// so the list says what is allowed and not what a run does.
var t261oneRepeats = map[string]struct{ api, reason string }{
	"eks":    {"eks.DescribeNodegroup", "the demo's warn-ng-details-unavailable answers a server fault, which is asked again"},
	"athena": {"athena.GetWorkGroup", "the demo's warn-athena-details-unavailable answers a server fault, which is asked again"},
}

type t261oneBench struct {
	ctrl *app.Controller
	wire *apptest.Wire
}

// t261oneOpen is a session whose clients are the ones a live one has, over the
// demo account, with typ's rows loaded and left at the sweep's cap, so opening
// one also runs its row check.
func t261oneOpen(t *testing.T, typ string, rows []resource.Resource) t261oneBench {
	t.Helper()
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	account := demo.NewServiceClients()
	clients, wire := apptest.NewWire(account)
	clients.SetIdentityStore(session.NewIdentityStore())
	clients.SetIAMPolicies(session.NewPolicyStore())
	clients.SetRuleSets(session.NewRuleSetStore())
	s := session.New()
	s.Profile, s.Region, s.Clients = "example-readonly", "us-east-1", clients
	core := runtime.New(s, nil)
	ctrl := newBlessedController(t, core)
	if resource.FindResourceType(typ) != nil {
		core.ObserveRows(typ, rows, &resource.PaginationMeta{}, session.OriginFetch, false)
		capped := map[string]string{}
		for _, r := range rows {
			capped[r.ID] = awsclient.CheckCap
		}
		s.EnrichmentTruncatedIDs[typ] = capped
	}
	return t261oneBench{ctrl, wire}
}

// run is the workload one operation dispatched, and all it leads to.
func (b t261oneBench) run(t *testing.T, tasks []runtime.TaskRequest) {
	t.Helper()
	for len(tasks) > 0 {
		more, _, _ := b.ctrl.ExecuteOne(context.Background(), tasks[0]) //nolint:errcheck // a refused read is an answer here
		tasks = append(tasks[1:], more...)
	}
}

func (b t261oneBench) open(t *testing.T, typ string, row resource.Resource, refresh bool) {
	t.Helper()
	b.ctrl.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: runtime.ScreenDetail, Context: runtime.ScreenContext{ResourceType: typ, ResourceID: row.ID}}})
	b.ctrl.EnsureDetailState(row, typ)
	_, tasks := b.ctrl.BeginDetailWorkload(typ, row, refresh, false)
	b.run(t, tasks)
}

func TestT261One_AnOpenSendsNoEqualReadTwice(t *testing.T) {
	all := t261Rows(t)
	opened := 0
	for _, td := range append(catalog.All(), catalog.AllChildren()...) {
		typ := td.ShortName
		if resource.GetDetailEnricher(typ) == nil && len(td.Related) == 0 {
			continue
		}
		if len(all[typ]) == 0 {
			t.Errorf("%s: the demo has no row to open", typ)
			continue
		}
		opened++
		t.Run(typ, func(t *testing.T) {
			repeated := map[string]bool{}
			most, first, sends := 0, 0, false
			for i, row := range all[typ] {
				b := t261oneOpen(t, typ, all[typ])
				b.open(t, typ, row, false)
				sent := len(b.wire.Sent())
				most = max(most, sent)
				if i == 0 {
					first = sent
				}
				sends = sends || slices.ContainsFunc(b.wire.Sent(), func(s apptest.Sent) bool { return s.API == t261oneRepeats[typ].api })
				for s, n := range b.wire.Repeated() {
					if s.API == t261oneRepeats[typ].api {
						continue
					}
					repeated[fmt.Sprintf("%s %s × %d", s.API, s.Args, n)] = true
				}
			}
			t.Logf("%s: %d calls for %s, %d at most", typ, first, all[typ][0].ID, most)
			if len(repeated) > 0 {
				lines := slices.Sorted(maps.Keys(repeated))
				t.Errorf("%s: one open sent %d equal reads again:\n  %s", typ, len(lines), strings.Join(lines[:min(len(lines), 6)], "\n  "))
			}
			if listed, ok := t261oneRepeats[typ]; ok && !sends {
				t.Errorf("%s sends no %s (%s): take it off the list", typ, listed.api, listed.reason)
			}
		})
	}
	if opened < 60 {
		t.Fatalf("opened %d types; the walk needs every type with a detail or related defs", opened)
	}
}

// t261oneAnswer answers GetPipeline and ListPipelines as told, and counts the
// calls that reach AWS.
type t261oneAnswer struct {
	awsclient.CodePipelineAPI
	answer func(ctx context.Context, call int, name string) (*codepipeline.GetPipelineOutput, error)
	calls  atomic.Int64
	pages  []string
}

func (f *t261oneAnswer) GetPipeline(ctx context.Context, in *codepipeline.GetPipelineInput, _ ...func(*codepipeline.Options)) (*codepipeline.GetPipelineOutput, error) {
	return f.answer(ctx, int(f.calls.Add(1)), aws.ToString(in.Name))
}

func (f *t261oneAnswer) ListPipelines(_ context.Context, in *codepipeline.ListPipelinesInput, _ ...func(*codepipeline.Options)) (*codepipeline.ListPipelinesOutput, error) {
	f.pages = append(f.pages, aws.ToString(in.NextToken))
	return &codepipeline.ListPipelinesOutput{}, nil
}

func t261onePipeline(name string) *codepipeline.GetPipelineOutput {
	return &codepipeline.GetPipelineOutput{Pipeline: &cptypes.PipelineDeclaration{
		Name:   aws.String(name),
		Stages: []cptypes.StageDeclaration{{Name: aws.String("Source"), Actions: []cptypes.ActionDeclaration{{Configuration: map[string]string{"Branch": "main"}}}}},
	}}
}

func t261oneClient(answer func(ctx context.Context, call int, name string) (*codepipeline.GetPipelineOutput, error)) (awsclient.CodePipelineAPI, *t261oneAnswer) {
	fake := &t261oneAnswer{answer: answer}
	clients, _ := apptest.NewWire(fake)
	return clients.CodePipeline, fake
}

func t261oneGet(ctx context.Context, api awsclient.CodePipelineAPI, name string) (*codepipeline.GetPipelineOutput, error) {
	return api.GetPipeline(ctx, &codepipeline.GetPipelineInput{Name: aws.String(name)})
}

var t261oneInOpen = awsclient.WithDetailOp(context.Background(), 7)

// Nine pivots of a pipeline and its detail read the one pipeline. Ctrl+R, a
// new open and a re-check of the related panel read it again.
func TestT261One_APipelineIsReadOncePerOpenAndAgainOnRefresh(t *testing.T) {
	const typ = "pipeline"
	rows := t261Rows(t)[typ]
	b := t261oneOpen(t, typ, rows)
	reads := func() (n int) {
		for _, s := range b.wire.Sent() {
			if s.API == "codepipeline.GetPipeline" && strings.Contains(s.Args, rows[0].ID) {
				n++
			}
		}
		return n
	}
	b.open(t, typ, rows[0], false)
	if n := reads(); n != 1 {
		t.Errorf("the first open read the pipeline %d times, want 1", n)
	}
	_, tasks := b.ctrl.Apply(app.Action{Kind: app.ActionRefresh})
	b.run(t, tasks)
	if n := reads(); n != 2 {
		t.Errorf("after Ctrl+R the pipeline was read %d times, want 2", n)
	}
	b.run(t, b.ctrl.RecheckDetailRelated(typ, rows[0], true))
	if n := reads(); n != 3 {
		t.Errorf("after a related re-check the pipeline was read %d times, want 3", n)
	}
	_, tasks = b.ctrl.BeginDetailWorkload(typ, rows[0], false, true)
	b.run(t, tasks)
	if n := reads(); n != 4 {
		t.Errorf("after a new open the pipeline was read %d times, want 4", n)
	}
}

// The callers that ask while the read is out wait for it. Each has an answer
// of its own, metadata included.
func TestT261One_AReaderChangesOnlyItsOwnAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, fake := t261oneClient(func(_ context.Context, _ int, name string) (*codepipeline.GetPipelineOutput, error) {
			time.Sleep(time.Second)
			return t261onePipeline(name), nil
		})
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				out, err := t261oneGet(t261oneInOpen, api, "acme-deploy")
				if err != nil || aws.ToString(out.Pipeline.Stages[0].Name) != "Source" || out.Pipeline.Stages[0].Actions[0].Configuration["Branch"] != "main" {
					t.Errorf("answer = %+v, %v: another reader changed it", out, err)
					return
				}
				*out.Pipeline.Stages[0].Name = "changed"
				out.Pipeline.Stages[0].Actions[0].Configuration["Branch"] = "changed"
				out.Pipeline.Stages = append(out.Pipeline.Stages[:0], cptypes.StageDeclaration{Name: aws.String("changed")})
			})
		}
		wg.Wait()
		late, err := t261oneGet(t261oneInOpen, api, "acme-deploy")
		if err != nil || aws.ToString(late.Pipeline.Stages[0].Name) != "Source" {
			t.Errorf("a later reader got %+v, %v", late, err)
		}
		if n := fake.calls.Load(); n != 1 {
			t.Errorf("GetPipeline was sent %d times, want 1", n)
		}
	})
}

// AWS's answer is kept, a refusal included: asked again it would be the same.
// A read that failed is no answer, and the next reader asks again.
func TestT261One_AFailedReadIsAskedAgainAndAnAnswerIsNot(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		sent int64
	}{
		{"throttle", &smithy.GenericAPIError{Code: "ThrottlingException", Message: "Rate exceeded", Fault: smithy.FaultClient}, 2},
		{"server fault", &smithy.GenericAPIError{Code: "InternalFailure", Fault: smithy.FaultServer}, 2},
		{"unclassified fault", &smithy.GenericAPIError{Code: "InternalError"}, 2},
		{"deadline", context.DeadlineExceeded, 2},
		{"denied", &smithy.GenericAPIError{Code: "AccessDeniedException"}, 1},
		{"not there", &cptypes.PipelineNotFoundException{}, 1},
		{"a bucket without a policy", &smithy.GenericAPIError{Code: "NoSuchBucketPolicy"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api, fake := t261oneClient(func(_ context.Context, call int, name string) (*codepipeline.GetPipelineOutput, error) {
				if call == 1 {
					return nil, tc.err
				}
				return t261onePipeline(name), nil
			})
			if _, err := t261oneGet(t261oneInOpen, api, "acme-deploy"); !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			_, err := t261oneGet(t261oneInOpen, api, "acme-deploy")
			if n := fake.calls.Load(); n != tc.sent {
				t.Errorf("sent %d times, want %d", n, tc.sent)
			}
			if kept := tc.sent == 1; kept != errors.Is(err, tc.err) {
				t.Errorf("the second reader's err = %v, kept = %v", err, kept)
			}
		})
	}
}

// Only equal reads of one pass of one open are joined: the page token is part
// of the input, and a list or a background check is of no open.
func TestT261One_WhatIsNotJoined(t *testing.T) {
	ok := func(_ context.Context, _ int, name string) (*codepipeline.GetPipelineOutput, error) {
		return t261onePipeline(name), nil
	}
	api, fake := t261oneClient(ok)
	for _, ctx := range []context.Context{
		context.Background(), context.Background(),
		t261oneInOpen, t261oneInOpen,
		awsclient.WithDetailOp(context.Background(), 8),
		awsclient.WithDetailPass(t261oneInOpen, 1),
	} {
		if _, err := t261oneGet(ctx, api, "acme-deploy"); err != nil {
			t.Fatal(err)
		}
	}
	if n := fake.calls.Load(); n != 5 {
		t.Errorf("GetPipeline was sent %d times, want 5: twice outside an open, once for each pass", n)
	}
	for range 2 {
		for _, token := range []*string{nil, aws.String("page-2"), aws.String("page-3")} {
			if _, err := api.ListPipelines(t261oneInOpen, &codepipeline.ListPipelinesInput{NextToken: token}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if want := []string{"", "page-2", "page-3"}; !slices.Equal(fake.pages, want) {
		t.Errorf("pages sent = %q, want %q", fake.pages, want)
	}
}

// The answers kept have a bound: a read made long before is asked again.
func TestT261One_TheAnswersKeptAreBounded(t *testing.T) {
	api, fake := t261oneClient(func(_ context.Context, _ int, name string) (*codepipeline.GetPipelineOutput, error) {
		return t261onePipeline(name), nil
	})
	const distinct = 2000
	for i := range distinct {
		_, _ = t261oneGet(t261oneInOpen, api, fmt.Sprintf("acme-%d", i)) //nolint:errcheck // counted below
	}
	_, _ = t261oneGet(t261oneInOpen, api, "acme-1999") //nolint:errcheck // same
	if n := fake.calls.Load(); n != distinct {
		t.Errorf("sent %d calls, want %d: the newest answer is kept", n, distinct)
	}
	_, _ = t261oneGet(t261oneInOpen, api, "acme-0") //nolint:errcheck // same
	if n := fake.calls.Load(); n != distinct+1 {
		t.Errorf("sent %d calls, want %d: the oldest answer is still held", n, distinct+1)
	}
}

// A reader whose time runs out, or that panics, ends for itself alone: who
// waits for the same read has the answer.
func TestT261One_AReaderThatGivesUpFailsNobodyElse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, _ := t261oneClient(func(ctx context.Context, call int, name string) (*codepipeline.GetPipelineOutput, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(3 * time.Second):
				if call == 2 {
					panic("a reader's own fault")
				}
				return t261onePipeline(name), nil
			}
		})
		var wg sync.WaitGroup
		read := func(after, limit time.Duration, check func(error)) {
			wg.Go(func() {
				defer func() {
					if r := recover(); r != nil {
						check(fmt.Errorf("panicked: %v", r))
					}
				}()
				time.Sleep(after)
				ctx, cancel := context.WithTimeout(t261oneInOpen, limit)
				defer cancel()
				_, err := t261oneGet(ctx, api, "acme-deploy")
				check(err)
			})
		}
		read(0, time.Second, func(err error) {
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("the first reader's err = %v, want its own deadline", err)
			}
		})
		panicked := 0
		for range 3 {
			read(time.Millisecond, time.Minute, func(err error) {
				if err != nil {
					panicked++
				}
			})
		}
		wg.Wait()
		if panicked != 1 {
			t.Errorf("%d waiting readers failed, want only the one that panicked", panicked)
		}
	})
}

// A joined read takes nothing from the quota: SES lets 1 a second through
// after a burst of 10, and 30 readers of one identity wait for no second one.
func TestT261One_AJoinedReadCostsNoQuota(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stub := &tqStub{latency: 100 * time.Millisecond}
		c := tqClients(stub)
		start := time.Now()
		var wg sync.WaitGroup
		for range 30 {
			wg.Go(func() {
				if _, err := c.SESv2.GetEmailIdentity(t261oneInOpen, &sesv2.GetEmailIdentityInput{EmailIdentity: aws.String("acme-corp.com")}); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if n, took := len(stub.sent(nil)), time.Since(start); n != 1 || took != stub.latency {
			t.Errorf("30 readers sent %d calls in %v, want 1 in %v", n, took, stub.latency)
		}
	})
}
