package unit_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const iamPolicyPath = "../../docs/iam-policy.json"

// iamPrefix holds the services whose IAM prefix is not their SDK package name.
var iamPrefix = map[string]string{
	"apigatewayv2":           "apigateway",
	"cloudwatchlogs":         "logs",
	"costexplorer":           "ce",
	"docdb":                  "rds",
	"efs":                    "elasticfilesystem",
	"elasticloadbalancingv2": "elasticloadbalancing",
	"eventbridge":            "events",
	"mwaa":                   "airflow",
	"opensearch":             "es",
	"sesv2":                  "ses",
	"sfn":                    "states",
}

// iamActions holds the operations that need another action than
// "<prefix>:<operation>", from the AWS service authorization reference
// (https://servicereference.us-east-1.amazonaws.com/).
var iamActions = map[string][]string{
	"cloudformation.DescribeStacks":         {"cloudformation:DescribeStacks", "cloudformation:ListStacks"},
	"s3.GetBucketCors":                      {"s3:GetBucketCORS"},
	"s3.GetBucketEncryption":                {"s3:GetEncryptionConfiguration"},
	"s3.GetBucketLifecycleConfiguration":    {"s3:GetLifecycleConfiguration"},
	"s3.GetBucketNotificationConfiguration": {"s3:GetBucketNotification"},
	"s3.GetObjectLockConfiguration":         {"s3:GetBucketObjectLockConfiguration"},
	"s3.GetPublicAccessBlock":               {"s3:GetBucketPublicAccessBlock"},
	"s3.HeadBucket":                         {"s3:ListBucket"},
	"s3.ListBuckets":                        {"s3:ListAllMyBuckets"},
	"s3.ListObjectsV2":                      {"s3:ListBucket"},
	"s3control.GetPublicAccessBlock":        {"s3:GetAccountPublicAccessBlock"},
	"wafv2.GetWebACLForResource":            {"wafv2:GetWebACLForResource", "elasticloadbalancing:GetLoadBalancerWebACL"},
	// One call per protected resource type, each authorized by its own service:
	// https://docs.aws.amazon.com/waf/latest/developerguide/security_iam_service-with-iam.html
	"wafv2.ListResourcesForWebACL": {
		"wafv2:ListResourcesForWebACL",
		"amplify:ListResourcesForWebACL",
		"amplifygen3:ListResourcesForWebACL",
		"apprunner:ListAssociatedServicesForWebAcl",
		"appsync:ListResourcesForWebACL",
		"bedrock-agentcore:GatewayListResourcesForWebACL",
		"cognito-idp:ListResourcesForWebACL",
		"ec2:DescribeVerifiedAccessInstanceWebAclAssociations",
		"elasticloadbalancing:DescribeWebACLAssociation",
		"elasticloadbalancing:ListProxyWafAssociations",
	},
}

// iamActionsFor returns the IAM actions one SDK operation needs. API Gateway
// authorizes its reads by HTTP verb; ListRoutingRules has its own action.
func iamActionsFor(pkg, op string) []string {
	if a, ok := iamActions[pkg+"."+op]; ok {
		return a
	}
	if strings.HasPrefix(pkg, "apigateway") && op != "ListRoutingRules" {
		return []string{"apigateway:GET"}
	}
	prefix := pkg
	if p, ok := iamPrefix[pkg]; ok {
		prefix = p
	}
	return []string{prefix + ":" + op}
}

// calledOperations collects "<sdk package>.<Operation>" for every
// <Operation>Input type the production code names.
func calledOperations(t *testing.T) []string {
	t.Helper()
	const sdk = "github.com/aws/aws-sdk-go-v2/service/"
	set := map[string]bool{}
	err := filepath.WalkDir("../../core", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "demo" {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		services := map[string]string{}
		for _, imp := range file.Imports {
			full, _ := strconv.Unquote(imp.Path.Value)
			svc, ok := strings.CutPrefix(full, sdk)
			if !ok || strings.Contains(svc, "/") {
				continue
			}
			name := svc
			if imp.Name != nil {
				name = imp.Name.Name
			}
			services[name] = svc
		}
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || services[id.Name] == "" {
				return true
			}
			if op, ok := strings.CutSuffix(sel.Sel.Name, "Input"); ok {
				set[services[id.Name]+"."+op] = true
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(set))
}

// calledIAMActions is the actions the called operations need.
func calledIAMActions(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, called := range calledOperations(t) {
		pkg, op, _ := strings.Cut(called, ".")
		out = append(out, iamActionsFor(pkg, op)...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

type iamStatement struct {
	Sid      string
	Effect   string
	Action   []string
	Resource []string
}

type iamPolicy struct {
	Version   string
	Statement []iamStatement
}

// apiGatewayPaths leaves out /apikeys, whose GET returns key values.
var apiGatewayPaths = []string{
	"arn:aws:apigateway:*::/apis*",
	"arn:aws:apigateway:*::/domainnames*",
	"arn:aws:apigateway:*::/restapis*",
	"arn:aws:apigateway:*::/vpclinks*",
}

// TestIAMPolicyMatchesCalls: a role with docs/iam-policy.json can make every
// AWS call a9s makes, and no other. UPDATE_GOLDEN=1 rewrites the file; the
// Minimal IAM Profile wiki page carries a copy of it.
func TestIAMPolicyMatchesCalls(t *testing.T) {
	called := calledIAMActions(t)
	want := iamPolicy{Version: "2012-10-17", Statement: []iamStatement{
		{Sid: "A9sRead", Effect: "Allow", Resource: []string{"*"},
			Action: slices.DeleteFunc(slices.Clone(called), func(a string) bool { return a == "apigateway:GET" })},
		{Sid: "A9sReadAPIGateway", Effect: "Allow", Resource: apiGatewayPaths, Action: []string{"apigateway:GET"}},
	}}
	wantJSON, err := json.MarshalIndent(want, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	wantJSON = append(wantJSON, '\n')
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err = os.WriteFile(iamPolicyPath, wantJSON, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	raw, err := os.ReadFile(iamPolicyPath)
	if err != nil {
		t.Fatal(err)
	}
	var got iamPolicy
	if err = json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	var granted []string
	for _, s := range got.Statement {
		granted = append(granted, s.Action...)
	}
	for _, a := range called {
		if !slices.Contains(granted, a) {
			t.Errorf("a9s calls %s, but %s does not grant it", a, iamPolicyPath)
		}
	}
	for _, a := range granted {
		if !slices.Contains(called, a) {
			t.Errorf("%s grants %s, but a9s does not call it", iamPolicyPath, a)
		}
	}
	if string(raw) != string(wantJSON) {
		t.Errorf("%s is not what UPDATE_GOLDEN=1 writes", iamPolicyPath)
	}

	// An inline role policy is limited to 10,240 characters without whitespace.
	compact, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if len(compact) > 10240 {
		t.Errorf("the policy has %d characters, over the 10,240 of an inline role policy", len(compact))
	}
	t.Logf("%d actions, %d characters", len(granted), len(compact))
}
