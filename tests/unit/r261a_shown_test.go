package unit_test

// What the detail shows and copies is the value itself.

import (
	"bytes"
	"context"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/config"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/web"
)

// A row whose Key equals its Value is painted once by every lane, so the body
// alone decides that a phrase is a line and not a labelled fact. The facts
// under it keep their labels.
func TestR261a_Attention_APhraseRowIsOneLineInTheBody(t *testing.T) {
	row := resource.Resource{
		ID: "i-1", Name: "web", Type: "ec2", RawStruct: ec2types.Instance{InstanceId: aws.String("i-1")},
		Findings:         []domain.Finding{{Code: "ec2.public-address", Phrase: "public address", Severity: domain.SevWarn, Source: "wave1"}},
		AttentionDetails: map[domain.FindingCode]domain.AttentionDetail{"ec2.public-address": {Rows: []domain.DetailRow{{Label: "Address", Value: "203.0.113.7"}}}},
	}
	d := r261aOpen(t, "ec2", row, demo.NewServiceClients())
	d.sess.EnrichmentTruncatedIDs["ec2"] = map[string]string{row.ID: "DescribeInstanceStatus"}
	d.sweep(true)

	var phrases []string
	facts := map[string]string{}
	for _, f := range d.ctrl.Snapshot().Body.Detail.Fields {
		switch {
		case f.Path != "Attention" || !f.IsSubField:
		case f.IndentLevel > 1:
			facts[f.Key] = f.Value
		case f.Key != f.Value:
			t.Errorf("Attention row has key %q beside value %q: a lane that paints both says it twice", f.Key, f.Value)
			fallthrough
		default:
			phrases = append(phrases, f.Value)
		}
	}
	for _, want := range []string{"~ Public address", "~ R261a landed finding", "~ Not inspected: DescribeInstanceStatus"} {
		if n := r261aCount(phrases, want); n != 1 {
			t.Errorf("the phrase %q is in %d rows of %q, want one", want, n, phrases)
		}
	}
	if facts["Address"] != "203.0.113.7" || facts["Statement"] != "r261a-public-statement" {
		t.Errorf("the labelled facts are %v, want Address and Statement with their values", facts)
	}
}

// The page of the first demo instance, as the browser gets it.
func TestR261a_Attention_TheWebPagePrintsAPhraseOnce(t *testing.T) {
	token, err := web.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	srv := web.NewServer(demo.DemoProfile, demo.DemoRegion, "ec2", "127.0.0.1:0", token, true, true, false, config.SharedDefaultConfig(), "")
	ctx, cancel := context.WithCancel(context.Background())
	ready, served := make(chan struct{}), make(chan error, 1)
	go func() { served <- srv.ListenAndServe(ctx, ready) }()
	t.Cleanup(func() { cancel(); <-served })
	<-ready
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Timeout: 10 * time.Second, Jar: jar}
	do := func(method, path, body string) string {
		req, _ := http.NewRequestWithContext(t.Context(), method, "http://"+srv.Addr()+path, bytes.NewReader([]byte(body)))
		req.Header.Set("X-A9S-Token", token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close() //nolint:errcheck // a read body
		page, _ := io.ReadAll(resp.Body)
		return html.UnescapeString(string(page))
	}
	do(http.MethodGet, "/?token="+token, "")
	page := do(http.MethodPost, "/action", `{"kind":"select"}`)

	rows := regexp.MustCompile(`(?:<span class="field-key">([^<]*)</span>\s*)?<span class="field-value">[!~] ([^<]*)</span>`).FindAllStringSubmatch(page, -1)
	if len(rows) == 0 {
		t.Fatalf("the first demo instance has no Attention entry:\n%s", page)
	}
	for _, m := range rows {
		if m[1] != "" {
			t.Errorf("the page prints the phrase as %q and again as %q", m[1], m[2])
		}
	}
}

// A script that ends in a newline, copied without it, is another script.
func TestR261a_Copy_KeepsTheTrailingLineBreaks(t *testing.T) {
	const body = "Resources:\n  Vpc:\n    Type: AWS::EC2::VPC"
	for name, tail := range map[string]string{"none": "", "one": "\n", "three": "\n\n\n"} {
		for _, tc := range []struct {
			typ, path string
			row       func(text string) any
		}{
			{"cfn", "TemplateBody", func(text string) any {
				return awsclient.StackEnriched{Stack: cfntypes.Stack{StackName: aws.String("acme")}, TemplateBody: text}
			}},
			{"ec2", "UserData", func(text string) any {
				return awsclient.InstanceEnriched{Instance: ec2types.Instance{InstanceId: aws.String("i-1")}, UserData: text}
			}},
		} {
			t.Run(tc.typ+"/"+name, func(t *testing.T) {
				want := body + tail
				page := t261Open(t, tc.typ, resource.Resource{ID: "acme", Type: tc.typ, RawStruct: tc.row(want)}, tc.path)
				var copied []string
				for range 100 {
					vs := page.ctrl.Snapshot()
					if vs.Body.Detail.Fields[vs.Body.Detail.FieldCursor].Path == tc.path {
						copied = append(copied, vs.CopyText)
					}
					page.ctrl.Apply(app.Action{Kind: app.ActionMoveDown})
				}
				if len(copied) < 3 {
					t.Fatalf("the cursor stopped on %d rows of %s, want each line", len(copied), tc.path)
				}
				if i := slices.IndexFunc(copied, func(c string) bool { return c != want }); i >= 0 {
					t.Errorf("copy on row %d of %s = %q, want %q", i, tc.path, copied[i], want)
				}
			})
		}
	}
}
