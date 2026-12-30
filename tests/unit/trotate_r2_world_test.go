// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// The two-account AWS world the round-2 rotation tests run on, and one driver
// per host: the TUI model, the headless controller and the web server. Every
// client is a real SDK client built from a temporary shared config whose
// endpoint is AWS_ENDPOINT_URL, so an account is told from another by the
// SigV4 credential scope each request is signed with
// (Credential=<key>/<date>/<region>/<service>/aws4_request) and a switch is
// the switch the app performs, connect included.
package unit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	costexplorer "github.com/aws/aws-sdk-go-v2/service/costexplorer"
	cetypes "github.com/aws/aws-sdk-go-v2/service/costexplorer/types"

	"github.com/aws/aws-sdk-go-v2/aws"

	"github.com/k2m30/a9s/v3/core/app"
	"github.com/k2m30/a9s/v3/core/config"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/web"
	"github.com/k2m30/a9s/v3/internal/tui"
)

const (
	r2KeyA = "AKIAIOSFODNN7EXAMPLE"
	r2KeyB = "AKIAI44QH8DHBEXAMPLE"

	// A profile whose role_arn names a source_profile that does not exist:
	// loading it fails, so a switch to it never connects.
	r2ProfileBroken  = "example-readonly-broken"
	r2ProfileBroken2 = "example-readonly-broken-2"

	r2InstAUse1 = "i-0a0a0a0a0a0a0a0a1"
	r2InstAEuw1 = "i-0a0a0a0a0a0a0a0a2"
	r2InstBUse1 = "i-0b0b0b0b0b0b0b0b1"
	r2InstBEuw1 = "i-0b0b0b0b0b0b0b0b2"

	r2ArnA = "arn:aws:iam::123456789012:user/rot-user-a"
	r2ArnB = "arn:aws:iam::123456789012:user/rot-user-b"
)

// r2Req is one request; id is the instance a DescribeInstances names, "" for
// a list.
type r2Req struct{ key, region, service, op, id string }

type r2World struct {
	t  *testing.T
	mu sync.Mutex
	// block returns the channel a request waits on, nil for no wait.
	block func(r2Req) <-chan struct{}
	// refuse answers a request with its service's refusal.
	refuse  func(r2Req) bool
	log     []r2Req
	waiting []r2Req
}

var r2Scope = regexp.MustCompile(`Credential=([^/]+)/[^/]+/([^/]+)/([^/]+)/`)

func r2IsEC2List(q r2Req) bool { return q.op == "DescribeInstances" }
func r2IsCosts(q r2Req) bool   { return strings.HasPrefix(q.op, "GetCostAndUsage") }

func (w *r2World) set(block func(r2Req) <-chan struct{}, refuse func(r2Req) bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.block, w.refuse = block, refuse
}

func (w *r2World) seen(list *[]r2Req, pred func(r2Req) bool) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, q := range *list {
		if pred(q) {
			n++
		}
	}
	return n
}

// r2Gate blocks the requests pred names until release is called.
func (w *r2World) gate(pred func(r2Req) bool) (release func()) {
	ch := make(chan struct{})
	w.set(func(q r2Req) <-chan struct{} {
		if pred(q) {
			return ch
		}
		return nil
	}, nil)
	var once sync.Once
	release = func() { once.Do(func() { close(ch) }) }
	w.t.Cleanup(release)
	return release
}

func (w *r2World) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var q r2Req
	if m := r2Scope.FindStringSubmatch(r.Header.Get("Authorization")); m != nil {
		q.key, q.region, q.service = m[1], m[2], m[3]
	}
	target := r.Header.Get("X-Amz-Target")
	form, _ := url.ParseQuery(string(body))
	switch {
	case target != "":
		q.op = target[strings.LastIndex(target, ".")+1:]
	case form.Get("Action") != "":
		q.op = form.Get("Action")
	default:
		q.op = r.Method + " " + r.URL.Path
	}
	q.id = form.Get("InstanceId.1")

	w.mu.Lock()
	w.log = append(w.log, q)
	block, refuse := w.block, w.refuse
	w.mu.Unlock()
	if block != nil {
		if ch := block(q); ch != nil {
			w.mu.Lock()
			w.waiting = append(w.waiting, q)
			w.mu.Unlock()
			select {
			case <-ch:
			case <-r.Context().Done():
				return
			}
		}
	}

	denied := refuse != nil && refuse(q)
	if strings.HasPrefix(target, "AWSInsightsIndexService.") && !denied {
		rw.Header().Set("Content-Type", "application/x-amz-json-1.1")
		switch {
		case r2IsCosts(q):
			_ = json.NewEncoder(rw).Encode(r2CostAndUsage(w.t, q.key, body))
		case q.op == "GetAnomalies":
			_, _ = io.WriteString(rw, `{"Anomalies":[]}`)
		default:
			_, _ = io.WriteString(rw, `{}`)
		}
		return
	}
	if target != "" {
		rw.Header().Set("Content-Type", "application/x-amz-json-1.1")
		rw.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(rw, `{"__type":"AccessDeniedException","message":"not modelled by the rotation world"}`)
		return
	}
	rw.Header().Set("Content-Type", "text/xml")
	switch {
	case denied:
	case r2IsEC2List(q):
		r2DescribeInstances(rw, q, form)
		return
	case q.op == "DescribeInstanceStatus":
		_, _ = io.WriteString(rw, `<DescribeInstanceStatusResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>r</requestId><instanceStatusSet/></DescribeInstanceStatusResponse>`)
		return
	case q.op == "GetCallerIdentity":
		arn := map[string]string{r2KeyA: r2ArnA, r2KeyB: r2ArnB}[q.key]
		_, _ = fmt.Fprintf(rw, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult><Arn>%s</Arn><UserId>AIDACKCEVSQ6C2EXAMPLE</UserId><Account>123456789012</Account></GetCallerIdentityResult><ResponseMetadata><RequestId>r</RequestId></ResponseMetadata></GetCallerIdentityResponse>`, arn)
		return
	}
	rw.WriteHeader(http.StatusForbidden)
	if q.service == "ec2" {
		_, _ = io.WriteString(rw, `<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>not modelled by the rotation world</Message></Error></Errors><RequestID>r</RequestID></Response>`)
		return
	}
	if q.op == "GetCallerIdentity" {
		// No policy can deny this call (AWS STS API Reference,
		// GetCallerIdentity); a deactivated access key fails it.
		_, _ = io.WriteString(rw, `<ErrorResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><Error><Type>Sender</Type><Code>InvalidClientTokenId</Code><Message>The security token included in the request is invalid.</Message></Error><RequestId>r</RequestId></ErrorResponse>`)
		return
	}
	_, _ = io.WriteString(rw, `<ErrorResponse><Error><Type>Sender</Type><Code>AccessDenied</Code><Message>not modelled by the rotation world</Message></Error><RequestId>r</RequestId></ErrorResponse>`)
}

// r2DescribeInstances returns the (account, Region)'s one instance. A lookup
// by an ID the Region does not hold is InvalidInstanceID.NotFound (Amazon EC2
// API Reference, "Error codes").
func r2DescribeInstances(rw http.ResponseWriter, q r2Req, form url.Values) {
	inst := map[[2]string][2]string{
		{r2KeyA, rotRegion1}: {r2InstAUse1, "rot-a-use1"},
		{r2KeyA, rotRegion2}: {r2InstAEuw1, "rot-a-euw1"},
		{r2KeyB, rotRegion1}: {r2InstBUse1, "rot-b-use1"},
		{r2KeyB, rotRegion2}: {r2InstBEuw1, "rot-b-euw1"},
	}[[2]string{q.key, q.region}]
	if id := form.Get("InstanceId.1"); id != "" && id != inst[0] {
		rw.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(rw, `<Response><Errors><Error><Code>InvalidInstanceID.NotFound</Code><Message>The instance ID '%s' does not exist</Message></Error></Errors><RequestID>r</RequestID></Response>`, id)
		return
	}
	_, _ = fmt.Fprintf(rw, `<DescribeInstancesResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>r</requestId><reservationSet><item><reservationId>r-0a0a0a0a0a0a0a0a1</reservationId><ownerId>123456789012</ownerId><instancesSet><item><instanceId>%s</instanceId><instanceType>t3.micro</instanceType><instanceState><code>16</code><name>running</name></instanceState><tagSet><item><key>Name</key><value>%s</value></item></tagSet></item></instancesSet></item></reservationSet></DescribeInstancesResponse>`, inst[0], inst[1])
}

// r2CostAndUsage is rotCE's answer on the wire.
func r2CostAndUsage(t *testing.T, key string, body []byte) map[string]any {
	var in struct {
		TimePeriod  struct{ Start, End string }
		Granularity string
		GroupBy     []struct{ Type, Key string }
		Metrics     []string
	}
	if err := json.Unmarshal(body, &in); err != nil {
		t.Errorf("decoding GetCostAndUsage: %v", err)
	}
	var groupBy []cetypes.GroupDefinition
	for _, g := range in.GroupBy {
		groupBy = append(groupBy, cetypes.GroupDefinition{Key: aws.String(g.Key)})
	}
	ce := &rotCE{service: map[string]string{r2KeyA: rotServiceA, r2KeyB: rotServiceB}[key]}
	out, _ := ce.GetCostAndUsage(context.Background(), &costexplorer.GetCostAndUsageInput{
		TimePeriod:  &cetypes.DateInterval{Start: aws.String(in.TimePeriod.Start), End: aws.String(in.TimePeriod.End)},
		Granularity: cetypes.Granularity(in.Granularity),
		GroupBy:     groupBy,
		Metrics:     in.Metrics,
	})
	var results []any
	for _, r := range out.ResultsByTime {
		metrics := map[string]any{}
		for name, v := range r.Groups[0].Metrics {
			metrics[name] = map[string]string{"Amount": aws.ToString(v.Amount), "Unit": aws.ToString(v.Unit)}
		}
		results = append(results, map[string]any{
			"TimePeriod": map[string]string{"Start": aws.ToString(r.TimePeriod.Start), "End": aws.ToString(r.TimePeriod.End)},
			"Total":      map[string]any{},
			"Groups":     []any{map[string]any{"Keys": r.Groups[0].Keys, "Metrics": metrics}},
			"Estimated":  false,
		})
	}
	return map[string]any{"ResultsByTime": results}
}

// newR2World starts the world and points the process's AWS config and the a9s
// home at temporary directories.
func newR2World(t *testing.T) *r2World {
	t.Helper()
	w := &r2World{t: t}
	srv := httptest.NewServer(w)
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	cfg, creds := filepath.Join(dir, "config"), filepath.Join(dir, "credentials")
	cfgText := fmt.Sprintf("[profile %s]\nregion = %s\n\n[profile %s]\nregion = %s\n", rotProfileA, rotRegion1, rotProfileB, rotRegion1)
	for _, p := range []string{r2ProfileBroken, r2ProfileBroken2} {
		cfgText += fmt.Sprintf("\n[profile %s]\nregion = %s\nrole_arn = arn:aws:iam::123456789012:role/example\nsource_profile = example-absent\n", p, rotRegion1)
	}
	credsText := fmt.Sprintf(
		"[%s]\naws_access_key_id = %s\naws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY\n\n[%s]\naws_access_key_id = %s\naws_secret_access_key = je7MtGbClwBF/2Zp9Utk/h3yCo8nvbEXAMPLEKEY\n",
		rotProfileA, r2KeyA, rotProfileB, r2KeyB)
	for path, text := range map[string]string{cfg: cfgText, creds: credsText} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []string{"AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_ROLE_ARN", "AWS_WEB_IDENTITY_TOKEN_FILE"} {
		t.Setenv(k, "")
	}
	t.Setenv("AWS_CONFIG_FILE", cfg)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", creds)
	t.Setenv("AWS_ENDPOINT_URL", srv.URL)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("A9S_CONFIG_FOLDER", filepath.Join(dir, "a9s"))
	return w
}

// r2FilesHolding lists the files under the a9s home whose path contains
// pathPart and whose text contains any of needles.
func r2FilesHolding(t *testing.T, pathPart string, needles ...string) []string {
	t.Helper()
	root := os.Getenv("A9S_CONFIG_FOLDER")
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.Contains(path, pathPart) {
			return err
		}
		raw, err := os.ReadFile(path) //nolint:gosec // a file under the test's own temporary home
		if err != nil {
			return err
		}
		for _, n := range needles {
			if strings.Contains(string(raw), n) {
				out = append(out, strings.TrimPrefix(path, root)+" holds "+n)
			}
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return out
}

// r2Host is the TUI or the headless controller, driven through the same
// operator steps. hold keeps the connect of the next switches unanswered.
type r2Host interface {
	list(rt string)
	costs()
	identity()
	help()
	back()
	refresh()
	pivot(digit int)
	profile(name string)
	region(name string)
	// hold leaves the connects of later switches pending; connect runs the
	// newest pending one and everything that follows from it.
	hold()
	connect()
	// late keeps the results of the reads started from now on undelivered
	// until deliver.
	late()
	deliver()
	screen() string
	close()
}

var r2Hosts = []struct {
	name string
	open func(t *testing.T, profile string, noCache bool) r2Host
}{
	{"tui", func(t *testing.T, p string, nc bool) r2Host { return newR2TUI(t, p, nc) }},
	{"headless", func(t *testing.T, p string, nc bool) r2Host { return newR2Headless(t, p, nc) }},
}

type r2TUI struct {
	t       *testing.T
	m       tui.Model
	holding bool
	lating  bool
	pending []tea.Msg
	lateMsg []tea.Msg
}

func newR2TUI(t *testing.T, profile string, noCache bool) *r2TUI {
	t.Helper()
	h := &r2TUI{t: t, m: newBlessedModel(t, profile, rotRegion1, tui.WithNoCache(noCache))}
	h.send(tea.WindowSizeMsg{Width: 200, Height: 120})
	h.drain(h.m.Init())
	return h
}

func (h *r2TUI) send(msg tea.Msg) {
	h.t.Helper()
	var cmd tea.Cmd
	h.m, cmd = rootApplyMsg(h.m, msg)
	h.drain(cmd)
}

// drain runs cmd and everything that follows from it. Messages of the UI
// widgets (spinner, cursor blink) and the flash timer are not delivered.
func (h *r2TUI) drain(cmd tea.Cmd) {
	h.t.Helper()
	queue := []tea.Cmd{cmd}
	for n := 0; len(queue) > 0; n++ {
		if n > 5000 {
			h.t.Fatal("the TUI's commands did not quiesce")
		}
		next := queue[0]
		queue = queue[1:]
		if next == nil {
			continue
		}
		msg := next()
		if batch, ok := msg.(tea.BatchMsg); ok {
			queue = append(slices.Clone(batch), queue...)
			continue
		}
		if msg == nil || !strings.Contains(reflect.TypeOf(msg).PkgPath(), "a9s") {
			continue
		}
		switch msg.(type) {
		case messages.ClearFlash:
			continue
		case messages.ClientsReady:
			if h.holding {
				h.pending = append(h.pending, msg)
				continue
			}
		case messages.ResourcesLoaded, messages.CostsLoaded, messages.IdentityLoaded, messages.IdentityError, messages.APIError, messages.Navigate, messages.ByIDFetchFailed:
			if h.lating {
				h.lateMsg = append(h.lateMsg, msg)
				continue
			}
		}
		var follow tea.Cmd
		h.m, follow = rootApplyMsg(h.m, msg)
		queue = append(queue, follow)
	}
}

func (h *r2TUI) list(rt string) {
	h.send(messages.Navigate{Target: messages.TargetResourceList, ResourceType: rt})
}
func (h *r2TUI) costs()      { h.send(messages.Navigate{Target: messages.TargetCosts}) }
func (h *r2TUI) identity()   { h.send(rootKeyPress("i")) }
func (h *r2TUI) help()       { h.send(messages.Navigate{Target: messages.TargetHelp}) }
func (h *r2TUI) back()       { h.send(rootSpecialKey(tea.KeyEscape)) }
func (h *r2TUI) refresh()    { h.send(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl}) }
func (h *r2TUI) pivot(d int) { h.send(rootKeyPress(fmt.Sprint(d))) }

func (h *r2TUI) profile(name string) { h.send(messages.ProfileSelected{Profile: name}) }
func (h *r2TUI) region(name string)  { h.send(messages.RegionSelected{Region: name}) }
func (h *r2TUI) hold()               { h.holding = true }
func (h *r2TUI) connect() {
	h.t.Helper()
	if len(h.pending) == 0 {
		h.t.Fatal("no connect is pending")
	}
	h.holding = false
	msgs := h.pending
	h.pending = nil
	h.send(msgs[len(msgs)-1])
	for _, stale := range msgs[:len(msgs)-1] {
		h.send(stale)
	}
}
func (h *r2TUI) late() { h.lating = true }
func (h *r2TUI) deliver() {
	h.lating = false
	msgs := h.lateMsg
	h.lateMsg = nil
	for _, m := range msgs {
		h.send(m)
	}
}
func (h *r2TUI) screen() string { return stripANSI(rootViewContent(h.m)) }
func (h *r2TUI) close()         { h.m.CloseController() }

type r2Headless struct {
	t       *testing.T
	core    *runtime.Core
	ctrl    *app.Controller
	holding bool
	lating  bool
	pending []runtime.TaskRequest
	lateEv  []messages.Event
}

func newR2Headless(t *testing.T, profile string, noCache bool) *r2Headless {
	t.Helper()
	core := runtime.Bootstrap(profile, rotRegion1, resource.AllResourceTypes())
	core.SetNoCache(noCache)
	h := &r2Headless{t: t, core: core, ctrl: newBlessedController(t, core)}
	h.ctrl.SetUIMode("web")
	h.drain(h.ctrl.BootstrapLive(profile, rotRegion1))
	return h
}

func (h *r2Headless) apply(a app.Action) {
	_, tasks := h.ctrl.Apply(a)
	h.drain(tasks)
}

func (h *r2Headless) drain(tasks []runtime.TaskRequest) {
	h.t.Helper()
	for n := 0; len(tasks) > 0; n++ {
		if n > 5000 {
			h.t.Fatal("the controller's tasks did not quiesce")
		}
		req := tasks[0]
		tasks = tasks[1:]
		kind := req.Key.Kind
		if h.holding && kind == runtime.TaskKindConnect {
			h.pending = append(h.pending, req)
			continue
		}
		if h.lating && (kind == runtime.KindFetchResources || kind == runtime.KindFetchCosts || kind == runtime.TaskKindFetchIdentity) {
			snap := h.core.CaptureDispatch()
			if req.Snap != nil {
				snap = *req.Snap
			}
			ev, err := h.core.ExecuteTaskAt(context.Background(), req, snap)
			if err == nil && ev != nil {
				h.lateEv = append(h.lateEv, ev)
			}
			continue
		}
		follow, _, _ := h.ctrl.ExecuteOne(context.Background(), req) //nolint:dogsled,errcheck // a renderer-only task has no headless result
		tasks = append(tasks, follow...)
	}
}

func (h *r2Headless) list(rt string) { h.apply(app.Action{Kind: app.ActionCommand, Arg: rt}) }
func (h *r2Headless) costs()         { h.apply(app.Action{Kind: app.ActionCommand, Arg: "costs"}) }
func (h *r2Headless) identity()      { h.apply(app.Action{Kind: app.ActionOpenIdentity}) }
func (h *r2Headless) help()          { h.apply(app.Action{Kind: app.ActionOpenHelp}) }
func (h *r2Headless) back()          { h.apply(app.Action{Kind: app.ActionBack}) }
func (h *r2Headless) refresh()       { h.apply(app.Action{Kind: app.ActionRefresh}) }
func (h *r2Headless) pivot(d int)    { h.apply(app.Action{Kind: app.ActionCostPivot, N: d}) }
func (h *r2Headless) profile(n string) {
	h.apply(app.Action{Kind: app.ActionSelectProfile, Arg: n})
}
func (h *r2Headless) region(n string) { h.apply(app.Action{Kind: app.ActionSelectRegion, Arg: n}) }
func (h *r2Headless) hold()           { h.holding = true }
func (h *r2Headless) connect() {
	h.t.Helper()
	if len(h.pending) == 0 {
		h.t.Fatal("no connect is pending")
	}
	h.holding = false
	tasks := h.pending
	h.pending = nil
	h.drain([]runtime.TaskRequest{tasks[len(tasks)-1]})
	h.drain(tasks[:len(tasks)-1])
}
func (h *r2Headless) late() { h.lating = true }
func (h *r2Headless) deliver() {
	h.lating = false
	evs := h.lateEv
	h.lateEv = nil
	for _, ev := range evs {
		_, tasks := h.ctrl.Handle(ev)
		h.drain(tasks)
	}
}
func (h *r2Headless) screen() string {
	raw, err := json.Marshal(h.ctrl.Snapshot())
	if err != nil {
		h.t.Fatal(err)
	}
	return string(raw)
}
func (h *r2Headless) close() { h.ctrl.Close() }

func r2Shows(t *testing.T, h r2Host, when, want string) {
	t.Helper()
	if s := h.screen(); !strings.Contains(s, want) {
		t.Errorf("%s: the screen does not show %q:\n%s", when, want, r2Clip(s))
	}
}

func r2Hides(t *testing.T, h r2Host, when string, unwanted ...string) {
	t.Helper()
	s := h.screen()
	for _, u := range unwanted {
		if strings.Contains(s, u) {
			t.Errorf("%s: the screen shows %q:\n%s", when, u, r2Clip(s))
		}
	}
}

func r2Clip(s string) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Trim(l, " │") != "" {
			lines = append(lines, strings.TrimRight(l, " "))
		}
	}
	s = strings.Join(lines, "\n")
	if len(s) > 1500 {
		s = s[:1500] + "…"
	}
	return s
}

// r2Web is one browser session of a real web server.
type r2Web struct {
	t      *testing.T
	base   string
	token  string
	client *http.Client
}

func newR2Web(t *testing.T, profile string, noCache bool) *r2Web {
	t.Helper()
	token, err := web.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	srv := web.NewServer(profile, rotRegion1, "", "127.0.0.1:0", token, false, noCache, false, config.SharedDefaultConfig(), "")
	ctx, cancel := context.WithCancel(context.Background())
	ready, served := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(served)
		_ = srv.ListenAndServe(ctx, ready)
	}()
	t.Cleanup(func() {
		cancel()
		<-served
	})
	select {
	case <-ready:
	case <-served:
		t.Fatal("the web server did not start")
	}
	jar, _ := cookiejar.New(nil)
	w := &r2Web{t: t, base: "http://" + srv.Addr(), token: token, client: &http.Client{Timeout: 60 * time.Second, Jar: jar}}
	w.do(http.MethodGet, "/", nil)
	return w
}

func (w *r2Web) do(method, path string, body []byte) string {
	w.t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), method, w.base+path, bytes.NewReader(body))
	req.Header.Set("X-A9S-Token", w.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.client.Do(req)
	if err != nil {
		w.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close() //nolint:errcheck // a read body
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		w.t.Fatalf("%s %s answered %d: %s", method, path, resp.StatusCode, raw)
	}
	return string(raw)
}

func (w *r2Web) action(kind app.ActionKind, arg string) string {
	w.t.Helper()
	raw, _ := json.Marshal(app.Action{Kind: kind, Arg: arg})
	return w.do(http.MethodPost, "/action", raw)
}

func (w *r2Web) body() string { return w.do(http.MethodGet, "/body", nil) }

func (w *r2Web) state() app.ViewState {
	w.t.Helper()
	var vs app.ViewState
	if err := json.Unmarshal([]byte(w.do(http.MethodGet, "/state", nil)), &vs); err != nil {
		w.t.Fatal(err)
	}
	return vs
}

func r2Eventually(d time.Duration, ok func() bool) bool {
	for deadline := time.Now().Add(d); ; time.Sleep(20 * time.Millisecond) {
		if ok() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

func (w *r2Web) waitBody(d time.Duration, want string) bool {
	return r2Eventually(d, func() bool { return strings.Contains(w.body(), want) })
}

// waitRead waits until the screen shows want and no read is in progress on it.
func (w *r2Web) waitRead(d time.Duration, want string) bool {
	return r2Eventually(d, func() bool {
		body := w.body()
		return strings.Contains(body, want) && !strings.Contains(body, "list-loading")
	})
}
