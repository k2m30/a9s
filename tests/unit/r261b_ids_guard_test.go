package unit

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// countedIDs follows every ID a related answer counts back to where it comes
// from: the ids of a relatedRead, and what a function hands to a parameter
// that becomes them. An ID is proven when it is the ID of a row or came out of
// an answer the shared mechanism built; anything else is raw.
type countedIDs struct {
	pkg *packages.Package
	// fns are the package's functions, calls the calls of each, and defs what
	// each variable and struct field is given.
	fns   map[types.Object]*ast.FuncDecl
	calls map[types.Object][]*ast.CallExpr
	defs  map[types.Object][]idDef
	// params is the function a parameter belongs to and its position.
	params map[types.Object]idParam
	// fed is what a call hands to a function literal's parameter: the other
	// arguments of the call the literal stands in.
	fed map[types.Object][]ast.Expr
	raw map[string]token.Pos
	// open are the questions being answered, against a cycle.
	open map[string]bool
}

type idParam struct {
	fn types.Object
	i  int
}

// idDef is one value given to a variable. result is its place among the
// results of a call that has several, -1 for a value given alone. part says
// which part of value the variable takes: the elements of a ranged value are
// the value's own, a map's keys are not its values.
type idDef struct {
	value  ast.Expr
	result int
	part   idPart
	// key is set when the variable is a map or slice given one entry.
	key ast.Expr
}

type idPart int

const (
	itself idPart = iota
	keysOf
	valuesOf
)

// idEnv is what the parameters of the function being read are given by the
// call it is read for.
type idEnv struct {
	args  map[types.Object]ast.Expr
	outer *idEnv
	// at is that call, or the field read: a raw ID a helper returns is its
	// caller's.
	at ast.Expr
}

func newCountedIDs(pkg *packages.Package) *countedIDs {
	c := &countedIDs{
		pkg: pkg, fns: map[types.Object]*ast.FuncDecl{}, calls: map[types.Object][]*ast.CallExpr{},
		defs: map[types.Object][]idDef{}, params: map[types.Object]idParam{}, fed: map[types.Object][]ast.Expr{},
		raw: map[string]token.Pos{}, open: map[string]bool{},
	}
	for _, f := range pkg.Syntax {
		if strings.HasSuffix(pkg.Fset.Position(f.Pos()).Filename, "_test.go") {
			continue
		}
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				fn := pkg.TypesInfo.Defs[fd.Name]
				c.fns[fn] = fd
				sig := fn.Type().(*types.Signature)
				for i := range sig.Params().Len() {
					c.params[sig.Params().At(i)] = idParam{fn, i}
				}
			}
		}
		ast.Inspect(f, func(n ast.Node) bool { c.learn(n); return true })
	}
	return c
}

func (c *countedIDs) object(e ast.Expr) types.Object {
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		if o := c.pkg.TypesInfo.Defs[x]; o != nil {
			return o
		}
		return idOrigin(c.pkg.TypesInfo.Uses[x])
	case *ast.SelectorExpr:
		return idOrigin(c.pkg.TypesInfo.Uses[x.Sel])
	case *ast.IndexExpr:
		return c.object(x.X)
	case *ast.IndexListExpr:
		return c.object(x.X)
	}
	return nil
}

func idOrigin(o types.Object) types.Object {
	switch o := o.(type) {
	case *types.Func:
		return o.Origin()
	case *types.Var:
		return o.Origin()
	}
	return o
}

func (c *countedIDs) learn(n ast.Node) {
	give := func(l ast.Expr, d idDef) {
		if lit, ok := ast.Unparen(d.value).(*ast.FuncLit); ok {
			c.litParams(lit, func(param types.Object, i int) { c.params[param] = idParam{c.object(l), i} })
		}
		if ix, ok := ast.Unparen(l).(*ast.IndexExpr); ok {
			d.key, l = ix.Index, ix.X
		}
		if o := c.object(l); o != nil {
			c.defs[o] = append(c.defs[o], d)
		}
	}
	switch n := n.(type) {
	case *ast.AssignStmt:
		for i, l := range n.Lhs {
			if len(n.Rhs) == len(n.Lhs) {
				give(l, idDef{value: n.Rhs[i], result: -1})
			} else {
				give(l, idDef{value: n.Rhs[0], result: i})
			}
		}
	case *ast.ValueSpec:
		for i, name := range n.Names {
			switch {
			case len(n.Values) == len(n.Names):
				give(name, idDef{value: n.Values[i], result: -1})
			case len(n.Values) == 1:
				give(name, idDef{value: n.Values[0], result: i})
			}
		}
	case *ast.RangeStmt:
		_, isMap := c.pkg.TypesInfo.TypeOf(n.X).Underlying().(*types.Map)
		_, isSeq := c.pkg.TypesInfo.TypeOf(n.X).Underlying().(*types.Signature)
		if n.Key != nil && (isMap || isSeq) {
			give(n.Key, idDef{value: n.X, result: -1, part: keysOf})
		}
		if n.Value != nil {
			give(n.Value, idDef{value: n.X, result: -1, part: valuesOf})
		}
	case *ast.CompositeLit:
		for i, e := range n.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				if id, ok := kv.Key.(*ast.Ident); ok {
					if v, ok := c.pkg.TypesInfo.Uses[id].(*types.Var); ok && v.IsField() {
						c.defs[v.Origin()] = append(c.defs[v.Origin()], idDef{value: kv.Value, result: -1})
					}
				}
			} else if st, ok := types.Unalias(c.pkg.TypesInfo.TypeOf(n)).Underlying().(*types.Struct); ok {
				c.defs[st.Field(i).Origin()] = append(c.defs[st.Field(i).Origin()], idDef{value: e, result: -1})
			}
		}
	case *ast.CallExpr:
		if fn := c.object(n.Fun); fn != nil {
			c.calls[fn] = append(c.calls[fn], n)
		}
		for _, a := range n.Args {
			lit, ok := ast.Unparen(a).(*ast.FuncLit)
			if !ok {
				continue
			}
			c.litParams(lit, func(param types.Object, _ int) {
				for _, other := range n.Args {
					if _, isLit := ast.Unparen(other).(*ast.FuncLit); !isLit && holdsStrings(c.pkg.TypesInfo.TypeOf(other)) {
						c.fed[param] = append(c.fed[param], other)
					}
				}
			})
		}
	}
}

func (c *countedIDs) litParams(lit *ast.FuncLit, visit func(param types.Object, i int)) {
	i := 0
	for _, field := range lit.Type.Params.List {
		for _, name := range field.Names {
			visit(c.pkg.TypesInfo.Defs[name], i)
			i++
		}
	}
}

func holdsStrings(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Info()&types.IsString != 0
	case *types.Slice:
		return holdsStrings(u.Elem())
	case *types.Pointer:
		return holdsStrings(u.Elem())
	case *types.Map:
		return holdsStrings(u.Key()) || holdsStrings(u.Elem())
	}
	return false
}

// isNamed reports whether t is the type name of a package whose path ends in
// pkg.
func isNamed(t types.Type, pkg, name string) bool {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Name() == name && n.Obj().Pkg() != nil && strings.HasSuffix(n.Obj().Pkg().Path(), pkg)
}

// check follows every ID counted anywhere in the package and returns the raw
// ones by the function that holds them.
func (c *countedIDs) check() map[string]token.Pos {
	for o, defs := range c.defs {
		v, ok := o.(*types.Var)
		if !ok || !v.IsField() || v.Name() != "ids" || v.Pkg() != c.pkg.Types || !c.fieldOf(v, "relatedRead") {
			continue
		}
		for _, d := range defs {
			c.def(d, itself, nil)
		}
	}
	return c.raw
}

func (c *countedIDs) fieldOf(v *types.Var, name string) bool {
	o := c.pkg.Types.Scope().Lookup(name)
	if o == nil {
		return false
	}
	st, ok := o.Type().Underlying().(*types.Struct)
	return ok && slices.Contains(slices.Collect(st.Fields()), v)
}

func (c *countedIDs) flag(e ast.Expr, env *idEnv) {
	for ; env != nil; env = env.outer {
		e = env.at
	}
	fn := "a package variable"
	for _, fd := range c.fns {
		if fd.Pos() <= e.Pos() && e.Pos() < fd.End() {
			fn = fd.Name.Name
		}
	}
	if at, seen := c.raw[fn]; !seen || e.Pos() < at {
		c.raw[fn] = e.Pos()
	}
}

// def follows what one definition gives, of which part is wanted.
func (c *countedIDs) def(d idDef, part idPart, env *idEnv) {
	switch {
	case d.key != nil && part == keysOf:
		c.expr(d.key, itself, env)
	case d.part != itself:
		c.expr(d.value, d.part, env)
	case d.result >= 0:
		c.result(d.value, d.result, part, env)
	default:
		c.expr(d.value, part, env)
	}
}

// result follows result i of a call with several.
func (c *countedIDs) result(e ast.Expr, i int, part idPart, env *idEnv) {
	switch x := ast.Unparen(e).(type) {
	case *ast.CallExpr:
		fn := c.object(x.Fun)
		switch {
		case fn == nil:
			c.flag(e, env)
		case provenBy[fn.Name()]:
		case fn.Name() == "PageAll":
			c.litReturns(x.Args[len(x.Args)-1], env)
		case c.fns[fn] != nil:
			c.returned(fn, x, i, part, env)
		case passesThrough(fn):
			if i == 0 {
				c.expr(x.Args[0], part, env)
			}
		default:
			c.flag(e, env)
		}
	case *ast.IndexExpr, *ast.TypeAssertExpr:
		if i == 0 {
			c.expr(e, part, env)
		}
	default:
		c.flag(e, env)
	}
}

// provenBy are the owners of the rule: what they answer names rows.
var provenBy = map[string]bool{
	"matchRefs": true, "namedTargets": true, "namedTargetsAs": true, "namedReads": true, "heldTargets": true, "ResourceIDs": true,
}

// returned follows result i of fn as call makes it.
func (c *countedIDs) returned(fn types.Object, call *ast.CallExpr, i int, part idPart, env *idEnv) {
	key := fmt.Sprint(fn.Pos(), "|", call.Pos(), "|", i, "|", part)
	if c.open[key] {
		return
	}
	c.open[key] = true
	defer delete(c.open, key)
	fd, sig := c.fns[fn], fn.Type().(*types.Signature)
	in := &idEnv{args: map[types.Object]ast.Expr{}, outer: env, at: call}
	for p := range sig.Params().Len() {
		switch {
		case p < len(call.Args) && (!sig.Variadic() || p < sig.Params().Len()-1 || call.Ellipsis.IsValid()):
			in.args[sig.Params().At(p)] = call.Args[p]
		case sig.Variadic() && p == sig.Params().Len()-1:
			in.args[sig.Params().At(p)] = &ast.CompositeLit{Elts: call.Args[min(p, len(call.Args)):]}
		}
	}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			switch {
			case len(n.Results) == 0 && i < sig.Results().Len():
				c.variable(sig.Results().At(i), nil, part, in)
			case len(n.Results) == sig.Results().Len():
				c.expr(n.Results[i], part, in)
			default:
				c.result(n.Results[0], i, part, in)
			}
		}
		return true
	})
}

// variable follows everything o is given; at is where it is read.
func (c *countedIDs) variable(o types.Object, at ast.Expr, part idPart, env *idEnv) {
	key := fmt.Sprintf("%d|%d|%p", o.Pos(), part, env)
	if c.open[key] {
		return
	}
	c.open[key] = true
	defer delete(c.open, key)
	for e := env; e != nil; e = e.outer {
		if arg, ok := e.args[o]; ok {
			c.expr(arg, part, e.outer)
			return
		}
	}
	for _, d := range c.defs[o] {
		c.def(d, part, env)
	}
	if p, ok := c.params[o]; ok {
		for _, call := range c.calls[p.fn] {
			if p.i < len(call.Args) {
				c.expr(call.Args[p.i], part, nil)
			}
		}
		return
	}
	if fed := c.fed[o]; len(fed) > 0 {
		for _, e := range fed {
			c.expr(e, part, env)
		}
		return
	}
	if v, ok := o.(*types.Var); ok && len(c.defs[o]) == 0 && at != nil && (v.IsField() || c.isLitParam(v)) {
		c.flag(at, env)
	}
}

// isLitParam reports whether v is a parameter nothing of the package is seen
// to fill.
func (c *countedIDs) isLitParam(v *types.Var) bool {
	return v.Kind() == types.ParamVar
}

// expr follows the strings e holds.
func (c *countedIDs) expr(e ast.Expr, part idPart, env *idEnv) {
	info := c.pkg.TypesInfo
	e = ast.Unparen(e)
	if tv, ok := info.Types[e]; ok {
		if tv.IsNil() || tv.Value != nil && tv.Value.Kind() == constant.String && constant.StringVal(tv.Value) == "" {
			return
		}
		if tv.Value != nil {
			c.flag(e, env)
			return
		}
		if tv.Type != nil && (isNamed(tv.Type, "core/domain", "Resource") || isNamed(tv.Type, "core/aws", "relatedRead")) {
			return
		}
	}
	switch x := e.(type) {
	case *ast.Ident:
		if o := c.object(x); o != nil {
			c.variable(o, x, part, env)
		}
	case *ast.StarExpr:
		c.expr(x.X, part, env)
	case *ast.UnaryExpr:
		c.expr(x.X, part, env)
	case *ast.SliceExpr:
		c.expr(x.X, part, env)
	case *ast.TypeAssertExpr:
		c.expr(x.X, part, env)
	case *ast.IndexExpr:
		c.expr(x.X, valuesOf, env)
	case *ast.CompositeLit:
		for _, el := range x.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				if part == keysOf {
					c.expr(kv.Key, itself, env)
				} else {
					c.expr(kv.Value, itself, env)
				}
				continue
			}
			c.expr(el, itself, env)
		}
	case *ast.SelectorExpr:
		c.selector(x, part, env)
	case *ast.CallExpr:
		c.call(x, part, env)
	default:
		c.flag(e, env)
	}
}

func (c *countedIDs) selector(x *ast.SelectorExpr, part idPart, env *idEnv) {
	of := c.pkg.TypesInfo.TypeOf(x.X)
	if x.Sel.Name == "ID" && (isNamed(of, "core/domain", "Resource") || isNamed(of, "core/aws", "typedRow")) ||
		x.Sel.Name == "ids" && isNamed(of, "core/aws", "relatedRead") {
		return
	}
	if isNamed(of, "core/aws", "itemRead") {
		if read := c.readOf(x.X); read != nil {
			if x.Sel.Name == "item" {
				c.expr(read.Args[1], valuesOf, env)
				return
			}
			c.litReturns(read.Args[2], env)
			return
		}
	}
	if v, ok := c.object(x).(*types.Var); ok && v.IsField() && v.Pkg() == c.pkg.Types {
		root := ast.Expr(x)
		for up := env; up != nil; up = up.outer {
			root = up.at
		}
		if key := fmt.Sprint("field|", v.Pos(), "|", part, "|", root.Pos()); !c.open[key] {
			c.open[key] = true
			c.variable(v, x, part, &idEnv{at: root})
		}
		return
	}
	c.flag(x, env)
}

// litReturns follows the first result of the function literal e.
func (c *countedIDs) litReturns(e ast.Expr, env *idEnv) {
	lit, ok := ast.Unparen(e).(*ast.FuncLit)
	if !ok {
		c.flag(e, env)
		return
	}
	ast.Inspect(lit.Body, func(n ast.Node) bool {
		if r, ok := n.(*ast.ReturnStmt); ok {
			if len(r.Results) == 1 {
				c.result(r.Results[0], 0, itself, env)
			} else if len(r.Results) > 1 {
				c.expr(r.Results[0], itself, env)
			}
		}
		_, nested := n.(*ast.FuncLit)
		return !nested
	})
}

// passesThrough reports whether what fn returns is what it was given.
func passesThrough(fn types.Object) bool {
	return fn.Pkg() != nil && slices.Contains([]string{"slices", "maps", "cmp", "strings", "github.com/aws/aws-sdk-go-v2/aws"}, fn.Pkg().Path())
}

// readOf is the readEach call whose answers the variable e ranges over.
func (c *countedIDs) readOf(e ast.Expr) *ast.CallExpr {
	for _, d := range c.defs[c.object(e)] {
		call, ok := ast.Unparen(d.value).(*ast.CallExpr)
		if ok && len(call.Args) == 3 {
			return call
		}
		if id, ok := ast.Unparen(d.value).(*ast.Ident); ok {
			return c.readOf(id)
		}
	}
	return nil
}

func (c *countedIDs) call(x *ast.CallExpr, part idPart, env *idEnv) {
	if tv := c.pkg.TypesInfo.Types[x.Fun]; tv.IsType() {
		c.expr(x.Args[0], part, env)
		return
	}
	fn := c.object(x.Fun)
	if b, ok := fn.(*types.Builtin); ok {
		if b.Name() == "append" {
			c.expr(x.Args[0], part, env)
			for _, a := range x.Args[1:] {
				c.expr(a, itself, env)
			}
		}
		return // make and new hold nothing
	}
	switch {
	case fn == nil:
		c.flag(x, env)
	case provenBy[fn.Name()]:
	case c.fns[fn] != nil:
		c.returned(fn, x, 0, part, env)
	case passesThrough(fn):
		if fn.Pkg().Path() == "maps" && fn.Name() == "Keys" {
			part = keysOf
		}
		for _, a := range x.Args {
			if _, isLit := ast.Unparen(a).(*ast.FuncLit); !isLit {
				c.expr(a, part, env)
			}
		}
	default:
		c.flag(x, env)
	}
}

// attestedIDs are the functions that count an ID no list was asked about, and
// what makes it the ID of a row all the same. It may shrink; a function that
// joins it needs the AWS sentence that says the target cannot be gone.
var attestedIDs = map[string]string{
	// "Before you can delete a managed policy, you must first detach the policy
	// from all users, groups, and roles that it is attached to"
	// (https://docs.aws.amazon.com/IAM/latest/APIReference/API_DeletePolicy.html).
	"checkRolePolicy":  "an attached policy exists",
	"checkUserPolicy":  "an attached policy exists",
	"checkGroupPolicy": "an attached policy exists, and an inline one is the group's own",
	// "Before attempting to delete a role, remove the following attached items:
	// [...] Attached managed policies"
	// (https://docs.aws.amazon.com/IAM/latest/APIReference/API_DeleteRole.html).
	"checkPolicyRole": "a role a policy is attached to exists",
	// "Before attempting to delete a user, remove the following items: [...]
	// Attached managed policies, Group memberships"
	// (https://docs.aws.amazon.com/IAM/latest/APIReference/API_DeleteUser.html).
	"checkPolicyUser": "a user a policy is attached to exists",
	"checkGroupUser":  "GetGroup answers with the users themselves",
	// "The group must not contain any users or have any attached policies"
	// (https://docs.aws.amazon.com/IAM/latest/APIReference/API_DeleteGroup.html).
	"checkPolicyGroup": "a group a policy is attached to exists, as does the one an inline policy is part of",
	"checkUserGroup":   "ListGroupsForUser answers with the groups themselves",
	// "Before you can delete the rule, you must remove all targets"
	// (https://docs.aws.amazon.com/eventbridge/latest/APIReference/API_DeleteRule.html).
	"ebTargetRead": "a rule that has a target exists",

	"checkELBWAF": "GetWebACLForResource answers with the web ACL itself",
	"checkWAFCF":  "CloudFront answers with the distributions themselves",
	"checkDbiENI": "DescribeNetworkInterfaces answers with the interfaces themselves",

	"checkEBSSnapEC2": "kept only when the held list has a row of that ID",
	"checkVpcPeerVPC": "kept only when the held list has a row of that ID",

	"checkSecretsLogs": "the function's default log group, shown as a candidate while its configuration is unread",
}

const countedIDProbes = `package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

func probeSearch(vpcs []ec2types.Vpc) resource.RelatedCheckResult {
	var ids []string
	for _, v := range vpcs {
		ids = append(ids, aws.ToString(v.VpcId))
	}
	return relatedResultTrunc("vpc", ids, nil)
}

func probeRead(res resource.Resource) resource.RelatedCheckResult {
	return relatedAnswer("vpc", relatedRead{ids: []string{res.Fields["vpc_id"]}})
}

func probeRegions(clients any, vpc ec2types.Vpc) resource.RelatedCheckResult {
	reads := map[string]relatedRead{}
	r := reads["eu-west-1"]
	r.ids = append(r.ids, *vpc.VpcId)
	reads["eu-west-1"] = r
	return regionalAnswer(clients, "vpc", reads)
}

func probeKeys(vpc ec2types.Vpc) resource.RelatedCheckResult {
	set := map[string]struct{}{}
	set[*vpc.VpcId] = struct{}{}
	return relatedResultTrunc("vpc", mapKeys(set), nil)
}

func rawOf(vpc ec2types.Vpc) (string, bool) { return aws.ToString(vpc.VpcId), true }

func probeHelper(vpc ec2types.Vpc) resource.RelatedCheckResult {
	id, _ := rawOf(vpc)
	return relatedResultTrunc("vpc", []string{id}, nil)
}

func probeName(bus, name string, vpc ec2types.Vpc) resource.RelatedCheckResult {
	return relatedResultTrunc("eb-rule", []string{ebRuleID("default", *vpc.VpcId)}, nil)
}

func probePaged(ctx context.Context, read func() ([]ec2types.Vpc, error)) resource.RelatedCheckResult {
	ids, complete, err := PageAll(ctx, 1, func(context.Context, *string) ([]string, *string, error) {
		vpcs, err := read()
		return []string{*vpcs[0].VpcId}, nil, err
	})
	return alsoRead(relatedResultTrunc("vpc", ids, nil), pagedRead(complete, err))
}

func provenRow(rows []resource.Resource, vpc ec2types.Vpc) resource.RelatedCheckResult {
	set := map[string]struct{}{}
	for _, r := range rows {
		if r.ID == *vpc.VpcId {
			set[r.ID] = struct{}{}
		}
	}
	return relatedResultTrunc("vpc", mapKeys(set), nil)
}

func provenNamed(ctx context.Context, clients any, cache resource.ResourceCache, vpc ec2types.Vpc) resource.RelatedCheckResult {
	read := namedTargets(ctx, clients, cache, "vpc", []string{*vpc.VpcId})
	return relatedAnswer("vpc", joinReads(read, relatedRead{ids: distinct(read.ids)}))
}
`

// A related row counts the rows Enter opens, so an ID AWS answered with, or a
// configuration holds, is counted once a read showed its row: the ID of a row,
// or what namedTargets and its siblings answer. Every other ID that reaches an
// answer is a count nobody proved.
func TestR261bGuard_NoRawIDIsCounted(t *testing.T) {
	pkg := withProbes(t, countedIDProbes)
	var seen []string
	raw := newCountedIDs(pkg).check()
	for _, fn := range slices.Sorted(maps.Keys(raw)) {
		at := pkg.Fset.Position(raw[fn])
		switch {
		case filepath.Base(at.Filename) == "zz_tlist_probes.go":
			seen = append(seen, fn)
		case attestedIDs[fn] == "":
			t.Errorf("%s:%d: %s counts an ID no read showed a row for; hand the reference to namedTargets or namedReads", filepath.Base(at.Filename), at.Line, fn)
		}
	}
	if want := []string{"probeHelper", "probeKeys", "probeName", "probePaged", "probeRead", "probeRegions", "probeSearch"}; !slices.Equal(seen, want) {
		t.Errorf("the guard flags the probes %v, want %v", seen, want)
	}
}

// A function handed a list's gaps does not write into them: append fills the
// spare room of the slice its caller still holds, and a second answer built
// from the same list then carries the first one's gaps. ebRulesMatching reads
// every rule of the list, and one that cannot be read leaves the same gap as
// ten.
func TestR261bGuard_GapsHandedOverAreNotWrittenTo(t *testing.T) {
	pkgs, err := loadPackagesOnce(&packages.Config{
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
		Dir:  filepath.Join("..", ".."),
	}, pagingGuardAWSPkg)
	if err != nil || len(pkgs) != 1 || len(pkgs[0].Errors) > 0 {
		t.Fatalf("core/aws did not load: %v %v", err, pkgs)
	}
	pkg := pkgs[0]
	checked, patterns := 0, false
	for _, f := range pkg.Syntax {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			handed := map[types.Object]bool{}
			params := pkg.TypesInfo.Defs[fd.Name].Type().(*types.Signature).Params()
			for p := range params.Variables() {
				if isNamed(p.Type(), "core/aws", "gaps") {
					handed[p] = true
				}
			}
			patterns = patterns || fd.Name.Name == "ebRulesMatching"
			if len(handed) == 0 {
				continue
			}
			checked++
			is := func(e ast.Expr) bool {
				id, ok := ast.Unparen(e).(*ast.Ident)
				return ok && handed[pkg.TypesInfo.Uses[id]]
			}
			held := false // a relatedRead of this function holds the slice itself
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if kv, ok := n.(*ast.KeyValueExpr); ok && is(kv.Value) {
					held = true
				}
				return true
			})
			inspectStack(fd.Body, func(n ast.Node, stack []ast.Node) {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) < 2 {
					return
				}
				if id, ok := call.Fun.(*ast.Ident); !ok || id.Name != "append" {
					return
				}
				sel, isField := ast.Unparen(call.Args[0]).(*ast.SelectorExpr)
				ofRead := isField && sel.Sel.Name == "gaps"
				if is(call.Args[0]) || held && ofRead {
					t.Errorf("%s: %s appends to the gaps its caller handed it", pkg.Fset.Position(call.Pos()), fd.Name.Name)
				}
				if fd.Name.Name == "ebRulesMatching" && ofRead && slices.ContainsFunc(stack, func(n ast.Node) bool { _, loop := n.(*ast.RangeStmt); return loop }) {
					t.Errorf("%s: %s adds a gap for each rule it cannot read, want one", pkg.Fset.Position(call.Pos()), fd.Name.Name)
				}
			})
		}
	}
	if checked < 5 || !patterns {
		t.Fatalf("%d functions take gaps, ebRulesMatching among them: %v; the guard has stopped reaching them", checked, patterns)
	}
}
