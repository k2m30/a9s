package unit

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// serialReads finds the AWS requests a package sends from inside a loop: made
// in the loop's body, through a function of the package, or through a function
// value (a closure, a parameter, a struct field) that sends one.
type serialReads struct {
	pkg *packages.Package
	// sends names an AWS operation that calling the function, or the function
	// value held in the variable, can send.
	sends map[types.Object]string
	// gives names one that a function value the function returns can send.
	gives map[types.Object]string
	// fed names one that the function values callers hand to a parameter can
	// send, for a parameter in runsParam: one its function runs.
	fed       map[types.Object]string
	runsParam map[types.Object]bool
	isParam   map[types.Object]bool
}

// serialRead is one operation sent from the loops of one function.
type serialRead struct{ fn, op, at string }

func newSerialReads(pkg *packages.Package) *serialReads {
	s := &serialReads{
		pkg:   pkg,
		sends: map[types.Object]string{}, gives: map[types.Object]string{}, fed: map[types.Object]string{},
		runsParam: map[types.Object]bool{}, isParam: map[types.Object]bool{},
	}
	for _, o := range pkg.TypesInfo.Defs {
		if fn, ok := o.(*types.Func); ok {
			params := fn.Type().(*types.Signature).Params()
			for i := range params.Len() {
				if _, isFunc := params.At(i).Type().Underlying().(*types.Signature); isFunc {
					s.isParam[params.At(i)] = true
				}
			}
		}
	}
	for {
		before := len(s.sends) + len(s.gives) + len(s.fed) + len(s.runsParam)
		for _, f := range pkg.Syntax {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
					s.learnFunc(fd)
				}
			}
			ast.Inspect(f, func(n ast.Node) bool { s.learnValues(n); return true })
		}
		if len(s.sends)+len(s.gives)+len(s.fed)+len(s.runsParam) == before {
			return s
		}
	}
}

func note(m map[types.Object]string, o types.Object, op string) {
	if o != nil && op != "" && m[o] == "" {
		m[o] = op
	}
}

func (s *serialReads) learnFunc(fd *ast.FuncDecl) {
	fn := s.pkg.TypesInfo.Defs[fd.Name]
	inspectStack(fd.Body, func(n ast.Node, stack []ast.Node) {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return
		}
		if op := s.opOf(call); op != "" {
			if s.runsInPlace(stack) {
				note(s.sends, fn, op)
			} else {
				note(s.gives, fn, op)
			}
		}
		if v := s.callee(call); s.isParam[v] {
			s.runsParam[v] = true
		}
		s.eachRunParam(call, func(_ types.Object, arg ast.Expr) {
			if v := s.object(arg); s.isParam[v] {
				s.runsParam[v] = true
			}
		})
	})
}

// eachRunParam visits the parameters of the function call names that the
// function runs, with the argument each one gets.
func (s *serialReads) eachRunParam(call *ast.CallExpr, visit func(param types.Object, arg ast.Expr)) {
	fn, ok := s.callee(call).(*types.Func)
	if !ok || fn.Pkg() != s.pkg.Types {
		return
	}
	params := fn.Type().(*types.Signature).Params()
	for i, a := range call.Args {
		if i < params.Len() && s.runsParam[params.At(i)] {
			visit(params.At(i), a)
		}
	}
}

// learnValues follows a function value into the variable, field or parameter
// that receives it.
func (s *serialReads) learnValues(n ast.Node) {
	info := s.pkg.TypesInfo
	switch n := n.(type) {
	case *ast.AssignStmt:
		for i, l := range n.Lhs {
			r := n.Rhs[0]
			if len(n.Rhs) == len(n.Lhs) {
				r = n.Rhs[i]
			}
			var o types.Object
			switch l := l.(type) {
			case *ast.Ident:
				if o = info.Defs[l]; o == nil {
					o = info.Uses[l]
				}
			case *ast.SelectorExpr:
				o = info.Uses[l.Sel]
			}
			s.learnValue(o, r)
		}
	case *ast.ValueSpec:
		for i, name := range n.Names {
			if i < len(n.Values) {
				s.learnValue(info.Defs[name], n.Values[i])
			}
		}
	case *ast.KeyValueExpr:
		if id, ok := n.Key.(*ast.Ident); ok {
			s.learnValue(info.Uses[id], n.Value)
		}
	case *ast.CallExpr:
		s.eachRunParam(n, func(param types.Object, arg ast.Expr) {
			op := s.valueOp(arg)
			if op == "" {
				op = s.fed[s.object(arg)]
			}
			note(s.fed, param, op)
		})
	}
}

func (s *serialReads) learnValue(o types.Object, value ast.Expr) {
	v, ok := o.(*types.Var)
	if !ok || s.isParam[v] {
		return
	}
	if _, isFunc := v.Type().Underlying().(*types.Signature); isFunc {
		note(s.sends, v.Origin(), s.valueOp(value))
	}
}

// valueOp is the operation that calling the function value e can send.
func (s *serialReads) valueOp(e ast.Expr) string {
	switch e := ast.Unparen(e).(type) {
	case *ast.FuncLit:
		op := ""
		inspectStack(e.Body, func(n ast.Node, stack []ast.Node) {
			if call, ok := n.(*ast.CallExpr); ok && op == "" && s.runsInPlace(stack) {
				op = s.opOf(call)
			}
		})
		return op
	case *ast.CallExpr:
		if fn, ok := s.callee(e).(*types.Func); ok && fn.Pkg() != nil && strings.HasSuffix(fn.Pkg().Path(), "/core/resource") && strings.HasSuffix(fn.Name(), "Fetcher") {
			return "a registered fetcher"
		}
		return s.gives[s.callee(e)]
	default:
		return s.objectOp(s.object(e))
	}
}

func (s *serialReads) object(e ast.Expr) types.Object {
	e = ast.Unparen(e)
	switch x := e.(type) {
	case *ast.IndexExpr:
		e = x.X
	case *ast.IndexListExpr:
		e = x.X
	}
	var o types.Object
	switch x := e.(type) {
	case *ast.Ident:
		o = s.pkg.TypesInfo.Uses[x]
	case *ast.SelectorExpr:
		o = s.pkg.TypesInfo.Uses[x.Sel]
	}
	switch o := o.(type) {
	case *types.Func:
		return o.Origin()
	case *types.Var:
		return o.Origin()
	}
	return nil
}

func (s *serialReads) callee(call *ast.CallExpr) types.Object { return s.object(call.Fun) }

// opOf is the operation call can send. What a function sends only by running
// a parameter is the caller's doing: the argument decides it.
func (s *serialReads) opOf(call *ast.CallExpr) string {
	if lit, ok := ast.Unparen(call.Fun).(*ast.FuncLit); ok {
		return s.valueOp(lit)
	}
	for _, a := range call.Args {
		if lit, ok := ast.Unparen(a).(*ast.FuncLit); ok && !s.isBuiltin(call) {
			if op := s.valueOp(lit); op != "" {
				return op
			}
		}
	}
	if fn := s.callee(call); fn != nil && readsOnce[fn.Name()] != "" {
		return ""
	}
	op := ""
	s.eachRunParam(call, func(_ types.Object, arg ast.Expr) {
		if op == "" {
			op = s.valueOp(arg)
		}
	})
	if op != "" {
		return op
	}
	return s.objectOp(s.callee(call))
}

// objectOp: an SDK operation is a method that answers (*<Op>Output, error).
func (s *serialReads) objectOp(o types.Object) string {
	if fn, ok := o.(*types.Func); ok {
		if sig := fn.Type().(*types.Signature); sig.Recv() != nil && sig.Results().Len() == 2 {
			if ptr, ok := sig.Results().At(0).Type().(*types.Pointer); ok {
				if named, ok := ptr.Elem().(*types.Named); ok && named.Obj().Name() == fn.Name()+"Output" &&
					named.Obj().Pkg() != nil && strings.HasPrefix(named.Obj().Pkg().Path(), "github.com/aws/aws-sdk-go-v2/service/") {
					return fn.Name()
				}
			}
		}
	}
	return s.sends[o]
}

// runsInPlace reports whether the last node of stack runs when the first one
// does. A closure called on the spot or handed to a call does; one that is
// returned or stored runs where its holder is called.
func (s *serialReads) runsInPlace(stack []ast.Node) bool {
	for i, n := range stack {
		if _, ok := n.(*ast.FuncLit); !ok {
			continue
		}
		if i == 0 {
			return false
		}
		if call, ok := stack[i-1].(*ast.CallExpr); !ok || s.isBuiltin(call) {
			return false
		}
	}
	return true
}

// isBuiltin: append keeps a function value, it does not run it.
func (s *serialReads) isBuiltin(call *ast.CallExpr) bool {
	return s.pkg.TypesInfo.Types[call.Fun].IsBuiltin()
}

// loops lists the operations sent from inside a loop, one entry per function
// and operation, sorted.
func (s *serialReads) loops(fset *token.FileSet) []serialRead {
	found := map[[2]string]serialRead{}
	for _, f := range s.pkg.Syntax {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			name := fd.Name.Name
			if fd.Recv != nil {
				recv := types.ExprString(fd.Recv.List[0].Type)
				recv, _, _ = strings.Cut(strings.TrimPrefix(recv, "*"), "[")
				name = recv + "." + name
			}
			inspectStack(fd.Body, func(n ast.Node, stack []ast.Node) {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return
				}
				op := s.opOf(call)
				if op == "" {
					op = s.fed[s.callee(call)]
				}
				s.eachRunParam(call, func(_ types.Object, arg ast.Expr) {
					if op == "" {
						op = s.fed[s.object(arg)]
					}
				})
				if op == "" {
					return
				}
				for i := len(stack) - 2; i >= 0; i-- {
					if !s.repeats(stack[i], stack[i+1]) {
						continue
					}
					if !s.runsInPlace(stack[i:]) {
						return
					}
					p := fset.Position(call.Pos())
					key := [2]string{name, op}
					if _, seen := found[key]; !seen {
						found[key] = serialRead{name, op, filepath.Base(p.Filename) + ":" + strconv.Itoa(p.Line)}
					}
					return
				}
			})
		}
	}
	return slices.SortedFunc(maps.Values(found), func(a, b serialRead) int {
		return strings.Compare(a.fn+a.op, b.fn+b.op)
	})
}

// repeats reports whether child runs once per step of n: a loop's body, or a
// callback of a slices function.
func (s *serialReads) repeats(n, child ast.Node) bool {
	switch n := n.(type) {
	case *ast.RangeStmt:
		return child == ast.Node(n.Body)
	case *ast.ForStmt:
		return child != ast.Node(n.Init)
	case *ast.CallExpr:
		_, lit := child.(*ast.FuncLit)
		fn, ok := s.callee(n).(*types.Func)
		return lit && ok && fn.Pkg() != nil && fn.Pkg().Path() == "slices"
	}
	return false
}

func inspectStack(root ast.Node, visit func(n ast.Node, stack []ast.Node)) {
	var stack []ast.Node
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		visit(n, stack)
		return true
	})
}

// readsOnce are the functions whose AWS call asks about the session, not about
// the item: one answer, kept, however many items ask.
var readsOnce = map[string]string{
	"accountIDFromClients": "the session's account ID",
	"vpcIngressAllowed":    "the Region's VPC public access setting",
}

// serialWalks are the loops whose next call depends on the answer to the last
// one. No other loop may send its calls one after another.
var serialWalks = map[string]string{
	"ForEachParallel": "the pool every parallel read runs in: at a limit of 1, or for one item, it is a plain loop",

	"PageAll":                           "page cursor: the next request carries the token of the last answer",
	"FetchCostAnomalies":                "page cursor",
	"drainCostUsagePages":               "page cursor",
	"fetchAPIGWV1RestApisBatch":         "page cursor",
	"FetchWAFWebACLsPageWithCloudFront": "page cursor of the CLOUDFRONT scope",
	"fetchInvocationStreamLog":          "page cursor, and it stops at the invocation's START line",
	"readInvocationLog":                 "page cursor, and it stops at the invocation's REPORT line",
	"readLogWindow":                     "page cursor",

	"parentChildWalk.page":     "a page of parents ends when it holds DefaultPageSize rows, so what one parent answers decides whether the next is asked",
	"newestLogEvents":          "the log groups of one read split its time and its quota: what one group leaves over decides how many calls the next one gets",
	"readNewest":               "reads older windows until it holds enough events",
	"getAWSManagedPolicy":      "tries the paths a policy name can live under until one answers",
	"wafOrphaned":              "asks resource type after resource type until one names a resource",
	"detailEnrichSpec.enrich":  "a read marked after asks by a member the reads before it filled; the others go out together",
	"redshiftRequireSSL":       "asks group after group until one requires SSL",
	"describeEC2Batch":         "asks again without the IDs the refusal names",
	"PolicyDocumentCache.load": "asks again only when the shared read ended with another caller's context",
}

const serialProbes = `package aws

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

func probeHelper(ctx context.Context, api SQSGetQueueAttributesAPI, u string) error {
	_, err := api.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{QueueUrl: &u})
	return err
}

func probeEach(items []string, read func(string) error) {
	for _, u := range items {
		_ = read(u)
	}
}

func probeRun(read func() error) error { return read() }

type probeReader struct{ read func(string) error }

func probeDirect(ctx context.Context, api SQSGetQueueAttributesAPI, urls []string) {
	for _, u := range urls {
		_, _ = api.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{QueueUrl: &u})
	}
}

func probeIndexed(ctx context.Context, api SQSGetQueueAttributesAPI, urls []string) {
	for i := 0; i < len(urls); i++ {
		_ = probeHelper(ctx, api, urls[i])
	}
}

func probeClosure(ctx context.Context, api SQSGetQueueAttributesAPI, urls []string) {
	read := func(u string) error { return probeHelper(ctx, api, u) }
	for _, u := range urls {
		_ = probeRun(func() error { return read(u) })
	}
}

func probeField(ctx context.Context, api SQSGetQueueAttributesAPI, urls []string) {
	r := probeReader{read: func(u string) error { return probeHelper(ctx, api, u) }}
	for _, u := range urls {
		_ = r.read(u)
	}
}

func probeCallback(ctx context.Context, api SQSGetQueueAttributesAPI, urls []string) bool {
	return slices.ContainsFunc(urls, func(u string) bool { return probeHelper(ctx, api, u) != nil })
}

func probeFeedsEach(ctx context.Context, api SQSGetQueueAttributesAPI, urls []string) {
	probeEach(urls, func(u string) error { return probeHelper(ctx, api, u) })
}

func probeParallel(ctx context.Context, api SQSGetQueueAttributesAPI, urls []string) {
	var reads []func() error
	for _, u := range urls {
		reads = append(reads, func() error { return probeHelper(ctx, api, u) })
	}
	_ = ForEachParallel(ctx, len(reads), EnrichmentParallelism, func(ctx context.Context, i int) { _ = probeHelper(ctx, api, urls[i]) })
	for _, u := range urls {
		_ = probeRun(func() error { _ = u; return nil })
	}
}
`

// A call per item goes through the one parallel reader; a loop sends its calls
// one after another only when an answer decides what is asked next.
func TestTlist_NoCallPerItemInALoop(t *testing.T) {
	pkg := withProbes(t, serialProbes)

	var probed []string
	unused := maps.Clone(serialWalks)
	for _, r := range newSerialReads(pkg).loops(pkg.Fset) {
		if strings.HasPrefix(r.fn, "probe") {
			probed = append(probed, r.fn)
			continue
		}
		if _, ok := serialWalks[r.fn]; ok {
			delete(unused, r.fn)
			continue
		}
		t.Errorf("%s: %s sends %s once per step of a loop, one after another", r.at, r.fn, r.op)
	}
	for fn := range unused {
		t.Errorf("%s is listed as a walk, but no loop in it sends an AWS call", fn)
	}
	if want := []string{"probeCallback", "probeClosure", "probeDirect", "probeEach", "probeField", "probeIndexed"}; !slices.Equal(probed, want) {
		t.Errorf("the guard sees the loops of %v, want %v", probed, want)
	}
}

// withProbes is core/aws with one more file in it. packages.Config.Overlay does
// the same, but it makes the loader type-check every dependency from source,
// which takes gigabytes under -race.
func withProbes(t *testing.T, src string) *packages.Package {
	t.Helper()
	pkgs, err := loadPackagesOnce(&packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
		Dir:  filepath.Join("..", ".."),
	}, pagingGuardAWSPkg)
	if err != nil || len(pkgs) != 1 || len(pkgs[0].Errors) > 0 {
		t.Fatalf("core/aws did not load: %v %v", err, pkgs)
	}
	pkg := *pkgs[0]
	probes, err := parser.ParseFile(pkg.Fset, "zz_tlist_probes.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	imported := map[string]*types.Package{"unsafe": types.Unsafe}
	for _, p := range pkg.Types.Imports() {
		imported[p.Path()] = p
	}
	pkg.Syntax = append(slices.Clone(pkg.Syntax), probes)
	pkg.TypesInfo = &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Instances: map[*ast.Ident]types.Instance{},
		Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Implicits: map[ast.Node]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	conf := types.Config{Importer: importedPackages(imported)}
	if pkg.Types, err = conf.Check(pkg.PkgPath, pkg.Fset, pkg.Syntax, pkg.TypesInfo); err != nil {
		t.Fatal(err)
	}
	return &pkg
}

type importedPackages map[string]*types.Package

func (m importedPackages) Import(path string) (*types.Package, error) {
	if p := m[path]; p != nil {
		return p, nil
	}
	return nil, fmt.Errorf("core/aws does not import %s", path)
}
