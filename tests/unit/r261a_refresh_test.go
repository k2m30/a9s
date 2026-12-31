package unit_test

// An open detail keeps what is known: a detail read starts from the row as the
// list returned it, and its answer replaces only what the previous detail read
// added.

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/transfer"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/config"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/session"
)

// r261aTree is every demo row by type, as listed and as its detail read
// returns it; the walk that collects them is made once.
var r261aTree struct {
	once             sync.Once
	listed, enriched map[string][]resource.Resource
}

func r261aRows(t *testing.T) map[string][]resource.Resource {
	t.Helper()
	r261aTree.once.Do(func() {
		rows, enriched, _ := t9bDevTreeRowsEnriched(t)
		r261aTree.listed, r261aTree.enriched = map[string][]resource.Resource{}, map[string][]resource.Resource{}
		for i, r := range rows {
			to := r261aTree.listed
			if enriched[i] {
				to = r261aTree.enriched
			}
			to[r.typ] = append(to[r.typ], r.res)
		}
	})
	return r261aTree.listed
}

// r261aDetail is the open detail of one listed row in a session of its own,
// whose detail reads run when the test says so.
type r261aDetail struct {
	t261Page
	row  resource.Resource
	sess *session.Session
	core *runtime.Core
}

// r261aCol is a column of the detail that a background check writes.
const r261aCol = "r261a_checked"

func r261aOpen(t *testing.T, typ string, row resource.Resource, clients *awsclient.ServiceClients, extra ...string) r261aDetail {
	t.Helper()
	t.Setenv("A9S_CONFIG_FOLDER", t.TempDir())
	s := session.New()
	s.Profile, s.Region, s.Clients = "example-readonly", "us-east-1", clients
	core := runtime.New(s, nil)
	c := newBlessedController(t, core)
	cfg, _ := t261View(typ, extra...)
	def := cfg.Views[typ]
	def.Detail = append(def.Detail, config.DetailField{Key: r261aCol})
	cfg.Views[typ] = def
	c.SetViewConfig(cfg)
	c.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{ID: runtime.ScreenDetail, Context: runtime.ScreenContext{ResourceType: typ, ResourceID: row.ID}}})
	c.EnsureDetailState(row, typ)
	return r261aDetail{t261Page{c, typ, row.ID}, row, s, core}
}

func r261aRead(tasks []runtime.TaskRequest) []runtime.TaskRequest {
	return slices.DeleteFunc(slices.Clone(tasks), func(r runtime.TaskRequest) bool { return r.Key.Kind != runtime.KindEnrichDetail })
}

// open and refresh return the detail read they start, not yet made.
func (d r261aDetail) open() []runtime.TaskRequest {
	_, tasks := d.ctrl.BeginDetailWorkload(d.typ, d.row, false, false)
	return r261aRead(tasks)
}

func (d r261aDetail) refresh() []runtime.TaskRequest {
	_, tasks := d.ctrl.Apply(app.Action{Kind: app.ActionRefresh})
	return r261aRead(tasks)
}

func (d r261aDetail) answer(t *testing.T, tasks []runtime.TaskRequest) {
	t.Helper()
	if len(tasks) != 1 {
		t.Fatalf("%s: %d detail reads were started, want 1", d.typ, len(tasks))
	}
	if _, handled, err := d.ctrl.ExecuteOne(context.Background(), tasks[0]); err != nil || !handled {
		t.Fatalf("%s: the detail read was not handled: %v", d.typ, err)
	}
}

// attention is what each row of the Attention block says.
func (d r261aDetail) attention() []string {
	var out []string
	for _, f := range d.ctrl.Snapshot().Body.Detail.Fields {
		if f.Path == "Attention" && f.IsSubField {
			out = append(out, f.Value)
		}
	}
	return out
}

func r261aCount(lines []string, part string) (n int) {
	for _, l := range lines {
		if strings.Contains(strings.ToLower(l), strings.ToLower(part)) {
			n++
		}
	}
	return n
}

var r261aLanded = domain.Finding{Code: "r261a.landed", Phrase: "r261a landed finding", Severity: domain.SevWarn}

// sweep is a background check's answer for the row: with a finding, its
// attention row and a column it writes, or with nothing found.
func (d r261aDetail) sweep(found bool) {
	f := r261aLanded
	f.Source = "wave2:" + d.typ
	patch := runtime.PatchDetail{
		ResourceType:       d.typ,
		ResourceID:         d.id,
		FieldUpdates:       map[string]map[string]string{d.id: {r261aCol: "found clean"}},
		EnrichmentFindings: map[string][]domain.Finding{d.id: nil},
	}
	if found {
		patch.FieldUpdates[d.id][r261aCol] = "found open"
		patch.EnrichmentFindings[d.id] = []domain.Finding{f}
		patch.EnrichmentAttentionDetails = map[string]map[domain.FindingCode]domain.AttentionDetail{
			d.id: {f.Code: {Rows: []domain.DetailRow{{Label: "Statement", Value: "r261a-public-statement"}}}},
		}
	}
	d.ctrl.ApplyIntents([]runtime.UIIntent{patch})
}

func (d r261aDetail) wantSweep(t *testing.T, when string, found bool) {
	t.Helper()
	want, col := 0, "found clean"
	if found {
		want, col = 1, "found open"
	}
	block := d.attention()
	if n := r261aCount(block, r261aLanded.Phrase); n != want {
		t.Errorf("%s: the finding is shown %d times, want %d:\n  %s", when, n, want, strings.Join(block, "\n  "))
	}
	if n := r261aCount(block, "r261a-public-statement"); n != want {
		t.Errorf("%s: the finding's supporting row is shown %d times, want %d", when, n, want)
	}
	if got := d.value(t, r261aCol); got != col {
		t.Errorf("%s: the column the check wrote reads %q, want %q", when, got, col)
	}
}

// Every type whose detail is read on open and whose rows a background check
// judges: the two run side by side and either can answer first.
func TestR261a_Refresh_KeepsWhatTheBackgroundCheckFound(t *testing.T) {
	rows := r261aRows(t)
	walked := 0
	for _, td := range t261AllTypes() {
		if _, checked := awsclient.Wave2EnricherFor(td.ShortName); td.DetailEnrich == nil || !checked {
			continue
		}
		i := slices.IndexFunc(rows[td.ShortName], func(r resource.Resource) bool { return r.RawStruct != nil })
		if i < 0 {
			t.Errorf("%s: the demo has no row with details", td.ShortName)
			continue
		}
		walked++
		row := rows[td.ShortName][i]
		t.Run(td.ShortName, func(t *testing.T) {
			d := r261aOpen(t, td.ShortName, row, demo.NewServiceClients())
			read := d.open()
			d.sweep(true)
			d.wantSweep(t, "before the detail answered", true)
			d.answer(t, read)
			d.wantSweep(t, "after the detail answered", true)
			d.answer(t, d.refresh())
			d.wantSweep(t, "after Ctrl+R", true)

			read = d.refresh()
			d.sweep(false)
			d.answer(t, read)
			d.wantSweep(t, "after the check cleared it during a refresh", false)
			d.answer(t, d.refresh())
			d.wantSweep(t, "after one more Ctrl+R", false)

			// The list row itself carries the finding of an earlier check.
			marked := row
			f := r261aLanded
			f.Source = "wave2:" + td.ShortName
			marked.Findings = append(slices.Clone(row.Findings), f)
			marked.AttentionDetails = maps.Clone(row.AttentionDetails)
			if marked.AttentionDetails == nil {
				marked.AttentionDetails = map[domain.FindingCode]domain.AttentionDetail{}
			}
			marked.AttentionDetails[f.Code] = domain.AttentionDetail{Rows: []domain.DetailRow{{Label: "Statement", Value: "r261a-public-statement"}}}
			marked.Fields = maps.Clone(row.Fields)
			marked.Fields[r261aCol] = "found open"
			d = r261aOpen(t, td.ShortName, marked, demo.NewServiceClients())
			d.answer(t, d.open())
			d.wantSweep(t, "opened from a row with the finding", true)
			d.sweep(false)
			d.wantSweep(t, "after the check cleared the listed finding", false)
			d.answer(t, d.refresh())
			d.wantSweep(t, "after Ctrl+R on a cleared listed finding", false)
		})
	}
	if walked < 30 {
		t.Fatalf("walked %d types, want every one with a detail read and a background check", walked)
	}
}

// Whatever a refresh could not read says the same as an open that could not
// read it: a value of the earlier read is not the value now.
func TestR261a_Refresh_AFailedReadShowsNoEarlierValue(t *testing.T) {
	rows := r261aRows(t)
	refused := map[string]bool{}
	for _, td := range t261AllTypes() {
		if td.DetailEnrich == nil {
			continue
		}
		t.Run(td.ShortName, func(t *testing.T) {
			// For each operation, the demo row whose reads fill the most rows.
			type witness struct {
				row    resource.Resource
				extra  []string
				filled int
			}
			best := map[string]witness{}
			for _, row := range rows[td.ShortName][:min(len(rows[td.ShortName]), 6)] {
				dctx, inj := t261Demo()
				enriched, err := td.DetailEnrich(t.Context(), dctx, row)
				if err != nil {
					continue
				}
				w := witness{row: row, extra: t261Members(td, enriched.RawStruct)}
				page := t261Open(t, td.ShortName, row, w.extra...)
				before := page.values(t, w.extra)
				page.handle(enriched, nil)
				for path, v := range page.values(t, w.extra) {
					if v != "-" && before[path] != v {
						w.filled++
					}
				}
				for _, call := range inj.calls {
					if b, seen := best[call.Op]; !seen || w.filled > b.filled {
						best[call.Op] = w
					}
				}
			}
			for _, op := range slices.Sorted(maps.Keys(best)) {
				w := best[op]
				_, paths := t261View(td.ShortName, w.extra...)
				run := func(reads ...func(string, string, any) error) (map[string]string, []string, bool) {
					clients, inj := demo.NewServiceClients(), &t576Injector{}
					t576WrapClients(clients, inj)
					d := r261aOpen(t, td.ShortName, w.row, clients, w.extra...)
					for i, fail := range reads {
						inj.fail, inj.calls = fail, nil
						// The session's documents are forgotten, so the refresh
						// reads each one, as it does for a version named since.
						d.sess.PolicyDocCache = &awsclient.PolicyDocumentCache{}
						if i == 0 {
							d.answer(t, d.open())
						} else {
							d.answer(t, d.refresh())
						}
					}
					return d.values(t, paths), d.attention(), slices.ContainsFunc(inj.calls, func(c t576Call) bool { return c.Op == op && c.Failed })
				}
				want, wantBlock, _ := run(t576DenyOp(op))
				got, gotBlock, asked := run(nil, t576DenyOp(op))
				if !asked {
					t.Logf("%s: a refresh does not ask for %s again", td.ShortName, op)
					continue
				}
				refused[td.ShortName] = true
				for _, path := range paths {
					if got[path] != want[path] {
						t.Errorf("%s refused on refresh: %s row = %q, want what an open with it refused shows: %q", op, path, got[path], want[path])
					}
				}
				if !slices.Equal(gotBlock, wantBlock) {
					t.Errorf("%s refused on refresh: Attention = %q, want %q", op, gotBlock, wantBlock)
				}
			}
		})
	}
	for _, typ := range []string{"lambda", "role", "iam-user", "iam_group_members", "policy", "role_policies", "s3", "transfer_agreements"} {
		if !refused[typ] {
			t.Errorf("%s: no read of its refresh was refused", typ)
		}
	}
}

// ListFunctions, ListRoles, ListUsers and ListPolicies leave these members out
// (AWS API reference of each), and ListRolePolicies returns names only, so
// after a refused refresh nothing a9s holds says what they are.
func TestR261a_Refresh_AMemberOfTheSDKStructSaysNotRead(t *testing.T) {
	rows := r261aRows(t)
	for _, tc := range []struct{ typ, op, member string }{
		{"lambda", "GetFunction", "State"},
		{"lambda", "GetFunction", "LastUpdateStatus"},
		{"role", "GetRole", "Tags"},
		{"iam-user", "GetUser", "Tags"},
		{"iam_group_members", "GetUser", "Tags"},
		{"policy", "GetPolicy", "Description"},
		{"role_policies", "GetRolePolicy", "Document"},
		{"role_policies", "GetPolicyVersion", "Document"},
	} {
		t.Run(tc.typ+"/"+tc.op+" "+tc.member, func(t *testing.T) {
			found := false
			for _, row := range rows[tc.typ][:min(len(rows[tc.typ]), 40)] {
				clients, inj := demo.NewServiceClients(), &t576Injector{}
				t576WrapClients(clients, inj)
				d := r261aOpen(t, tc.typ, row, clients, tc.member)
				if d.value(t, tc.member) != "-" {
					continue
				}
				d.answer(t, d.open())
				if v := d.value(t, tc.member); v == "-" || strings.HasPrefix(v, t261NotRead) || !slices.ContainsFunc(inj.calls, func(c t576Call) bool { return c.Op == tc.op }) {
					continue
				}
				found = true
				inj.fail = t576DenyOp(tc.op)
				d.sess.PolicyDocCache = &awsclient.PolicyDocumentCache{}
				d.answer(t, d.refresh())
				d.wantNotRead(t, tc.member, "not authorized")

				inj.fail = nil
				d.answer(t, d.refresh())
				if v := d.value(t, tc.member); v == "-" || strings.HasPrefix(v, t261NotRead) {
					t.Errorf("%s row = %q once the read answered again, want its value", tc.member, v)
				}
				break
			}
			if !found {
				t.Fatalf("no demo row of %s has %s filled by its detail read", tc.typ, tc.member)
			}
		})
	}
}

// r261aCerts answers every certificate with one end date.
type r261aCerts struct {
	awsclient.TransferAPI
	ends time.Time
}

func (f *r261aCerts) DescribeCertificate(ctx context.Context, in *transfer.DescribeCertificateInput, opts ...func(*transfer.Options)) (*transfer.DescribeCertificateOutput, error) {
	out, err := f.TransferAPI.DescribeCertificate(ctx, in, opts...)
	if err != nil || aws.ToString(in.CertificateId) != fixtures.CertExpiringID {
		return out, err
	}
	cert := *out.Certificate
	cert.InactiveDate = &f.ends
	return &transfer.DescribeCertificateOutput{Certificate: &cert}, nil
}

// The operator refreshes an agreement whose certificate expires soon, renews
// the certificate, and refreshes again.
func TestR261a_Refresh_ACertificateWarningIsShownOnceAndGoesOnRenewal(t *testing.T) {
	const typ = "transfer_agreements"
	rows := r261aRows(t)[typ]
	row := rows[slices.IndexFunc(rows, func(r resource.Resource) bool { return r.ID == fixtures.AgreementProdPartnerID })]
	clients := demo.NewServiceClients()
	certs := &r261aCerts{TransferAPI: clients.Transfer, ends: time.Now().Add(10*24*time.Hour - time.Hour)}
	clients.Transfer = certs
	d := r261aOpen(t, typ, row, clients)
	const warning = "expires in 10d"

	d.answer(t, d.open())
	for _, when := range []string{"open", "first Ctrl+R", "second Ctrl+R"} {
		if n := r261aCount(d.attention(), warning); n != 1 {
			t.Errorf("after the %s the page shows %q %d times, want once: %q", when, warning, n, d.attention())
		}
		if when != "second Ctrl+R" {
			d.answer(t, d.refresh())
		}
	}
	certs.ends = time.Now().Add(400 * 24 * time.Hour)
	d.answer(t, d.refresh())
	if n := r261aCount(d.attention(), "expires in"); n != 0 {
		t.Errorf("after renewal the page still warns: %q", d.attention())
	}
	d.wantShown(t, "local_profile", "ACME-LOCAL")
}
