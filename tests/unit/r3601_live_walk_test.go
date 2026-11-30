// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	cloudtrailtypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/mwaa"
	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/demo/fixtures"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/tests/unit"
)

func r3601Type(t *testing.T, short string) resource.ResourceTypeDef {
	t.Helper()
	td := catalog.FindAny(short)
	if td == nil {
		t.Fatalf("%s is not registered", short)
	}
	return *td
}

func r3601StatusCell(td resource.ResourceTypeDef, r resource.Resource) string {
	return app.ExtractCellValue(app.ColumnDef{Key: td.StatusKey(), Title: "Status"}, &td, r)
}

func r3601Mark(t *testing.T, short string, row resource.Resource, fail func(service, op string, in any) error) string {
	t.Helper()
	clients := demo.NewServiceClients()
	t576WrapClients(clients, &t576Injector{fail: fail})
	res := unit.ProbeWave2(t, short, clients, []resource.Resource{row})
	return res.TruncatedIDs[row.ID]
}

const r3601IAMDenial = "User: arn:aws:iam::123456789012:user/acme-ro is not authorized to perform: iam:GetLoginProfile on resource: user alice.johnson because no identity-based policy allows the iam:GetLoginProfile action"

func r3601IAMUser(t *testing.T) resource.Resource {
	t.Helper()
	rows, _ := unit.DrainFixtures(t, r3601Type(t, "iam-user"), demo.NewServiceClients())
	for _, r := range rows {
		if r.ID == "alice.johnson" {
			return r
		}
	}
	t.Fatal("no iam-user demo row alice.johnson")
	return resource.Resource{}
}

func r3601FailOps(err func(service, op string) error, ops ...string) func(service, op string, in any) error {
	return func(service, op string, _ any) error {
		for _, o := range ops {
			if o == op {
				return err(service, op)
			}
		}
		return nil
	}
}

func TestR3601_IAMUserMarkNamesEachFailedCallOnce(t *testing.T) {
	mark := r3601Mark(t, "iam-user", r3601IAMUser(t), r3601FailOps(t576Throttled, "GetLoginProfile", "ListMFADevices"))
	for _, call := range []string{"GetLoginProfile", "ListMFADevices"} {
		if n := strings.Count(mark, call); n != 1 {
			t.Errorf("mark %q names %s %d times, want once", mark, call, n)
		}
	}
	headline, sentence := t12NotInspectedSentence(t, mark)
	if headline != "~ Not inspected: "+mark {
		t.Errorf("headline = %q, want %q", headline, "~ Not inspected: "+mark)
	}
	for _, call := range []string{"GetLoginProfile", "ListMFADevices"} {
		if n := strings.Count(sentence, call); n != 1 {
			t.Errorf("sentence %q names %s %d times, want once", sentence, call, n)
		}
	}
}

func TestR3601_RoleMarkNamesEachFailedCallOnce(t *testing.T) {
	clients := demo.NewServiceClients()
	t576WrapClients(clients, &t576Injector{fail: r3601FailOps(t576Throttled, "GetRole", "GetPolicy", "GetPolicyVersion")})
	rows, ok := unit.DrainFixtures(t, r3601Type(t, "role"), demo.NewServiceClients())
	if !ok || len(rows) == 0 {
		t.Fatal("role demo fixtures drained no rows")
	}
	res := unit.ProbeWave2(t, "role", clients, rows)
	marked := 0
	for id, mark := range res.TruncatedIDs {
		marked++
		sentence := awsclient.NotInspectedSentence(mark)
		for _, call := range []string{"GetRole", "GetPolicy"} {
			word := regexp.MustCompile(`\b` + call + `\b`)
			if n := len(word.FindAllString(mark, -1)); n > 1 {
				t.Errorf("role %s mark %q names %s %d times, want once", id, mark, call, n)
			}
			if n := len(word.FindAllString(sentence, -1)); n > 1 {
				t.Errorf("role %s sentence %q names %s %d times, want once", id, sentence, call, n)
			}
		}
	}
	if marked == 0 {
		t.Fatal("no role row was marked not inspected with GetRole and the policy reads failing")
	}
}

func TestR3601_NotInspectedSentenceListsEachCallOnce(t *testing.T) {
	sentence := awsclient.NotInspectedSentence("GetLoginProfile, ListMFADevices, GetLoginProfile")
	if n := strings.Count(sentence, "GetLoginProfile"); n != 1 {
		t.Errorf("sentence %q names GetLoginProfile %d times, want once", sentence, n)
	}
	if n := strings.Count(sentence, "ListMFADevices"); n != 1 {
		t.Errorf("sentence %q names ListMFADevices %d times, want once", sentence, n)
	}
}

// An AWS refusal of the role is a fact about the role, not a failure that
// Ctrl+R fixes: the same request gets the same refusal. Its mark names the
// permission AWS says is missing (the action in the message, else the
// operation) and its sentence tells the operator to grant it. Every other
// error keeps the operation name and the generic sentence.
func TestR3601_DeniedCallNamesThePermissionAndTheFix(t *testing.T) {
	apiErr := func(code, message string, fault smithy.ErrorFault) func(service, op string) error {
		return func(service, op string) error {
			return &smithy.OperationError{ServiceID: service, OperationName: op,
				Err: &smithy.GenericAPIError{Code: code, Message: message, Fault: fault}}
		}
	}
	cases := []struct {
		name   string
		err    func(service, op string) error
		denied string
	}{
		{"AccessDenied", apiErr("AccessDenied", r3601IAMDenial, smithy.FaultClient), "iam:GetLoginProfile denied"},
		{"AccessDeniedException", apiErr("AccessDeniedException", r3601IAMDenial, smithy.FaultClient), "iam:GetLoginProfile denied"},
		{"UnauthorizedOperation", apiErr("UnauthorizedOperation", "You are not authorized to perform this operation.", smithy.FaultClient), "GetLoginProfile denied"},
		{"throttled", apiErr("Throttling", "Rate exceeded", smithy.FaultClient), ""},
		{"not found", apiErr("NotFound", "The requested resource was not found.", smithy.FaultClient), ""},
		{"server fault", apiErr("ServiceFailure", "The request processing has failed because of an unknown error.", smithy.FaultServer), ""},
		{"unmodeled code", apiErr("SomethingAWSAddedLater", "An unmodeled error.", smithy.FaultUnknown), ""},
	}
	row := r3601IAMUser(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mark := r3601Mark(t, "iam-user", row, r3601FailOps(tc.err, "GetLoginProfile"))
			sentence := awsclient.NotInspectedSentence(mark)
			if tc.denied != "" {
				if mark != tc.denied {
					t.Errorf("mark = %q, want %q", mark, tc.denied)
				}
				permission := strings.TrimSuffix(tc.denied, " denied")
				if !strings.Contains(sentence, permission) || !strings.Contains(strings.ToLower(sentence), "grant") || !strings.Contains(sentence, "Ctrl+R") {
					t.Errorf("sentence %q: want it to name %s, say to grant it to the role, then Ctrl+R", sentence, permission)
				}
				if strings.Contains(sentence, "no usable answer") {
					t.Errorf("sentence %q calls a refusal no usable answer", sentence)
				}
				return
			}
			if strings.Contains(mark, "denied") {
				t.Errorf("mark = %q: a %s error is not a denial", mark, tc.name)
			}
			if mark != "" && !strings.Contains(sentence, "no usable answer") {
				t.Errorf("mark %q sentence %q: want the generic sentence for a %s error", mark, sentence, tc.name)
			}
		})
	}
}

func TestR3601_DeniedLoginProfileHeadline(t *testing.T) {
	mark := r3601Mark(t, "iam-user", r3601IAMUser(t), func(service, op string, _ any) error {
		if op != "GetLoginProfile" {
			return nil
		}
		return t576APIError(service, op, "AccessDenied", r3601IAMDenial)
	})
	headline, sentence := t12NotInspectedSentence(t, mark)
	if headline != "~ Not inspected: iam:GetLoginProfile denied" {
		t.Errorf("headline = %q, want %q", headline, "~ Not inspected: iam:GetLoginProfile denied")
	}
	if !strings.Contains(sentence, "iam:GetLoginProfile") || !strings.Contains(strings.ToLower(sentence), "role") {
		t.Errorf("sentence = %q, want it to name iam:GetLoginProfile and the role a9s browses with", sentence)
	}
}

func r3601KMSDenied(keyID string) func(service, op string, in any) error {
	return func(service, op string, in any) error {
		if op != "DescribeKey" {
			return nil
		}
		if req, ok := in.(*kms.DescribeKeyInput); !ok || aws.ToString(req.KeyId) != keyID {
			return nil
		}
		return t576APIError(service, op, "AccessDeniedException",
			"User: arn:aws:iam::123456789012:user/acme-ro is not authorized to perform: kms:DescribeKey on resource: arn:aws:kms:us-east-1:123456789012:key/"+keyID+" because no resource-based policy allows the kms:DescribeKey action")
	}
}

func r3601AssertDetailsDenied(t *testing.T, where string, rows []resource.Resource, keyID string) {
	t.Helper()
	td := r3601Type(t, "kms")
	denied := awsclient.DetailsDeniedCode("kms")
	seen := false
	for _, r := range rows {
		if r.ID != keyID {
			if r.ID != fixtures.KMSAccessDeniedKeyID && t1aHas(r.Findings, denied) {
				t.Errorf("%s: key %s, whose describe answered, carries %s", where, r.ID, denied)
			}
			continue
		}
		seen = true
		if len(r.Findings) != 1 || r.Findings[0].Code != denied {
			t.Errorf("%s: denied key findings = %v, want exactly %s", where, r.Findings, denied)
		}
		if got := r3601StatusCell(td, r); got != "details denied" {
			t.Errorf("%s: denied key Status cell = %q, want %q", where, got, "details denied")
		}
		if got := catalog.Severity(denied); got != domain.SevWarn {
			t.Errorf("%s: %s severity = %v, want warning", where, denied, got)
		}
	}
	if !seen {
		t.Errorf("%s: the denied key %s has no row", where, keyID)
	}
}

// A key policy that keeps the browsing role out is a denied per-item
// describe, the same fact as on every list-then-describe type: the row is
// kept, reads "details denied" at warning, and the denial is a failure of
// the call.
func TestR3601_KMSDeniedDescribeIsDetailsDenied(t *testing.T) {
	clean, _ := unit.BindPage("kms")(awsclient.FetchKMSKeysPage(context.Background(), demo.NewServiceClients(), "")) //nolint:errcheck // the demo carries a key whose describe fails; the rows are what is read here
	var described []string
	for _, r := range clean.Resources {
		if len(r.Findings) == 0 && r.Fields[awsclient.DegradedFindingField] == "" {
			described = append(described, r.ID)
		}
	}
	if len(described) < 2 {
		t.Fatalf("demo kms page has %d healthy described keys, want 2", len(described))
	}
	keyID := described[0]

	clients := demo.NewServiceClients()
	t576WrapClients(clients, &t576Injector{fail: r3601KMSDenied(keyID)})
	page, err := unit.BindPage("kms")(awsclient.FetchKMSKeysPage(context.Background(), clients, ""))
	if err == nil || !strings.Contains(err.Error(), "kms:DescribeKey") {
		t.Errorf("FetchKMSKeysPage error = %v: the denied DescribeKey is not recorded as a failure of the call", err)
	}
	r3601AssertDetailsDenied(t, "FetchKMSKeysPage", page.Resources, keyID)
	for _, r := range page.Resources {
		if r.ID == keyID {
			t563AssertWitnessRendered(t, r3601Type(t, "kms"), page.Resources, r)
		}
	}

	clients = demo.NewServiceClients()
	t576WrapClients(clients, &t576Injector{fail: r3601KMSDenied(keyID)})
	byID, err := unit.BindRows("kms")(awsclient.FetchKMSKeysByIDs(context.Background(), clients, []string{keyID, described[1]}))
	if err == nil || !strings.Contains(err.Error(), "kms:DescribeKey") {
		t.Errorf("FetchKMSKeysByIDs error = %v: the denied DescribeKey is not recorded as a failure of the call", err)
	}
	r3601AssertDetailsDenied(t, "FetchKMSKeysByIDs", byID, keyID)
}

// Every type with a degraded row has both of its findings, and a denial is
// worded by the degraded builder alone, so no type reads a denied describe
// its own way.
func TestR3601_DegradedFindingsAreDeclaredInPairs(t *testing.T) {
	defs := 0
	for _, td := range append(catalog.All(), catalog.AllChildren()...) {
		codes := map[domain.FindingCode]bool{}
		for _, f := range td.Findings {
			codes[f.Code] = true
			defs++
		}
		if codes[awsclient.DetailsUnavailableCode(td.ShortName)] && !codes[awsclient.DetailsDeniedCode(td.ShortName)] {
			t.Errorf("%s declares details unavailable without details denied", td.ShortName)
		}
		for _, f := range td.Findings {
			if strings.Contains(strings.ToLower(f.Phrase), "denied") && f.Code != awsclient.DetailsDeniedCode(td.ShortName) {
				t.Errorf("%s: %s phrase %q words a denial outside the degraded builder", td.ShortName, f.Code, f.Phrase)
			}
		}
	}
	if defs < 300 {
		t.Fatalf("swept %d FindingDefs; the catalog is not installed", defs)
	}
}

// r3601Wave2Rows is rows as the list holds them after the background check:
// its findings folded and its field updates merged.
func r3601Wave2Rows(t *testing.T, td resource.ResourceTypeDef, rows []resource.Resource, cache resource.ResourceCache, clients *awsclient.ServiceClients) []resource.Resource {
	t.Helper()
	out := make([]resource.Resource, len(rows))
	copy(out, rows)
	if _, ok := awsclient.Wave2EnricherFor(td.ShortName); !ok {
		return out
	}
	res := unit.Wave2Result(t, td.ShortName, clients, rows, cache)
	for i := range out {
		runtime.ApplyWave2ToRow(&out[i], td, res.Findings, res.AttentionDetails)
		if updates := res.FieldUpdates[out[i].ID]; len(updates) > 0 {
			fields := maps.Clone(out[i].Fields)
			if fields == nil {
				fields = map[string]string{}
			}
			maps.Copy(fields, updates)
			out[i].Fields = fields
		}
	}
	return out
}

// The Status cell tells the operator what is wrong with a row; a row with
// nothing wrong reads blank there, on every type, whatever status value
// the fetcher or the background check stored. The value stays in Fields
// and the detail.
// r3601HealthyClass is false for a row whose status value is in a non-normal
// class of a state table: its own, or, for a parent whose status column
// reports its newest child item (cb's last build), the child kind's. An
// in-flight item keeps its word.
func r3601HealthyClass(td resource.ResourceTypeDef, r resource.Resource) bool {
	value := r.Fields[td.StatusKey()]
	if catalog.RowLifecycle(td, r) != catalog.LifecycleNormal {
		return false
	}
	for _, child := range td.Children {
		cd := catalog.FindAny(child.ChildType)
		if cd == nil {
			continue
		}
		for _, raw := range cd.StateEnum {
			if class, _ := catalog.LifecycleOf(cd.ShortName, raw); class != catalog.LifecycleNormal && strings.EqualFold(domain.HumanizeStatusPhrase(raw), value) {
				return false
			}
		}
	}
	return true
}

func TestR3601_HealthyRowHasAnEmptyStatusCell(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	clients := demo.NewServiceClients()
	blank, phrased := 0, 0
	check := func(typ string, r resource.Resource) {
		td := r3601Type(t, typ)
		cell := r3601StatusCell(td, r)
		if !r3601HealthyClass(td, r) {
			return
		}
		if len(r.Findings) > 0 {
			if cell != "" {
				phrased++
			}
			return
		}
		blank++
		if cell != "" {
			t.Errorf("%s/%s has no finding and its Status cell reads %q", typ, r.ID, cell)
		}
	}
	for typ, rows := range byType {
		for _, r := range r3601Wave2Rows(t, r3601Type(t, typ), rows, cache, clients) {
			check(typ, r)
		}
	}
	for _, row := range t9bDemoRows(t) {
		if _, top := byType[row.typ]; !top {
			check(row.typ, row.res)
		}
	}
	if blank < 200 || phrased < 200 {
		t.Fatalf("checked %d finding-less and %d flagged rows; the bench is not the demo", blank, phrased)
	}
}

func TestR3601_EIPAndTargetGroupHealthyRowsReadBlank(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	clients := demo.NewServiceClients()
	for _, typ := range []string{"eip", "tg"} {
		td := r3601Type(t, typ)
		checked := 0
		for _, r := range r3601Wave2Rows(t, td, byType[typ], cache, clients) {
			if len(r.Findings) > 0 {
				continue
			}
			checked++
			if cell := r3601StatusCell(td, r); cell != "" {
				t.Errorf("%s/%s (no finding) Status cell = %q, want blank", typ, r.ID, cell)
			}
		}
		if checked == 0 {
			t.Errorf("no %s demo row without a finding", typ)
		}
	}
}

type r3601Trail struct {
	events []cloudtrailtypes.Event
}

func (f r3601Trail) LookupEvents(context.Context, *cloudtrail.LookupEventsInput, ...func(*cloudtrail.Options)) (*cloudtrail.LookupEventsOutput, error) {
	return &cloudtrail.LookupEventsOutput{Events: f.events}, nil
}

const r3601FailedGetKeyPolicy = `{"eventVersion":"1.09","userIdentity":{"type":"AssumedRole","principalId":"AROAEXAMPLEID:acme-ops","arn":"arn:aws:sts::123456789012:assumed-role/acme-ops/acme-ops","accountId":"123456789012","sessionContext":{"sessionIssuer":{"type":"Role","principalId":"AROAEXAMPLEID","arn":"arn:aws:iam::123456789012:role/acme-ops","accountId":"123456789012","userName":"acme-ops"}}},"eventTime":"2026-11-29T10:15:00Z","eventSource":"kms.amazonaws.com","eventName":"GetKeyPolicy","awsRegion":"us-east-1","sourceIPAddress":"203.0.113.10","userAgent":"aws-cli/2.17.0","errorCode":"PolicyNotFoundException","errorMessage":"No such policy exists","requestParameters":{"keyId":"arn:aws:kms:us-east-1:123456789012:key/1234abcd-12ab-34cd-56ef-1234567890ab","policyName":"default"},"responseElements":null,"requestID":"11111111-2222-3333-4444-555555555555","eventID":"66666666-7777-8888-9999-000000000000","readOnly":true,"eventType":"AwsApiCall","managementEvent":true,"recipientAccountId":"123456789012","eventCategory":"Management"}`

type r3601MWAA struct {
	awsclient.MWAAAPI
	name, code string
}

func (f r3601MWAA) GetEnvironment(ctx context.Context, in *mwaa.GetEnvironmentInput, opts ...func(*mwaa.Options)) (*mwaa.GetEnvironmentOutput, error) {
	out, err := f.MWAAAPI.GetEnvironment(ctx, in, opts...)
	if err != nil || aws.ToString(in.Name) != f.name || out.Environment == nil || out.Environment.LastUpdate == nil || out.Environment.LastUpdate.Error == nil {
		return out, err
	}
	env := *out.Environment
	update := *env.LastUpdate
	updateErr := *update.Error
	updateErr.ErrorCode = aws.String(f.code)
	update.Error = &updateErr
	env.LastUpdate = &update
	return &mwaa.GetEnvironmentOutput{Environment: &env}, nil
}

// A code AWS returns is the token an operator searches the docs and the
// logs for, so every surface prints it as AWS wrote it: the ct-events
// Status and Outcome cells, the mwaa Error Code row and the ecs_tasks stop
// phrase. Turning it into words loses the token and invents a phrase AWS
// never used.
func TestR3601_AWSErrorCodesReadVerbatim(t *testing.T) {
	t.Run("ct-events", func(t *testing.T) {
		td := r3601Type(t, "ct-events")
		page, err := awsclient.FetchCloudTrailEventsPage(context.Background(), r3601Trail{events: []cloudtrailtypes.Event{{
			EventId:         aws.String("66666666-7777-8888-9999-000000000000"),
			EventName:       aws.String("GetKeyPolicy"),
			EventSource:     aws.String("kms.amazonaws.com"),
			EventTime:       aws.Time(time.Date(2026, 11, 29, 10, 15, 0, 0, time.UTC)),
			Username:        aws.String("acme-ops"),
			ReadOnly:        aws.String("true"),
			CloudTrailEvent: aws.String(r3601FailedGetKeyPolicy),
		}}}, "")
		if err != nil || len(page.Resources) != 1 {
			t.Fatalf("FetchCloudTrailEventsPage: %d rows, err %v", len(page.Resources), err)
		}
		r := page.Resources[0]
		if got := r3601StatusCell(td, r); got != "failed: PolicyNotFoundException" {
			t.Errorf("Status cell = %q, want %q", got, "failed: PolicyNotFoundException")
		}
		if got := app.ExtractCellValue(app.ColumnDef{Key: "_ct.outcome", Title: "OUTCOME"}, &td, r); got != "PolicyNotFoundException" {
			t.Errorf("OUTCOME cell = %q, want %q", got, "PolicyNotFoundException")
		}
		t563AssertWitnessRendered(t, td, page.Resources, r)
	})

	t.Run("mwaa", func(t *testing.T) {
		const code = "IncorrectSubnetConfiguration"
		clients := demo.NewServiceClients()
		clients.MWAA = r3601MWAA{MWAAAPI: clients.MWAA, name: fixtures.BrokenAirflowUpdateFailedID, code: code}
		rows := unit.DrainPages(t, "mwaa", func(token string) (resource.FetchResult, error) {
			return unit.BindPage("mwaa")(awsclient.FetchMWAAEnvironmentsPage(context.Background(), clients, token))
		})
		for _, r := range rows {
			if r.ID != fixtures.BrokenAirflowUpdateFailedID {
				continue
			}
			var got []string
			for _, detail := range r.AttentionDetails {
				for _, row := range detail.Rows {
					if row.Label == "Error Code" {
						got = append(got, row.Value)
					}
				}
			}
			if len(got) != 1 || got[0] != code {
				t.Errorf("Error Code rows = %q, want [%q]", got, code)
			}
			if !r3601Contains(detailAttentionValuesFor(t, r, "mwaa"), code) {
				t.Errorf("the detail Attention block does not show %q", code)
			}
			return
		}
		t.Fatalf("no mwaa row %s", fixtures.BrokenAirflowUpdateFailedID)
	})

	t.Run("ecs_tasks", func(t *testing.T) {
		td := r3601Type(t, "ecs_tasks")
		checked := 0
		for _, row := range t9bDemoRows(t) {
			if row.typ != "ecs_tasks" || row.res.Fields["stop_code"] != "TaskFailedToStart" {
				continue
			}
			checked++
			if got := r3601StatusCell(td, row.res); got != "stopped: TaskFailedToStart" {
				t.Errorf("ecs_tasks/%s Status cell = %q, want %q", row.res.ID, got, "stopped: TaskFailedToStart")
			}
		}
		if checked == 0 {
			t.Fatal("no demo ecs_tasks row stopped with TaskFailedToStart")
		}
	})
}

func r3601Contains(values []string, want string) bool {
	for _, v := range values {
		if strings.Contains(v, want) {
			return true
		}
	}
	return false
}

// r3601Internal is a word for a9s's own machinery that an operator has
// never been told: the passes, the code that runs them, the lanes.
var r3601Internal = regexp.MustCompile(`(?i)\bwave ?[12]\b|\bwave2\b|\benrich(er|ers|ed|ment)?\b|\brelated-fetch\b`)

func r3601StringsIn(t *testing.T, pattern string, names map[string]bool) []string {
	t.Helper()
	files, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var out []string
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				wanted := names == nil && gd.Tok == token.CONST
				for _, n := range vs.Names {
					wanted = wanted || names[n.Name]
				}
				if !wanted {
					continue
				}
				ast.Inspect(vs, func(n ast.Node) bool {
					if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if s, err := strconv.Unquote(lit.Value); err == nil {
							out = append(out, s)
						}
					}
					return true
				})
			}
		}
	}
	return out
}

// A not-inspected headline, its sentence, a finding's phrase and detail,
// and a failure line are read by an operator who knows AWS, not a9s's
// insides: none of them names a pass, the code that runs it, or a lane.
func TestR3601_OperatorTextNamesNoInternalTerm(t *testing.T) {
	if awsclient.CheckDeadline != "stopped at the time limit" {
		t.Errorf("CheckDeadline = %q, want %q", awsclient.CheckDeadline, "stopped at the time limit")
	}
	headline, _ := t12NotInspectedSentence(t, awsclient.CheckDeadline)
	if headline != "~ Not inspected: stopped at the time limit" {
		t.Errorf("deadline headline = %q, want %q", headline, "~ Not inspected: stopped at the time limit")
	}

	texts := map[string][]string{}
	for _, cause := range t12DeclaredCauses(t) {
		texts["cause"] = append(texts["cause"], cause, awsclient.NotInspectedSentence(cause))
	}
	texts["cause sentence"] = r3601StringsIn(t, "../../core/aws/*.go", map[string]bool{"causeSentences": true, "causeFamilies": true, "notAnsweredSentence": true})
	texts["failure line"] = r3601StringsIn(t, "../../core/runtime/failure_line.go", nil)
	for _, td := range append(catalog.All(), catalog.AllChildren()...) {
		for _, f := range td.Findings {
			texts["finding "+string(f.Code)] = append(texts["finding "+string(f.Code)], f.Phrase, f.Detail)
		}
	}
	if len(texts["cause sentence"]) < 20 {
		t.Fatalf("read %d cause sentences; the scan is not reading core/aws", len(texts["cause sentence"]))
	}
	for where, list := range texts {
		for _, s := range list {
			if m := r3601Internal.FindString(s); m != "" {
				t.Errorf("%s names %q: %q", where, m, s)
			}
		}
	}
}

func r3601Denied(service, op string) error {
	return &smithy.OperationError{ServiceID: service, OperationName: op,
		Err: &smithy.GenericAPIError{Code: "UnauthorizedOperation", Message: "You are not authorized to perform this operation.", Fault: smithy.FaultClient}}
}

func r3601Flashes(intents []runtime.UIIntent) []string {
	var out []string
	for _, in := range intents {
		if f, ok := in.(runtime.FlashIntent); ok {
			out = append(out, f.Text)
		}
	}
	return out
}

// A failed background check or related-panel read flashes a line whose
// subject is the work in the words the release notes use for it, then the
// cause; the operator never sees the name of the code path that failed.
func TestR3601_FailureFlashNamesTheWorkNotTheLane(t *testing.T) {
	_, core := newTestControllerAndCore(t)
	const instance = "i-0123456789abcdef0"

	detail, _ := core.HandleEnrichDetailResult(runtime.EnrichDetailResultEvent{
		ResourceType: "ec2", ResourceID: instance, Err: r3601Denied("EC2", "DescribeInstanceAttribute"),
	})
	related, _ := core.HandleRelatedCheckResult(runtime.RelatedCheckResultEvent{
		ResourceType: "ec2", SourceResourceID: instance,
		LazyAddError: r3601Denied("EC2", "DescribeSecurityGroups"),
	})
	sweep, _ := core.HandleEvent(messages.EnrichmentChecked{
		ResourceType: "ec2", Err: r3601Denied("EC2", "DescribeInstanceStatus"),
	})
	cases := []struct {
		name, words string
		flashes     []string
	}{
		{"detail background check", "background check", r3601Flashes(detail)},
		{"list background check", "background check", r3601Flashes(sweep)},
		{"related panel read", "related panel", r3601Flashes(related)},
	}
	for _, tc := range cases {
		if len(tc.flashes) != 1 {
			t.Errorf("%s: %d flashes %q, want one", tc.name, len(tc.flashes), tc.flashes)
			continue
		}
		line := tc.flashes[0]
		if m := r3601Internal.FindString(line); m != "" {
			t.Errorf("%s flash %q names %q", tc.name, line, m)
		}
		if !strings.Contains(line, tc.words) {
			t.Errorf("%s flash %q does not name the work as %q", tc.name, line, tc.words)
		}
		if !strings.Contains(line, "UnauthorizedOperation") {
			t.Errorf("%s flash %q lost its cause", tc.name, line)
		}
	}
	if line := strings.Join(r3601Flashes(detail), ""); !strings.Contains(line, "ec2 "+instance) {
		t.Errorf("detail flash %q does not name the resource ec2 %s", line, instance)
	}
}
