package unit_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/resource"
)

// User data is a script: its lines, blank lines and indentation are what the
// instance runs, so the page shows them as written, one row each, and copy
// hands over the whole script from any of them.
func TestT261_DetailShowsAScriptOnItsLines(t *testing.T) {
	const script = "#!/bin/sh\r\n\r\nif true; then\r\n   echo 'conf: {\"a\":1}'\r\n\tName: x\r\nfi\r\n"
	want := []string{"#!/bin/sh", "", "if true; then", "   echo 'conf: {\"a\":1}'", "    Name: x", "fi"}
	row := resource.Resource{ID: "i-1", Type: "ec2", RawStruct: awsclient.InstanceEnriched{
		Instance: ec2types.Instance{InstanceId: aws.String("i-1")}, UserData: script,
	}}
	page := t261Open(t, "ec2", row)

	rows := func() []app.FieldRow {
		var got []app.FieldRow
		for _, f := range page.ctrl.Snapshot().Body.Detail.Fields {
			if f.Path == "UserData" {
				got = append(got, f)
			}
		}
		return got
	}
	got := rows()
	if len(got) == 0 || !got[0].IsHeader || got[0].Key != "UserData" {
		t.Fatalf("UserData rows = %+v, want a header over the script", got)
	}
	var lines []string
	for _, f := range got[1:] {
		lines = append(lines, f.Value)
	}
	if !slices.Equal(lines, want) {
		t.Errorf("UserData lines = %q, want %q", lines, want)
	}

	// The cursor walks every line, and copy on the header or on a line gives the script.
	whole := strings.Join(want, "\n") + "\n"
	visited := 0
	for range 200 {
		body := page.ctrl.Snapshot().Body.Detail
		if body.Fields[body.FieldCursor].Path == "UserData" {
			visited++
			if content, _ := page.ctrl.CopyContent(); content != whole {
				t.Errorf("copy on row %d = %q, want the whole script", body.FieldCursor, content)
			}
		}
		page.ctrl.Apply(app.Action{Kind: app.ActionMoveDown})
	}
	if visited < len(want) {
		t.Errorf("the cursor stopped on %d UserData rows, want at least %d", visited, len(want))
	}
}

// A YAML template is shown as the author wrote it, comments and blank lines
// included.
func TestT261_DetailShowsAYAMLTemplateOnItsLines(t *testing.T) {
	const template = "# network\nResources:\n  Vpc:\n    Type: AWS::EC2::VPC\n\n    Properties: {CidrBlock: 10.0.0.0/16}\n"
	row := resource.Resource{ID: "s", Type: "cfn", RawStruct: awsclient.StackEnriched{
		Stack: cfntypes.Stack{StackName: aws.String("s")}, TemplateBody: template,
	}}
	page := t261Open(t, "cfn", row, "TemplateBody")
	want := "TemplateBody=\n=" + strings.ReplaceAll(strings.TrimSuffix(template, "\n"), "\n", "\n=")
	if got := page.value(t, "TemplateBody"); got != want {
		t.Errorf("TemplateBody rows = %q, want %q", got, want)
	}
}
