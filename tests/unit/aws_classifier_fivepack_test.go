package unit_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	a9sruntime "github.com/k2m30/a9s/v3/core/runtime"
)

// fakeKMSFivepack drives FetchKMSKeysPage through the exact production code
// path (ListKeys -> ListAliases -> per-key DescribeKey), returning
// customer-managed keys in the three non-Enabled states documented in
// docs/resources/kms.md.
type fakeKMSFivepack struct {
	keys    []kmstypes.KeyListEntry
	byID    map[string]*kmstypes.KeyMetadata
	aliases []kmstypes.AliasListEntry
}

func (f *fakeKMSFivepack) ListKeys(_ context.Context, _ *kms.ListKeysInput, _ ...func(*kms.Options)) (*kms.ListKeysOutput, error) {
	return &kms.ListKeysOutput{Keys: f.keys, Truncated: false}, nil
}

func (f *fakeKMSFivepack) ListAliases(_ context.Context, _ *kms.ListAliasesInput, _ ...func(*kms.Options)) (*kms.ListAliasesOutput, error) {
	return &kms.ListAliasesOutput{Aliases: f.aliases, Truncated: false}, nil
}

func (f *fakeKMSFivepack) DescribeKey(_ context.Context, in *kms.DescribeKeyInput, _ ...func(*kms.Options)) (*kms.DescribeKeyOutput, error) {
	meta := f.byID[aws.ToString(in.KeyId)]
	return &kms.DescribeKeyOutput{KeyMetadata: meta}, nil
}

// The remaining methods satisfy awsclient.KMSAPI but are unused by
// FetchKMSKeysPage — this pin only exercises ListKeys/ListAliases/DescribeKey.
func (f *fakeKMSFivepack) GetKeyRotationStatus(_ context.Context, _ *kms.GetKeyRotationStatusInput, _ ...func(*kms.Options)) (*kms.GetKeyRotationStatusOutput, error) {
	return &kms.GetKeyRotationStatusOutput{}, nil
}

func (f *fakeKMSFivepack) ListGrants(_ context.Context, _ *kms.ListGrantsInput, _ ...func(*kms.Options)) (*kms.ListGrantsOutput, error) {
	return &kms.ListGrantsOutput{}, nil
}

func (f *fakeKMSFivepack) GetKeyPolicy(_ context.Context, _ *kms.GetKeyPolicyInput, _ ...func(*kms.Options)) (*kms.GetKeyPolicyOutput, error) {
	return &kms.GetKeyPolicyOutput{}, nil
}

func newFakeKMSFivepack() *fakeKMSFivepack {
	mk := func(id string, state kmstypes.KeyState) *kmstypes.KeyMetadata {
		return &kmstypes.KeyMetadata{
			KeyId:      aws.String(id),
			Arn:        aws.String("arn:aws:kms:us-east-1:123456789012:key/" + id),
			KeyState:   state,
			KeyManager: kmstypes.KeyManagerTypeCustomer,
		}
	}
	byID := map[string]*kmstypes.KeyMetadata{
		"key-disabled":         mk("key-disabled", kmstypes.KeyStateDisabled),
		"key-pending-deletion": mk("key-pending-deletion", kmstypes.KeyStatePendingDeletion),
		"key-unavailable":      mk("key-unavailable", kmstypes.KeyStateUnavailable),
	}
	return &fakeKMSFivepack{
		keys: []kmstypes.KeyListEntry{
			{KeyId: aws.String("key-disabled")},
			{KeyId: aws.String("key-pending-deletion")},
			{KeyId: aws.String("key-unavailable")},
		},
		byID: byID,
		aliases: []kmstypes.AliasListEntry{
			{AliasName: aws.String("alias/disabled-key"), TargetKeyId: aws.String("key-disabled")},
			{AliasName: aws.String("alias/pending-deletion-key"), TargetKeyId: aws.String("key-pending-deletion")},
			{AliasName: aws.String("alias/unavailable-key"), TargetKeyId: aws.String("key-unavailable")},
		},
	}
}

// TestColorKMS_RealFetcherReachesDocumentedBuckets drives the real
// FetchKMSKeysPage against Disabled/PendingDeletion/Unavailable customer
// keys and asserts the real td.ResolveColor("kms") lands each in the bucket
// docs/resources/kms.md documents: Disabled->Warning,
// PendingDeletion->Broken, Unavailable->Broken.
func TestColorKMS_RealFetcherReachesDocumentedBuckets(t *testing.T) {
	td := resource.FindResourceType("kms")
	if td == nil {
		t.Fatal("resource.FindResourceType(\"kms\") returned nil — kms type not registered")
	}
	if td.Color == nil {
		t.Fatal("kms ResourceTypeDef.Color is nil")
	}

	clients := &awsclient.ServiceClients{KMS: newFakeKMSFivepack()}
	result, err := awsclient.FetchKMSKeysPage(context.Background(), clients, "")
	if err != nil {
		t.Fatalf("FetchKMSKeysPage returned error: %v", err)
	}
	if len(result.Resources) != 3 {
		t.Fatalf("expected 3 fetched KMS keys, got %d", len(result.Resources))
	}

	byID := make(map[string]resource.Resource, len(result.Resources))
	for _, r := range result.Resources {
		byID[r.ID] = r
	}

	cases := []struct {
		id       string
		wantName string
		want     domain.Color
	}{
		{"key-disabled", "Warning", domain.ColorWarning},
		{"key-pending-deletion", "Broken", domain.ColorBroken},
		{"key-unavailable", "Broken", domain.ColorBroken},
	}

	for _, tc := range cases {
		r, ok := byID[tc.id]
		if !ok {
			t.Fatalf("fetched resources missing expected id %q", tc.id)
		}
		got := td.ResolveColor(r)
		if got != tc.want {
			t.Errorf("kms %s: ResolveColor = %v, want %v (%s) per docs/resources/kms.md §3.2 "+
				"(Fields[\"status\"]=%q, Fields[\"key_state\"]=%q)",
				tc.id, got, tc.want, tc.wantName, r.Fields["status"], r.Fields["key_state"])
		}
	}
}

// TestColorIAMUser_ConsoleUserWithoutMFAClassifiesBroken drives the real
// FetchIAMUsersPage against the demo IAM fixtures (alice.johnson: a console
// user with PasswordLastUsed set and zero registered MFA devices — see
// core/demo/fixtures/iam.go) and the real Wave-2 EnrichIAMUserMFA
// enricher, then asserts the real td.ResolveColor("iam-user") lands
// alice.johnson in the Broken bucket per docs/resources/iam-user.md
// ("GetLoginProfile(UserName) returns a profile AND ListMFADevices(UserName)
// returns MFADevices==[] -> State bucket: Broken").
func TestColorIAMUser_ConsoleUserWithoutMFAClassifiesBroken(t *testing.T) {
	td := resource.FindResourceType("iam-user")
	if td == nil {
		t.Fatal("resource.FindResourceType(\"iam-user\") returned nil — iam-user type not registered")
	}
	if td.Color == nil {
		t.Fatal("iam-user ResourceTypeDef.Color is nil")
	}

	clients := demo.NewServiceClients()
	fetchResult, err := awsclient.FetchIAMUsersPage(context.Background(), clients.IAM, "")
	if err != nil {
		t.Fatalf("FetchIAMUsersPage returned error: %v", err)
	}

	var alice *resource.Resource
	for i := range fetchResult.Resources {
		if fetchResult.Resources[i].Fields["user_name"] == "alice.johnson" {
			alice = &fetchResult.Resources[i]
			break
		}
	}
	if alice == nil {
		t.Fatal("demo IAM fixtures missing expected console-user-without-MFA fixture \"alice.johnson\" " +
			"(core/demo/fixtures/iam.go ConsoleUsers)")
	}

	enricher, ok := awsclient.Wave2EnricherFor("iam-user")
	if !ok || len(enricher.Signals) == 0 {
		t.Fatal("iam-user has no registered Wave-2 enricher — expected EnrichIAMUserMFA")
	}
	cache := resource.ResourceCache{"iam-user": resource.ResourceCacheEntry{Resources: fetchResult.Resources}}
	enrichResult, err := enricher.Run(context.Background(), clients, fetchResult.Resources, cache, false, nil)
	if err != nil {
		t.Fatalf("iam-user Wave-2 enricher returned error: %v", err)
	}
	findings, hasFinding := enrichResult.Findings[alice.ID]
	if !hasFinding || len(findings) == 0 || findings[0].Severity != domain.SevBroken {
		t.Fatalf("expected alice.johnson to carry a Broken wave2 finding (console user without MFA, "+
			"CIS IAM.5) from EnrichIAMUserMFA, got finding=%+v hasFinding=%v", findings, hasFinding)
	}
	// The fold is what production applies, so the classifier below sees the
	// same row the list does. Appending the finding by hand would skip the
	// stale-wave2 strip and the AttentionDetails re-keying.
	a9sruntime.ApplyWave2ToRow(alice, *td, enrichResult.Findings, enrichResult.AttentionDetails)

	// Mirror production's field-update application (Controller.ApplyListFieldUpdates
	// -> applyFieldUpdatesToSlice in core/app/list_body.go): FieldUpdates is a
	// distinct merge step from the Findings append above, keyed by resource ID.
	if kv, ok := enrichResult.FieldUpdates[alice.ID]; ok {
		if alice.Fields == nil {
			alice.Fields = make(map[string]string, len(kv))
		}
		maps.Copy(alice.Fields, kv)
	}

	got := td.ResolveColor(*alice)
	if got != domain.ColorBroken {
		t.Errorf("iam-user alice.johnson: ResolveColor = %v, want %v (Broken) per "+
			"docs/resources/iam-user.md §3.2 console-login-without-MFA signal "+
			"(Fields[\"has_console_password\"]=%q)",
			got, domain.ColorBroken, alice.Fields["has_console_password"])
	}
}

// fakeLambdaFivepack answers as Lambda does: ListFunctions without State or
// LastUpdateStatus, GetFunction with them, no resource policy, no URL.
type fakeLambdaFivepack struct {
	awsclient.LambdaAPI
	functions []lambdatypes.FunctionConfiguration
}

func (f *fakeLambdaFivepack) ListFunctions(_ context.Context, _ *lambda.ListFunctionsInput, _ ...func(*lambda.Options)) (*lambda.ListFunctionsOutput, error) {
	out := make([]lambdatypes.FunctionConfiguration, len(f.functions))
	for i, fn := range f.functions {
		fn.State, fn.LastUpdateStatus = "", ""
		out[i] = fn
	}
	return &lambda.ListFunctionsOutput{Functions: out}, nil
}

func (f *fakeLambdaFivepack) GetFunction(_ context.Context, in *lambda.GetFunctionInput, _ ...func(*lambda.Options)) (*lambda.GetFunctionOutput, error) {
	for _, fn := range f.functions {
		if aws.ToString(fn.FunctionName) == aws.ToString(in.FunctionName) {
			return &lambda.GetFunctionOutput{Configuration: &fn}, nil
		}
	}
	return nil, lambdaNotFound()
}

func (f *fakeLambdaFivepack) GetPolicy(_ context.Context, _ *lambda.GetPolicyInput, _ ...func(*lambda.Options)) (*lambda.GetPolicyOutput, error) {
	return nil, lambdaNotFound()
}

func (f *fakeLambdaFivepack) ListFunctionUrlConfigs(_ context.Context, _ *lambda.ListFunctionUrlConfigsInput, _ ...func(*lambda.Options)) (*lambda.ListFunctionUrlConfigsOutput, error) {
	return &lambda.ListFunctionUrlConfigsOutput{}, nil
}

// TestColorLambda_RealFetcherReachesDimAndHealthy drives the real
// FetchLambdaFunctionsPage and the type's wave-2 pass (which reads State
// through GetFunction) against an Active function that has a
// DeadLetterConfig set (should classify Healthy) and an Inactive function
// (should classify Dim per docs/resources/lambda.md
// "State in Inactive -> Dim"), and asserts the real td.ResolveColor("lambda")
// reaches both buckets.
func TestColorLambda_RealFetcherReachesDimAndHealthy(t *testing.T) {
	td := resource.FindResourceType("lambda")
	if td == nil {
		t.Fatal("resource.FindResourceType(\"lambda\") returned nil — lambda type not registered")
	}
	if td.Color == nil {
		t.Fatal("lambda ResourceTypeDef.Color is nil")
	}

	functions := []lambdatypes.FunctionConfiguration{
		{
			FunctionName:     aws.String("healthy-with-dlq"),
			FunctionArn:      aws.String("arn:aws:lambda:us-east-1:123456789012:function:healthy-with-dlq"),
			Runtime:          lambdatypes.RuntimeNodejs24x,
			State:            lambdatypes.StateActive,
			LastUpdateStatus: lambdatypes.LastUpdateStatusSuccessful,
			DeadLetterConfig: &lambdatypes.DeadLetterConfig{
				TargetArn: aws.String("arn:aws:sqs:us-east-1:123456789012:dead-letter-queue"),
			},
		},
		{
			FunctionName:     aws.String("idle-inactive"),
			FunctionArn:      aws.String("arn:aws:lambda:us-east-1:123456789012:function:idle-inactive"),
			Runtime:          lambdatypes.RuntimeNodejs24x,
			State:            lambdatypes.StateInactive,
			LastUpdateStatus: lambdatypes.LastUpdateStatusSuccessful,
			DeadLetterConfig: &lambdatypes.DeadLetterConfig{
				TargetArn: aws.String("arn:aws:sqs:us-east-1:123456789012:dead-letter-queue"),
			},
		},
	}

	fake := &fakeLambdaFivepack{functions: functions}
	fetchResult, err := awsclient.FetchLambdaFunctionsPage(context.Background(), fake, "")
	if err != nil {
		t.Fatalf("FetchLambdaFunctionsPage returned error: %v", err)
	}
	if len(fetchResult.Resources) != 2 {
		t.Fatalf("expected 2 fetched Lambda functions, got %d", len(fetchResult.Resources))
	}
	wave2, err := awsclient.EnrichLambdaPosture(context.Background(), &awsclient.ServiceClients{Lambda: fake}, fetchResult.Resources, nil)
	if err != nil {
		t.Fatalf("EnrichLambdaPosture returned error: %v", err)
	}

	byID := make(map[string]resource.Resource, len(fetchResult.Resources))
	for _, r := range fetchResult.Resources {
		r.Fields = maps.Clone(r.Fields)
		maps.Copy(r.Fields, wave2.FieldUpdates[r.ID])
		a9sruntime.ApplyWave2ToRow(&r, *td, wave2.Findings, wave2.AttentionDetails)
		byID[r.ID] = r
	}

	cases := []struct {
		id       string
		wantName string
		want     domain.Color
	}{
		{"healthy-with-dlq", "Healthy", domain.ColorHealthy},
		{"idle-inactive", "Dim", domain.ColorDim},
	}

	for _, tc := range cases {
		r, ok := byID[tc.id]
		if !ok {
			t.Fatalf("fetched resources missing expected id %q", tc.id)
		}
		got := td.ResolveColor(r)
		if got != tc.want {
			t.Errorf("lambda %s: ResolveColor = %v, want %v (%s) per docs/resources/lambda.md §3.1 "+
				"(Fields[\"state\"]=%q, Fields[\"dlq_target_arn\"]=%q)",
				tc.id, got, tc.want, tc.wantName, r.Fields["state"], r.Fields["dlq_target_arn"])
		}
	}
}

// TestColorRedis_NoUnreachableDeletedBranch is a source-scan pin: it parses
// core/aws/catalog_databases.go's colorRedis function body and asserts
// it never compares a phrase/status string against the literal "deleted".
// Redis has no deleted/dim state: ElastiCache stops returning a torn-down
// replication group from DescribeReplicationGroups rather than reporting a
// "deleted" status, and computeRedisFindings produces only the in-progress
// "deleting" form.
func TestColorRedis_NoUnreachableDeletedBranch(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed — cannot locate test file")
	}
	repoRoot := filepath.Join(filepath.Dir(thisFile), "..", "..")
	targetFile := filepath.Join(repoRoot, "core", "aws", "catalog_databases.go")

	fset := token.NewFileSet()
	src, err := parser.ParseFile(fset, targetFile, nil, 0)
	if err != nil {
		t.Fatalf("parse error in %s: %v", targetFile, err)
	}

	var found *ast.FuncDecl
	for _, decl := range src.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name == nil {
			continue
		}
		if fn.Name.Name == "colorRedis" {
			found = fn
			break
		}
	}
	if found == nil {
		t.Fatalf("colorRedis function declaration not found in %s", targetFile)
	}
	if found.Body == nil {
		t.Fatal("colorRedis has no body")
	}

	var hasDeletedLiteral bool
	ast.Inspect(found.Body, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		if strings.Trim(lit.Value, "\"`") == "deleted" {
			hasDeletedLiteral = true
		}
		return true
	})

	if hasDeletedLiteral {
		t.Errorf("colorRedis (core/aws/catalog_databases.go) still compares a status/phrase string "+
			"against the literal \"deleted\", but docs/resources/redis.md §3.1/§3.2/§5 document no "+
			"deleted/dim state for redis — real ElastiCache never reports a \"deleted\" status "+
			"(torn-down replication groups simply stop appearing in DescribeReplicationGroups), and "+
			"computeRedisFindings has no case that produces that phrase. This branch is dead and "+
			"structurally unreachable; remove it from colorRedis in %s", targetFile)
	}
}

// TestNoOrphanedIssueEnrichmentFunctions walks every core/aws/
// *_issue_enrichment.go Enrich* top-level function declaration and asserts
// each one is reachable from at least one registered
// catalog.ResourceTypeDef.Wave2 field (cast to awsclient.IssueEnricher) via
// the catalog literals — either directly (it runs the signal list a
// catalog literal registers as its Wave2 Signals) or one level of indirection
// (it is called by name from inside such a function's body, the "combiner"
// pattern used by
// e.g. EnrichCFNCombined, which fans out to EnrichCFNStackEvents and
// EnrichCFNDrift). This is the source-scan analog of
// TestNoSingleCallListAPIEnrichers (enrichment_pagination_audit_test.go):
// a new orphaned enricher — implemented but never wired to any type,
// directly or via a combiner — fails this test.
func TestNoOrphanedIssueEnrichmentFunctions(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller(0) failed — cannot locate test file")
	}
	repoRoot := filepath.Join(filepath.Dir(thisFile), "..", "..")

	matches, err := filepath.Glob(filepath.Join(repoRoot, "core", "aws", "*_issue_enrichment.go"))
	if err != nil {
		t.Fatalf("filepath.Glob failed: %v", err)
	}
	if len(matches) == 0 {
		t.Fatal("filepath.Glob returned zero matches for core/aws/*_issue_enrichment.go — check repo layout")
	}

	fset := token.NewFileSet()

	// declByName holds every Enrich* function's AST body, and callers.go
	// tracks which Enrich* identifiers each Enrich* function calls by name —
	// this lets an orphan check walk one level of indirection through
	// combiner functions like EnrichCFNCombined.
	declByName := make(map[string]*ast.FuncDecl)
	callsByFunc := make(map[string]map[string]bool)
	var declOrder []string
	fileOf := make(map[string]string)

	for _, filePath := range matches {
		if strings.HasSuffix(filePath, "_test.go") {
			continue
		}
		src, parseErr := parser.ParseFile(fset, filePath, nil, 0)
		if parseErr != nil {
			t.Fatalf("parse error in %s: %v", filePath, parseErr)
		}
		baseName := filepath.Base(filePath)

		for _, decl := range src.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name == nil || fn.Body == nil {
				continue
			}
			if !strings.HasPrefix(fn.Name.Name, "Enrich") {
				continue
			}
			declByName[fn.Name.Name] = fn
			declOrder = append(declOrder, fn.Name.Name)
			fileOf[fn.Name.Name] = baseName

			calls := make(map[string]bool)
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if ident, ok := call.Fun.(*ast.Ident); ok && strings.HasPrefix(ident.Name, "Enrich") {
					calls[ident.Name] = true
				}
				return true
			})
			callsByFunc[fn.Name.Name] = calls
		}
	}

	registeredSignals := make(map[string]bool)
	catalogs, err := filepath.Glob(filepath.Join(repoRoot, "core", "aws", "catalog_*.go"))
	if err != nil {
		t.Fatalf("filepath.Glob failed: %v", err)
	}
	for _, filePath := range catalogs {
		src, parseErr := parser.ParseFile(fset, filePath, nil, 0)
		if parseErr != nil {
			t.Fatalf("parse error in %s: %v", filePath, parseErr)
		}
		ast.Inspect(src, func(n ast.Node) bool {
			if kv, ok := n.(*ast.KeyValueExpr); ok {
				if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Signals" {
					if v, ok := kv.Value.(*ast.Ident); ok {
						registeredSignals[v.Name] = true
					}
				}
			}
			return true
		})
	}
	registered := make(map[string]bool)
	for name, fn := range declByName {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if ident, ok := n.(*ast.Ident); ok && registeredSignals[ident.Name] {
				registered[name] = true
			}
			return true
		})
	}

	reachable := make(map[string]bool, len(registered))
	for name := range registered {
		reachable[name] = true
	}
	for callerName := range registered {
		for callee := range callsByFunc[callerName] {
			if _, isEnrichDecl := declByName[callee]; isEnrichDecl {
				reachable[callee] = true
			}
		}
	}

	var orphans []string
	for _, name := range declOrder {
		if !reachable[name] {
			orphans = append(orphans, fileOf[name]+": "+name)
		}
	}

	if len(orphans) > 0 {
		t.Errorf("orphaned Enrich* function(s) in core/aws/*_issue_enrichment.go — implemented but not "+
			"reachable (directly or via a one-level combiner call) from any registered "+
			"catalog.ResourceTypeDef.Wave2 field: %v. Either wire the function to a catalog entry's Wave2 "+
			"field (directly or via a combiner) or delete it (and its dedicated tests) — dead enrichment "+
			"code with no catalog wiring can never run in production. See docs/resources/dbi.md §4 and "+
			"docs/resources/dbc.md §3.2/§4 for the pending-maintenance signals already served by "+
			"EnrichDBIMaintenance / EnrichDBCMaintenance.", orphans)
	}
}
