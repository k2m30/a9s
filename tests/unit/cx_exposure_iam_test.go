package unit

import (
	"context"
	"encoding/json"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/session"
)

const cxEditorName = "acme-policy-editor"

var cxEditorARN = t5PolicyARN(cxEditorName)

// cxVersionedIAM is one account's IAM where a managed policy has several
// versions: GetPolicy names the default version, and GetPolicyVersion answers
// the version it is asked for, as IAM does.
type cxVersionedIAM struct {
	*t5IAM

	vmu      sync.Mutex
	current  map[string]string
	versions map[string]map[string]string
	asked    []string
	// hold blocks the read of "arn@version" until the channel is closed;
	// holding receives the key when such a read starts.
	hold    map[string]chan struct{}
	holding chan string
}

func newCxVersionedIAM() *cxVersionedIAM {
	f := &cxVersionedIAM{
		t5IAM:    newT5IAM(),
		current:  map[string]string{cxEditorARN: "v1"},
		versions: map[string]map[string]string{cxEditorARN: {"v1": t5ScopedDoc, "v2": t5AdminDoc}},
		hold:     map[string]chan struct{}{},
		holding:  make(chan string, 4),
	}
	f.roles = []string{"acme-ops-role"}
	f.attached["role/acme-ops-role"] = []string{cxEditorARN}
	return f
}

func (f *cxVersionedIAM) setDefault(arn, version string) {
	f.vmu.Lock()
	defer f.vmu.Unlock()
	f.current[arn] = version
}

func (f *cxVersionedIAM) versionsAsked() []string {
	f.vmu.Lock()
	defer f.vmu.Unlock()
	return slices.Clone(f.asked)
}

func (f *cxVersionedIAM) GetPolicy(ctx context.Context, in *iam.GetPolicyInput, o ...func(*iam.Options)) (*iam.GetPolicyOutput, error) {
	out, err := f.t5IAM.GetPolicy(ctx, in, o...)
	if err != nil {
		return nil, err
	}
	f.vmu.Lock()
	defer f.vmu.Unlock()
	if v, ok := f.current[aws.ToString(in.PolicyArn)]; ok {
		out.Policy.DefaultVersionId = aws.String(v)
	}
	return out, nil
}

func (f *cxVersionedIAM) GetPolicyVersion(ctx context.Context, in *iam.GetPolicyVersionInput, o ...func(*iam.Options)) (*iam.GetPolicyVersionOutput, error) {
	arn, vid := aws.ToString(in.PolicyArn), aws.ToString(in.VersionId)
	f.vmu.Lock()
	byVersion, versioned := f.versions[arn]
	f.asked = append(f.asked, arn+"@"+vid)
	hold := f.hold[arn+"@"+vid]
	isDefault := f.current[arn] == vid
	f.vmu.Unlock()
	if !versioned {
		return f.t5IAM.GetPolicyVersion(ctx, in, o...)
	}
	if hold != nil {
		f.holding <- arn + "@" + vid
		<-hold
	}
	doc, ok := byVersion[vid]
	if !ok {
		return nil, &smithy.OperationError{ServiceID: "IAM", OperationName: "GetPolicyVersion", Err: &iamtypes.NoSuchEntityException{
			Message: aws.String("Policy " + arn + " version " + vid + " does not exist or is not attachable."),
		}}
	}
	return &iam.GetPolicyVersionOutput{PolicyVersion: &iamtypes.PolicyVersion{
		Document: aws.String(url.PathEscape(doc)), VersionId: aws.String(vid), IsDefaultVersion: isDefault, CreateDate: t5Created(),
	}}, nil
}

func cxVersionedClients(f *cxVersionedIAM) *awsclient.ServiceClients {
	clients := &awsclient.ServiceClients{IAM: f}
	session.New().WireStores(clients)
	return clients
}

// cxListedPolicy is the policy row as ListPolicies returned it, naming the
// default version that was current when the list was read.
func cxListedPolicy(listedVersion string) resource.Resource {
	return resource.Resource{
		ID: cxEditorARN, Name: cxEditorName,
		Fields: map[string]string{"policy_name": cxEditorName, "attachment_count": "1", "arn": cxEditorARN, "path": "/"},
		RawStruct: iamtypes.Policy{
			Arn: aws.String(cxEditorARN), PolicyName: aws.String(cxEditorName), PolicyId: aws.String("ANPAEXAMPLEEDITOR0001"),
			DefaultVersionId: aws.String(listedVersion), AttachmentCount: aws.Int32(1), IsAttachable: true,
			Path: aws.String("/"), CreateDate: t5Created(),
		},
	}
}

func cxOpenPolicyDetail(t *testing.T, clients *awsclient.ServiceClients, row resource.Resource, op domain.Gen, refresh bool) awsclient.PolicyEnriched {
	t.Helper()
	td := catalog.FindAny("policy")
	if td == nil || td.DetailEnrich == nil {
		t.Fatal("policy has no detail enricher")
	}
	dctx := &awsclient.DetailEnrichmentCtx{Clients: clients, PolicyDocs: clients.PolicyDocs(), DetailDocs: &awsclient.DetailDocCache{}, OpID: op, SkipCache: refresh}
	got, err := td.DetailEnrich(context.Background(), dctx, row)
	if err != nil {
		t.Fatalf("policy detail enricher: %v", err)
	}
	pe, ok := got.RawStruct.(awsclient.PolicyEnriched)
	if !ok {
		t.Fatalf("policy detail RawStruct = %T, want PolicyEnriched", got.RawStruct)
	}
	return pe
}

func cxSameDocument(t *testing.T, got any, want string) bool {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("want document: %v", err)
	}
	g, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal shown document: %v", err)
	}
	ws, _ := json.Marshal(w) //nolint:errcheck // w was just unmarshalled from JSON
	return string(g) == string(ws)
}

// GetPolicy names the policy's default version at the time of the call; the
// version ListPolicies named may have been replaced since. The detail shows
// the document of the version GetPolicy names, labels it with that version,
// and every role that holds the policy is judged from the same document.
func TestCx_PolicyDetailReadsTheDefaultVersionGetPolicyNames(t *testing.T) {
	f := newCxVersionedIAM()
	f.setDefault(cxEditorARN, "v2")
	clients := cxVersionedClients(f)

	shown := cxOpenPolicyDetail(t, clients, cxListedPolicy("v1"), 1, false)
	if got := aws.ToString(shown.DefaultVersionId); got != "v2" {
		t.Errorf("detail DefaultVersionId = %q, want v2 (GetPolicy's answer)", got)
	}
	if !cxSameDocument(t, shown.Document, t5AdminDoc) {
		t.Errorf("detail document = %v, want the v2 document", shown.Document)
	}
	if asked := f.versionsAsked(); !slices.Equal(asked, []string{cxEditorARN + "@v2"}) {
		t.Errorf("GetPolicyVersion asked %v, want only %s@v2", asked, cxEditorARN)
	}

	v := t5Enrich(t, clients, f.t5IAM, "role")
	if !t5Has(v.findings["acme-ops-role"], t5RoleAdmin) {
		t.Errorf("acme-ops-role after the policy detail: findings=%+v truncated=%q, want %s from the v2 document", v.findings["acme-ops-role"], v.truncated["acme-ops-role"], t5RoleAdmin)
	}
}

// A document cached for one version does not answer for another: once
// GetPolicy names v2, the v1 document a role check read earlier is not what
// the policy detail shows.
func TestCx_PolicyDocumentIsBoundToItsVersion(t *testing.T) {
	f := newCxVersionedIAM()
	clients := cxVersionedClients(f)

	if v := t5Enrich(t, clients, f.t5IAM, "role"); t5Has(v.findings["acme-ops-role"], t5RoleAdmin) {
		t.Fatalf("acme-ops-role under v1: findings=%+v, want no %s", v.findings["acme-ops-role"], t5RoleAdmin)
	}
	f.setDefault(cxEditorARN, "v2")

	shown := cxOpenPolicyDetail(t, clients, cxListedPolicy("v2"), 1, false)
	if !cxSameDocument(t, shown.Document, t5AdminDoc) {
		t.Errorf("detail document after the default moved to v2 = %v, want the v2 document", shown.Document)
	}
	if got := aws.ToString(shown.DefaultVersionId); got != "v2" {
		t.Errorf("detail DefaultVersionId = %q, want v2", got)
	}
}

// A read that started before a newer document was stored cannot replace it:
// a role check that asked for v1, a refresh that stored v2 meanwhile, and the
// role check finishing after it leave v2 as the document every later reader
// gets.
func TestCx_AnOlderPolicyReadNeverReplacesANewerDocument(t *testing.T) {
	f := newCxVersionedIAM()
	clients := cxVersionedClients(f)
	release := make(chan struct{})
	f.hold[cxEditorARN+"@v1"] = release

	page, err := awsclient.FetchIAMRolesPage(context.Background(), f.t5IAM, "")
	if err != nil {
		t.Fatalf("FetchIAMRolesPage: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = awsclient.EnrichIAMRoleLastUsed(context.Background(), clients, page.Resources, nil) //nolint:errcheck // this pass only races the refresh; its verdict is v1's and is not asserted
	}()
	<-f.holding

	f.setDefault(cxEditorARN, "v2")
	if shown := cxOpenPolicyDetail(t, clients, cxListedPolicy("v2"), 1, true); !cxSameDocument(t, shown.Document, t5AdminDoc) {
		t.Fatalf("refreshed detail document = %v, want the v2 document", shown.Document)
	}
	close(release)
	<-done

	if shown := cxOpenPolicyDetail(t, clients, cxListedPolicy("v2"), 2, false); !cxSameDocument(t, shown.Document, t5AdminDoc) {
		t.Errorf("detail reopened after the late v1 read = %v, want the v2 document", shown.Document)
	}
	v := t5Enrich(t, clients, f.t5IAM, "role")
	if !t5Has(v.findings["acme-ops-role"], t5RoleAdmin) {
		t.Errorf("acme-ops-role after the late v1 read: findings=%+v truncated=%q, want %s from v2", v.findings["acme-ops-role"], v.truncated["acme-ops-role"], t5RoleAdmin)
	}
}

const (
	cxGroupPrivEsc  = domain.FindingCode("iam-group.privilege-escalation")
	cxPolicyPrivEsc = domain.FindingCode("policy.privilege-escalation")

	cxUserA = "arn:aws:iam::123456789012:user/acme-a"
	cxUserB = "arn:aws:iam::123456789012:user/acme-b"
)

func cxKeyGrant(resources ...string) string {
	r, _ := json.Marshal(resources) //nolint:errcheck // a string slice always marshals
	return `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"iam:CreateAccessKey","Resource":` + string(r) + `}]}`
}

// cxBoundedIAM gives every role and user named in boundaries that boundary
// and holds the grant under test in one attached customer policy.
func cxBoundedIAM(grant string, boundaries map[string]string) *t5d2Bounded {
	f := &t5d2Bounded{t5IAM: newT5IAM(), boundaries: map[string]string{}}
	f.docs[t5PolicyARN("acme-key-rotation")] = grant
	for name, doc := range boundaries {
		arn := t5PolicyARN(name + "-boundary")
		f.docs[arn] = doc
		f.boundaries[name+"-role"] = arn
		f.boundaries[name+"-user"] = arn
		f.roles = append(f.roles, name+"-role")
		f.users = append(f.users, name+"-user")
		f.attached["role/"+name+"-role"] = []string{t5PolicyARN("acme-key-rotation")}
		f.attached["user/"+name+"-user"] = []string{t5PolicyARN("acme-key-rotation")}
	}
	return f
}

// A permissions boundary limits the actions on the resources it names: a
// grant on one user under a boundary that allows the action only on another
// user leaves the action on no user at all, so nothing escalates. A boundary
// that covers the granted user leaves it standing.
func TestCx_BoundaryOnADisjointResourceRemovesTheEscalation(t *testing.T) {
	f := cxBoundedIAM(cxKeyGrant(cxUserA), map[string]string{
		"acme-disjoint": cxKeyGrant(cxUserB),
		"acme-covering": cxKeyGrant("arn:aws:iam::123456789012:user/*"),
	})
	roles := t5d2Run(t, f, "role")
	users := t5d2Run(t, f, "iam-user")
	for _, tc := range []struct {
		v    t5Verdict
		id   string
		code domain.FindingCode
		want bool
	}{
		{roles, "acme-disjoint-role", t5d2RolePrivEsc, false},
		{users, "acme-disjoint-user", t5d2PrivEscCode, false},
		{roles, "acme-covering-role", t5d2RolePrivEsc, true},
		{users, "acme-covering-user", t5d2PrivEscCode, true},
	} {
		if got := t5Has(tc.v.findings[tc.id], tc.code); got != tc.want {
			t.Errorf("%s: %s = %v, want %v; findings=%+v truncated=%q", tc.id, tc.code, got, tc.want, tc.v.findings[tc.id], tc.v.truncated[tc.id])
		}
	}
}

// A grant whose resource is a policy variable resolved per request, beside a
// boundary that names one user, allows the action or not depending on a value
// the verdict does not read: the principal is not inspected, never reported
// escalating or clean.
func TestCx_BoundaryScopeThatCannotBeResolvedIsNotInspected(t *testing.T) {
	f := cxBoundedIAM(cxKeyGrant("arn:aws:iam::123456789012:user/${aws:PrincipalTag/team}-*"), map[string]string{
		"acme-tagged": cxKeyGrant(cxUserB),
	})
	roles := t5d2Run(t, f, "role")
	users := t5d2Run(t, f, "iam-user")
	for _, tc := range []struct {
		v    t5Verdict
		id   string
		code domain.FindingCode
	}{
		{roles, "acme-tagged-role", t5d2RolePrivEsc},
		{users, "acme-tagged-user", t5d2PrivEscCode},
	} {
		if t5Has(tc.v.findings[tc.id], tc.code) {
			t.Errorf("%s: %s from a scope that depends on a principal tag", tc.id, tc.code)
		}
		if _, marked := tc.v.truncated[tc.id]; !marked {
			t.Errorf("%s: not marked not inspected; findings=%+v", tc.id, tc.v.findings[tc.id])
		}
	}
}

// An explicit Deny removes an action only on the resources it names: Allow
// iam:CreateAccessKey on every user beside a Deny on one user still lets the
// principal create keys for every other user, which is the escalation. A Deny
// on every resource removes it.
func TestCx_DenyOnOneResourceKeepsTheActionOnTheOthers(t *testing.T) {
	const (
		scopedDeny = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"iam:CreateAccessKey","Resource":"*"},{"Effect":"Deny","Action":"iam:CreateAccessKey","Resource":"arn:aws:iam::123456789012:user/acme-break-glass"}]}`
		fullDeny   = `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"iam:CreateAccessKey","Resource":"*"},{"Effect":"Deny","Action":"iam:CreateAccessKey","Resource":"*"}]}`
	)
	f := newT5IAM()
	f.docs[t5PolicyARN("acme-scoped-deny")] = scopedDeny
	f.docs[t5PolicyARN("acme-full-deny")] = fullDeny
	f.roles = []string{"acme-scoped-role", "acme-denied-role"}
	f.users = []string{"acme-scoped-user", "acme-denied-user"}
	f.groups = []string{"acme-scoped-group", "acme-denied-group"}
	for _, kind := range []string{"role", "user", "group"} {
		f.attached[kind+"/acme-scoped-"+kind] = []string{t5PolicyARN("acme-scoped-deny")}
		f.attached[kind+"/acme-denied-"+kind] = []string{t5PolicyARN("acme-full-deny")}
	}
	f.memberOf["acme-member-scoped"] = []string{"acme-scoped-group"}
	f.memberOf["acme-member-denied"] = []string{"acme-denied-group"}

	for _, tc := range []struct {
		short string
		code  domain.FindingCode
	}{
		{"role", t5d2RolePrivEsc},
		{"iam-user", t5d2PrivEscCode},
		{"iam-group", cxGroupPrivEsc},
	} {
		kind := strings.TrimPrefix(tc.short, "iam-")
		v := t5Run(t, f, tc.short)
		if id := "acme-scoped-" + kind; !t5Has(v.findings[id], tc.code) {
			t.Errorf("%s: no %s; findings=%+v truncated=%q", id, tc.code, v.findings[id], v.truncated[id])
		}
		if id := "acme-denied-" + kind; t5Has(v.findings[id], tc.code) {
			t.Errorf("%s: %s although every resource is denied", id, tc.code)
		}
	}

	rows := []resource.Resource{}
	for _, name := range []string{"acme-scoped-deny", "acme-full-deny"} {
		arn := t5PolicyARN(name)
		rows = append(rows, resource.Resource{
			ID: arn, Name: name,
			Fields: map[string]string{"policy_name": name, "attachment_count": "1", "arn": arn},
			RawStruct: iamtypes.Policy{
				Arn: aws.String(arn), PolicyName: aws.String(name), DefaultVersionId: aws.String("v1"), AttachmentCount: aws.Int32(1), IsAttachable: true,
			},
		})
	}
	pres, err := awsclient.EnrichIAMPolicy(context.Background(), t5Clients(f), rows, nil)
	if err != nil {
		t.Fatalf("EnrichIAMPolicy: %v", err)
	}
	if !t5Has(pres.Findings[t5PolicyARN("acme-scoped-deny")], cxPolicyPrivEsc) {
		t.Errorf("acme-scoped-deny policy: no %s; findings=%+v", cxPolicyPrivEsc, pres.Findings[t5PolicyARN("acme-scoped-deny")])
	}
	if t5Has(pres.Findings[t5PolicyARN("acme-full-deny")], cxPolicyPrivEsc) {
		t.Errorf("acme-full-deny policy: %s although every resource is denied", cxPolicyPrivEsc)
	}
}

// Every dependency the policy document cache holds has its concrete type, so
// a reader reaches it without a run-time assertion that a later edit could
// turn into a silent nil.
func TestCx_PolicyDocumentCacheDependenciesAreTyped(t *testing.T) {
	var walk func(rt reflect.Type, path string)
	walk = func(rt reflect.Type, path string) {
		for i := range rt.NumField() {
			f := rt.Field(i)
			if f.Type.Kind() == reflect.Interface {
				t.Errorf("%s.%s is %s, want its concrete type", path, f.Name, f.Type)
			}
			if f.Anonymous && f.Type.Kind() == reflect.Struct {
				walk(f.Type, path+"."+f.Name)
			}
		}
	}
	walk(reflect.TypeFor[awsclient.PolicyDocumentCache](), "PolicyDocumentCache")
}
