package unit

// A profile or Region switch ends what the open detail was reading: the old
// account is asked nothing more.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/aws/aws-sdk-go-v2/service/ec2"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/internal/tui"
)

// r261aHold keeps every read made through it out until its caller's context
// ends or the test does.
type r261aHold struct {
	stop chan struct{}

	mu            sync.Mutex
	switched      bool
	out           int // reads not ended
	begun, latest int // reads begun, and begun live after the switch
	changed       chan struct{}
}

func newR261aHold(t *testing.T) *r261aHold {
	h := &r261aHold{stop: make(chan struct{}), changed: make(chan struct{}, 1000)}
	t.Cleanup(h.release)
	return h
}

func (h *r261aHold) release() {
	h.mu.Lock()
	defer h.mu.Unlock()
	select {
	case <-h.stop:
	default:
		close(h.stop)
	}
}

func (h *r261aHold) note(f func()) {
	h.mu.Lock()
	f()
	h.mu.Unlock()
	select {
	case h.changed <- struct{}{}:
	default:
	}
}

func (h *r261aHold) read(ctx context.Context) {
	h.note(func() {
		h.out++
		h.begun++
		if h.switched && ctx.Err() == nil {
			h.latest++
		}
	})
	select {
	case <-ctx.Done():
		h.note(func() { h.out-- })
	case <-h.stop:
	}
}

// until waits for ok, which is called with the hold locked.
func (h *r261aHold) until(limit time.Duration, ok func() bool) bool {
	end := time.After(limit)
	for {
		h.mu.Lock()
		done := ok()
		h.mu.Unlock()
		if done {
			return true
		}
		select {
		case <-h.changed:
		case <-end:
			return false
		}
	}
}

func (h *r261aHold) defs(n int) []resource.RelatedDef {
	var defs []resource.RelatedDef
	for i := range n {
		defs = append(defs, resource.RelatedDef{TargetType: "sg", DisplayName: fmt.Sprintf("r261a %d", i),
			Checker: func(ctx context.Context, _ any, _ resource.Resource, _ resource.ResourceCache) resource.RelatedCheckResult {
				h.read(ctx)
				return resource.ProvenZero("sg", "held")
			}})
	}
	return defs
}

const r261aEnds = time.Second

// wantEnded fails unless every read out at the switch ends and none begins for
// the old pair afterwards.
func (h *r261aHold) wantEnded(t *testing.T) {
	t.Helper()
	if !h.until(r261aEnds, func() bool { return h.out == 0 }) {
		h.mu.Lock()
		t.Errorf("%d reads of the old pair were still out %v after the switch", h.out, r261aEnds)
		h.mu.Unlock()
	}
	// The reads queued behind them get their turn now.
	if h.until(100*time.Millisecond, func() bool { return h.latest > 0 }) {
		t.Error("a read queued for the old pair was begun after the switch")
	}
}

type r261aHeldEC2 struct {
	awsclient.EC2API
	hold *r261aHold
}

func (f *r261aHeldEC2) DescribeInstanceAttribute(ctx context.Context, _ *ec2.DescribeInstanceAttributeInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstanceAttributeOutput, error) {
	f.hold.read(ctx)
	return nil, context.Cause(ctx)
}

func TestR261a_Switch_EndsTheOpenDetailsReads_TUI(t *testing.T) {
	for name, to := range map[string]tea.Msg{
		"profile": messages.ProfileSelected{Profile: "example-readonly-b"},
		"region":  messages.RegionSelected{Region: "eu-west-1"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
			hold := newR261aHold(t)
			replaceEC2Related(t, hold.defs(runtime.MaxConcurrentProbes+2))
			clients := demo.NewServiceClients()
			row, err := awsclient.FirstPage(t.Context(), clients, "ec2")
			if err != nil || len(row.Resources) == 0 {
				t.Fatalf("listing instances: %v", err)
			}
			clients.EC2 = &r261aHeldEC2{clients.EC2, hold}
			m := newBlessedModel(t, "example-readonly", "us-east-1", tui.WithNoCache(true))
			m, _ = rootApplyMsg(m, tea.WindowSizeMsg{Width: 120, Height: 40})
			m, _ = rootApplyMsg(m, messages.ClientsReady{Clients: clients, Region: "us-east-1", Gen: 1})
			m, cmd := rootApplyMsg(m, messages.Navigate{Target: messages.TargetDetail, ResourceType: "ec2", Resource: &row.Resources[0]})
			wait := startBatch(cmd)
			defer wait()
			defer hold.release()
			if !hold.until(5*time.Second, func() bool { return hold.out == runtime.MaxConcurrentProbes+1 }) {
				t.Fatalf("precondition: %d reads are out, want the detail's and %d related checks", hold.begun, runtime.MaxConcurrentProbes)
			}
			hold.note(func() { hold.switched = true })
			_, _ = rootApplyMsg(m, to)
			hold.wantEnded(t)
		})
	}
}

// r261aFront stands before the two-account world and holds the detail read of
// an instance while held is set.
func r261aFront(t *testing.T, world *r2World, hold *r261aHold, held bool) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if held && strings.Contains(string(body), "Action=DescribeInstanceAttribute") {
			hold.read(r.Context())
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		world.ServeHTTP(rw, r)
	}))
	t.Cleanup(srv.Close)
	t.Setenv("AWS_ENDPOINT_URL", srv.URL)
}

func TestR261a_Switch_EndsTheOpenDetailsReads_Web(t *testing.T) {
	for _, sw := range []struct {
		name, to, shows string
		kind            app.ActionKind
	}{
		{"profile", rotProfileB, r2InstBUse1, app.ActionSelectProfile},
		{"region", rotRegion2, r2InstAEuw1, app.ActionSelectRegion},
	} {
		for read, out := range map[string]int{"detail read": 1, "related check": runtime.MaxConcurrentProbes} {
			t.Run(sw.name+"/"+read, func(t *testing.T) {
				hold := newR261aHold(t)
				r261aFront(t, newR2World(t), hold, read == "detail read")
				replaceEC2Related(t, hold.defs(runtime.MaxConcurrentProbes+2))
				// The background check of the instances reads the same
				// attribute, for either pair.
				awsclient.SetWave2EnricherForTest(t, "ec2", awsclient.IssueEnricher{Signals: awsclient.CannedSignalsForTest(
					func(context.Context, *awsclient.ServiceClients, []resource.Resource, resource.ResourceCache) (awsclient.IssueEnricherResult, error) {
						return awsclient.IssueEnricherResult{}, nil
					})})
				w := newR2Web(t, rotProfileA, true)
				w.action(app.ActionCommand, "ec2")
				if !w.waitBody(r2Settle, r2InstAUse1) {
					t.Fatalf("precondition: the list never showed %s", r2InstAUse1)
				}
				w.action(app.ActionSelect, "")
				if !hold.until(5*time.Second, func() bool { return hold.out == out }) {
					t.Fatalf("precondition: opening the instance left %d of %d held: %s", hold.out, out, read)
				}
				hold.note(func() { hold.switched = true })
				w.action(sw.kind, sw.to)
				hold.wantEnded(t)

				// The new pair's own reads run.
				if !w.waitBody(r2Settle, sw.shows) {
					t.Fatalf("after the switch the list never showed %s", sw.shows)
				}
				w.action(app.ActionSelect, "")
				if !hold.until(5*time.Second, func() bool { return hold.latest > 0 }) {
					t.Errorf("after the switch an opened instance's %s never ran", read)
				}
				hold.release()
			})
		}
	}
}
