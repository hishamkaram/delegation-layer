package architecture

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/assignment"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/callsite"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/symbol"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/wrapformat"

	"golang.org/x/tools/go/cfg"
)

// classify — classification, checked per call site without error-flow inference:
//   - errors.Join or a multi-%w fmt.Errorf that composes a protected class
//     beside a dynamic error or U goes through prooferr.Classify, which keeps a
//     failed proof's own class; a class alone or beside other sentinels is
//     fine.
//   - errors.Is on a protected class goes through prooferr.DecisionIs, and on
//     record absence, inside the absence scope, through task.RecordAbsent.
//
// A class is recognized by name, through a local variable every assignment
// of which names sentinels, and through a range over a known collection: a
// composite literal, directly or in a local or package variable.
//
// The class owners themselves, U-excluding leaf predicates of
// prooferr.AllErrorCauses and registered exceptions are exempt.

// errorScope is what the classify rule derives from the whole program before it checks
// one function.
type errorScope struct {
	// absence are the packages whose absence decisions the classify rule checks: the
	// durability stores and every package importing a store or an extra
	// absence source.
	absence map[string]bool
	// leafDecisions are errors.Is calls inside U-excluding leaf predicates.
	leafDecisions map[token.Pos]bool
}

func newErrorScope(p *program, reg *registry) errorScope {
	scope := errorScope{absence: map[string]bool{}, leafDecisions: map[token.Pos]bool{}}
	for _, pkg := range p.pkgs {
		path := p.relPath(pkg.Types)
		inScope := reg.stores.Contains(path)
		for imported := range pkg.Imports {
			source := p.relative(imported)
			inScope = inScope || reg.stores.Contains(source) || reg.absenceExtras.Contains(source)
		}
		scope.absence[path] = inScope
	}
	leafRefs, otherRefs := leafReferences(p, reg)
	for _, lit := range leafRefs.literals {
		markLeafDecisions(p, reg, lit.info, lit.fn.Type, lit.fn.Body, scope.leafDecisions)
	}
	for key := range leafRefs.named {
		if fn, ok := p.funcs[key]; ok && !otherRefs[key] {
			markLeafDecisions(p, reg, fn.pkg.TypesInfo, fn.decl.Type, fn.decl.Body, scope.leafDecisions)
		}
	}
	return scope
}

// leafUses are the leaf arguments of prooferr.AllErrorCauses calls.
type leafUses struct {
	literals []leafLiteral
	named    map[string]bool
}

type leafLiteral struct {
	info *types.Info
	fn   *ast.FuncLit
}

// leafReferences finds every leaf argument of prooferr.AllErrorCauses, and the
// functions also referenced in any other way: those decide on their own.
func leafReferences(p *program, reg *registry) (leafUses, map[string]bool) {
	uses := leafUses{named: map[string]bool{}}
	other := map[string]bool{}
	for _, fn := range p.sortedFuncs() {
		leafIdents := allCausesLeaves(p, reg, fn, &uses)
		callsite.References(fn.pkg.TypesInfo, fn.decl.Body, func(ref callsite.Reference) {
			callee, isFunc := ref.Object.(*types.Func)
			if !isFunc {
				return
			}
			if key := p.key(callee); leafIdents[ref.ID] {
				uses.named[key] = true
			} else {
				other[key] = true
			}
		})
	}
	return uses, other
}

// allCausesLeaves records fn's literal leaf arguments of prooferr.AllErrorCauses
// in uses and returns the names it passes as leaves.
func allCausesLeaves(p *program, reg *registry, fn *funcDecl, uses *leafUses) map[*ast.Ident]bool {
	info := fn.pkg.TypesInfo
	leafIdents := map[*ast.Ident]bool{}
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			return true
		}
		if callee := callsite.Callee(info, call); callee == nil || p.key(callee) != reg.allCauses {
			return true
		}
		if lit, isLit := ast.Unparen(call.Args[1]).(*ast.FuncLit); isLit {
			uses.literals = append(uses.literals, leafLiteral{info: info, fn: lit})
		} else if id := callsite.NameIdent(call.Args[1]); id != nil {
			leafIdents[id] = true
		}
		return true
	})
	return leafIdents
}

// markLeafDecisions marks the errors.Is calls of a U-excluding leaf: one
// parameter, and a body that only returns an || chain of errors.Is or
// prooferr.DecisionIs of that parameter against sentinels other than U. Every
// leaf must match, and a U leaf matches none, so no decision is made
// beside U.
func markLeafDecisions(p *program, reg *registry, info *types.Info, ftype *ast.FuncType, body *ast.BlockStmt, marked map[token.Pos]bool) {
	param, result := singleReturn(info, ftype, body)
	if param == nil {
		return
	}
	var calls []*ast.CallExpr
	for _, operand := range orOperands(result) {
		call := leafMatch(p, reg, info, param, operand)
		if call == nil {
			return
		}
		calls = append(calls, call)
	}
	for _, call := range calls {
		marked[call.Pos()] = true
	}
}

// singleReturn returns the one parameter of a function whose body is one
// return of one value, and that value.
func singleReturn(info *types.Info, ftype *ast.FuncType, body *ast.BlockStmt) (types.Object, ast.Expr) {
	if ftype.Params == nil || len(ftype.Params.List) != 1 || len(ftype.Params.List[0].Names) != 1 || len(body.List) != 1 {
		return nil, nil
	}
	ret, ok := body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil, nil
	}
	return info.Defs[ftype.Params.List[0].Names[0]], ret.Results[0]
}

// leafMatch returns operand when it is errors.Is or prooferr.DecisionIs of
// param against a sentinel other than U.
func leafMatch(p *program, reg *registry, info *types.Info, param types.Object, operand ast.Expr) *ast.CallExpr {
	call, ok := operand.(*ast.CallExpr)
	if !ok || len(call.Args) != 2 || info.Uses[callsite.NameIdent(call.Args[0])] != param {
		return nil
	}
	callee := callsite.Callee(info, call)
	target, isSentinel := sentinel(p, reg, info, call.Args[1])
	if callee == nil || !isSentinel || target == reg.uncertain || callee.FullName() != "errors.Is" && p.key(callee) != symbol.ProofPkg+"DecisionIs" {
		return nil
	}
	return call
}

// orOperands flattens an || chain.
func orOperands(expr ast.Expr) []ast.Expr {
	expr = ast.Unparen(expr)
	if binary, ok := expr.(*ast.BinaryExpr); ok && binary.Op == token.LOR {
		return append(orOperands(binary.X), orOperands(binary.Y)...)
	}
	return []ast.Expr{expr}
}

func checkErrors(p *program, reg *registry, scope errorScope, fn *funcDecl) []finding {
	if slices.Contains(reg.classOwners, fn.key) {
		return nil
	}
	info := fn.pkg.TypesInfo
	var findings []finding
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		for _, target := range callsite.Resolve(info, fn.decl.Body, call) {
			switch target.Func.FullName() {
			case "errors.Join":
				findings = append(findings, composeFindings(p, reg, fn, call, composedOperands(p, fn, call, target))...)
			case "fmt.Errorf":
				if operands := composedOperands(p, fn, call, target); len(operands) > 1 {
					findings = append(findings, composeFindings(p, reg, fn, call, operands)...)
				}
			case "errors.Is":
				if !scope.leafDecisions[call.Pos()] {
					findings = append(findings, decisionFindings(p, reg, fn, call, scope.absence[p.relPath(fn.pkg.Types)])...)
				}
			}
		}
		return true
	})
	return findings
}

// composeFindings reports each protected class composed beside a dynamic
// operand: another operand that may hold U or an error that is neither nil
// nor a package-level sentinel. One operand can carry classes and still be
// dynamic, such as a variable ranging over a literal with a dynamic element.
func composeFindings(p *program, reg *registry, fn *funcDecl, call *ast.CallExpr, operands []ast.Expr) []finding {
	classes := make([][]string, len(operands))
	dynamic := make([]bool, len(operands))
	for i, operand := range operands {
		classes[i], dynamic[i] = operandFacts(p, reg, fn, operand)
	}
	var findings []finding
	for i := range operands {
		j := otherDynamic(dynamic, i)
		if j < 0 {
			continue
		}
		for _, class := range classes[i] {
			findings = append(findings, finding{
				rule: "classify/compose", pos: p.position(call.Pos()), fn: fn.key,
				msg: shortName(class) + " composed beside dynamic " + types.ExprString(operands[j]) + " outside prooferr.Classify",
			})
		}
	}
	return findings
}

// operandFacts returns the protected classes one composed operand carries
// and whether it may carry U or another dynamic error. A nested composition
// carries what it wraps: even a prooferr.Classify or prooferr.JoinOutcome cannot
// project a sibling added later by the outer call.
func operandFacts(p *program, reg *registry, fn *funcDecl, operand ast.Expr) (classes []string, dynamic bool) {
	fn = p.sourceOf(fn, operand)
	info := fn.pkg.TypesInfo
	operand = callsite.Unconverted(info, operand)
	if call, ok := operand.(*ast.CallExpr); ok {
		var inner []ast.Expr
		for _, target := range callsite.Resolve(info, fn.decl.Body, call) {
			inner = append(inner, composedOperands(p, fn, call, target)...)
		}
		if len(inner) > 0 {
			for _, part := range inner {
				partClasses, partDynamic := operandFacts(p, reg, fn, part)
				classes = append(classes, partClasses...)
				dynamic = dynamic || partDynamic
			}
			return classes, dynamic
		}
	}
	keys, resolved := sentinelKeys(p, reg, fn, operand)
	classes = protectedKeys(reg, keys)
	if len(classes) == 0 {
		if class := literalClass(p, reg, info, operand); class != "" {
			classes = []string{class}
			resolved = true
		}
	}
	return classes, slices.Contains(keys, reg.uncertain) || !resolved && !info.Types[operand].IsNil()
}

// otherDynamic returns the first dynamic operand other than i, or -1.
func otherDynamic(dynamic []bool, i int) int {
	for j, d := range dynamic {
		if d && j != i {
			return j
		}
	}
	return -1
}

// literalClass returns the protected class a composite error literal, such
// as &ControlFactError{Cause: task.ErrEvidenceFault}, carries in its fields.
func literalClass(p *program, reg *registry, info *types.Info, operand ast.Expr) string {
	operand = ast.Unparen(operand)
	if unary, ok := operand.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		operand = ast.Unparen(unary.X)
	}
	lit, ok := operand.(*ast.CompositeLit)
	if !ok {
		return ""
	}
	class := ""
	ast.Inspect(lit, func(n ast.Node) bool {
		if expr, isExpr := n.(ast.Expr); isExpr && class == "" {
			if key, _ := sentinel(p, reg, info, expr); slices.Contains(reg.classes, key) {
				class = key
			}
		}
		return class == ""
	})
	return class
}

// decisionFindings reports errors.Is deciding a protected class outside
// prooferr.DecisionIs, or record absence outside task.RecordAbsent of an error
// not taken directly from a plain filesystem call.
func decisionFindings(p *program, reg *registry, fn *funcDecl, call *ast.CallExpr, absenceScope bool) []finding {
	if len(call.Args) != 2 {
		return nil
	}
	targets, _ := sentinelKeys(p, reg, fn, call.Args[1])
	var findings []finding
	for _, target := range targets {
		var msg string
		switch {
		case slices.Contains(reg.classes, target):
			msg = "errors.Is decides " + shortName(target) + " outside prooferr.DecisionIs"
		case absenceScope && slices.Contains(reg.absence, target) && !plainFileError(p, reg, fn, call.Args[0]):
			msg = "errors.Is decides " + shortName(target) + " outside task.RecordAbsent on an error not from a plain filesystem call"
		default:
			continue
		}
		findings = append(findings, finding{rule: "classify/decide", pos: p.position(call.Pos()), fn: fn.key, msg: msg})
	}
	return findings
}

func protectedKeys(reg *registry, keys []string) []string {
	var result []string
	for _, key := range keys {
		if slices.Contains(reg.classes, key) {
			result = append(result, key)
		}
	}
	return result
}

// sentinelKeys merges range bindings with every visible reassignment.
// As before, ordinary locals are aliases only if all assignments name
// sentinels: a single unrelated assignment says nothing about a later use.
func sentinelKeys(p *program, reg *registry, fn *funcDecl, expr ast.Expr) (keys []string, resolved bool) {
	info := fn.pkg.TypesInfo
	expr = callsite.Unconverted(info, expr)
	v := assignment.Variable(info, expr)
	body := fn.decl.Body
	if v == nil || !assignment.LocalTo(body, v) {
		key, known := visibleSentinel(p, reg, fn, expr)
		if key == "" {
			return nil, false
		}
		return []string{key}, known
	}
	values, addressed := assignment.Values(info, body, v)
	bindings, complete := rangeBindings(p, fn, v)
	resolved = !addressed && complete
	for _, value := range append(values, bindings...) {
		source := p.sourceOf(fn, value)
		if value == nil || source.pkg.TypesInfo.Types[value].IsNil() {
			continue
		}
		key, known := visibleSentinel(p, reg, source, value)
		resolved = resolved && known
		if key != "" && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	if !resolved && bindings == nil && complete {
		return nil, false
	}
	return keys, resolved && len(keys) > 0
}

// rangeBindings collects elements of every literal ranged over by v, even
// when a later loop reuses a variable declared by an earlier one.
func rangeBindings(p *program, fn *funcDecl, v *types.Var) (values []ast.Expr, complete bool) {
	info := fn.pkg.TypesInfo
	complete = true
	for n := range ast.Preorder(fn.decl.Body) {
		r, ok := n.(*ast.RangeStmt)
		if !ok {
			continue
		}
		key, value := assignment.Variable(info, r.Key) == v, assignment.Variable(info, r.Value) == v
		if !key && !value {
			continue
		}
		lit := collectionLiteral(p, fn, r.X)
		if lit == nil {
			complete = false
			continue
		}
		_, isMap := info.TypeOf(r.X).Underlying().(*types.Map)
		values = append(values, boundElements(lit, key && isMap, value)...)
	}
	return values, complete
}

func boundElements(lit *ast.CompositeLit, key, value bool) []ast.Expr {
	var values []ast.Expr
	for _, elt := range lit.Elts {
		if pair, keyed := elt.(*ast.KeyValueExpr); keyed {
			if key {
				values = append(values, pair.Key)
			}
			elt = pair.Value
		}
		if value {
			values = append(values, elt)
		}
	}
	return values
}

// collectionLiteral returns the composite literal collection is, or the one
// value of the local or package variable holding it, or nil.
func collectionLiteral(p *program, fn *funcDecl, collection ast.Expr) *ast.CompositeLit {
	info := fn.pkg.TypesInfo
	if lit, ok := ast.Unparen(collection).(*ast.CompositeLit); ok {
		return lit
	}
	v, isVar := callsite.Object(info, collection).(*types.Var)
	if !isVar {
		return nil
	}
	value := p.values[v]
	if value == nil {
		values, addressed := assignment.Values(info, fn.decl.Body, v)
		if addressed || len(values) != 1 || values[0] == nil {
			return nil
		}
		value = values[0]
	}
	if lit, ok := ast.Unparen(value).(*ast.CompositeLit); ok {
		return lit
	}
	return nil
}

// visibleSentinel also requires that this function neither changes the
// variable nor takes its address. Mutation in other functions is not traced.
func visibleSentinel(p *program, reg *registry, fn *funcDecl, expr ast.Expr) (string, bool) {
	info := fn.pkg.TypesInfo
	key, known := sentinel(p, reg, info, expr)
	if !known {
		return key, false
	}
	v, ok := callsite.Object(info, expr).(*types.Var)
	return key, ok && !assignment.Writes(info, fn.decl.Body, v)
}

// sentinel resolves package variables through facade re-exports. Only a
// registered sentinel, a known constructor or a standard sentinel has
// stable provenance. An arbitrary package error may hold a failed proof.
func sentinel(p *program, reg *registry, info *types.Info, expr ast.Expr) (string, bool) {
	id := callsite.NameIdent(callsite.Unconverted(info, expr))
	if id == nil {
		return "", false
	}
	v, ok := info.Uses[id].(*types.Var)
	if !ok || v.Pkg() == nil || v.Parent() != v.Pkg().Scope() {
		return "", false
	}
	key := p.canonical(v)
	if key == reg.uncertain || slices.Contains(reg.classes, key) || slices.Contains(reg.absence, key) {
		return key, true
	}
	for _, group := range reg.nonProtected {
		if slices.Contains(group.Keys, key) {
			return key, true
		}
	}
	switch key {
	case "context.Canceled", "context.DeadlineExceeded", "io.EOF", "io.ErrUnexpectedEOF", "os.ErrClosed", "os.ErrInvalid":
		return key, true
	}
	return key, p.constructors[key] == "errors.New" || p.constructors[key] == symbol.ProofPkg+"NewVerdict"
}

// plainFileError permits a direct plain filesystem call or a variable
// set by one on every path to this decision. Source order alone cannot
// distinguish alternative assignments from an unconditional overwrite.
func plainFileError(p *program, reg *registry, fn *funcDecl, expr ast.Expr) bool {
	info := fn.pkg.TypesInfo
	plain := func(value ast.Expr) bool {
		call, ok := ast.Unparen(value).(*ast.CallExpr)
		return ok && plainFileCall(p, reg, info, call)
	}
	v := assignment.Variable(info, expr)
	if v == nil {
		return plain(expr)
	}
	body := localErrorBody(info, fn.decl.Body, v, expr)
	return body != nil && onlyPlainPaths(info, body, v, expr, plain)
}

func onlyPlainPaths(info *types.Info, body *ast.BlockStmt, v *types.Var, expr ast.Expr, isPlain func(ast.Expr) bool) bool {
	// Each block has at most two incoming states, even in a loop. Unknown
	// at entry includes parameters and captured values.
	type state struct {
		block *cfg.Block
		plain bool
	}
	graph := cfg.New(body, func(*ast.CallExpr) bool { return true })
	pending := []state{{block: graph.Blocks[0]}}
	seen := map[state]bool{}
	found := false
	for len(pending) > 0 {
		current := pending[0]
		pending = pending[1:]
		if seen[current] {
			continue
		}
		seen[current] = true
		block := current.block
		plain := current.plain && !rangeAssigns(info, block, v)
		for _, node := range block.Nodes {
			if node.Pos() <= expr.Pos() && expr.End() <= node.End() {
				if !plain {
					return false
				}
				found = true
			}
			if value, ok := lastAssignedValue(info, node, v); ok {
				plain = isPlain(value)
			}
		}
		for _, next := range block.Succs {
			pending = append(pending, state{block: next, plain: plain})
		}
	}
	return found
}

// Range assignments occur on each entry to the body, not at the loop exit.
func rangeAssigns(info *types.Info, block *cfg.Block, v *types.Var) bool {
	return block.Kind == cfg.KindRangeBody && slices.ContainsFunc(assignment.Targets(info, block.Stmt), func(id *ast.Ident) bool {
		return assignment.Variable(info, id) == v
	})
}

func lastAssignedValue(info *types.Info, node ast.Node, v *types.Var) (ast.Expr, bool) {
	lhs, rhs := assignment.Operands(node)
	for i, target := range slices.Backward(lhs) {
		if assignment.Variable(info, target) == v {
			return assignment.ValueAt(lhs, rhs, i), true
		}
	}
	return nil, false
}

// localErrorBody selects the function containing the decision. Its CFG
// cannot account for indirect writes or writes through a captured variable.
func localErrorBody(info *types.Info, body *ast.BlockStmt, v *types.Var, expr ast.Expr) *ast.BlockStmt {
	escaped := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			if n.Pos() <= expr.Pos() && expr.End() <= n.End() {
				body = n.Body
			} else {
				escaped = escaped || assignment.Writes(info, n.Body, v)
				return false
			}
		case *ast.UnaryExpr:
			escaped = escaped || n.Op == token.AND && assignment.Variable(info, n.X) == v
		}
		return !escaped
	})
	if escaped {
		return nil
	}
	return body
}

// plainFileCall reports a call into package os, including *os.Root and
// *os.File methods, or into a registered plain filesystem helper.
func plainFileCall(p *program, reg *registry, info *types.Info, call *ast.CallExpr) bool {
	callee := callsite.Callee(info, call)
	if callee == nil || callee.Pkg() == nil {
		return false
	}
	return callee.Pkg().Path() == "os" || slices.Contains(reg.plainFiles, p.key(callee))
}

func shortName(key string) string {
	if i := strings.LastIndex(key, "/"); i >= 0 {
		return key[i+1:]
	}
	return key
}

// composedOperands returns the errors a call of target composes: arguments
// of known task wrappers and errors.Join, and operands fmt.Errorf wraps
// with %w, or nil for any other function. A variadic argument spread
// from a visible literal, `errors.Join([]error{a, b}...)`, is its elements.
func composedOperands(p *program, fn *funcDecl, call *ast.CallExpr, target callsite.Target) []ast.Expr {
	switch {
	case target.Func.FullName() == "errors.Join", p.key(target.Func) == symbol.ProofPkg+"Classify",
		p.key(target.Func) == symbol.ProofPkg+"JoinOutcome", p.key(target.Func) == symbol.ProofPkg+"RecordObservation":
		args, _, _ := spreadArgs(p, fn, call, target.Args)
		return args
	case target.Func.FullName() == "fmt.Errorf":
		args, indexes, opaque := spreadArgs(p, fn, call, target.Args)
		return wrapformat.Operands(fn.pkg.TypesInfo, args, indexes, opaque)
	}
	return nil
}

// spreadArgs returns args with a final `xs...` replaced by the elements of
// the composite literal xs is, directly or as the one value of a variable.
// The sparse map preserves the actual operand indexes without allocating
// the holes of a keyed literal. Unresolved indexes force conservative use
// of every visible element.
func spreadArgs(p *program, fn *funcDecl, call *ast.CallExpr, args []ast.Expr) (expanded []ast.Expr, indexes map[int]ast.Expr, opaque bool) {
	if !call.Ellipsis.IsValid() || len(args) == 0 {
		return args, nil, false
	}
	last := args[len(args)-1]
	lit := collectionLiteral(p, fn, last)
	if lit == nil {
		return args, nil, true
	}
	expanded = slices.Clone(args[:len(args)-1])
	indexes = make(map[int]ast.Expr, len(lit.Elts))
	info := p.sourceOf(fn, lit).pkg.TypesInfo
	next := 0
	for _, elt := range lit.Elts {
		if kv, isKV := elt.(*ast.KeyValueExpr); isKV {
			key := info.Types[kv.Key].Value
			if key == nil {
				opaque = true
			} else {
				index, exact := constant.Int64Val(constant.ToInt(key))
				opaque = opaque || !exact
				next = int(index)
			}
			elt = kv.Value
		}
		indexes[next] = elt
		next++
		expanded = append(expanded, elt)
	}
	return expanded, indexes, opaque
}

// checkCompleteness fails every exported Err* sentinel of a durability
// package that the registry lists neither as protected nor as
// non-protected, so a new protected class cannot be missed.
func checkCompleteness(p *program, reg *registry) []finding {
	listed := map[string]bool{reg.uncertain: true}
	for _, key := range reg.classes {
		listed[key] = true
	}
	for _, group := range reg.nonProtected {
		for _, key := range group.Keys {
			listed[key] = true
		}
	}
	errorType := types.Universe.Lookup("error").Type()
	findings := checkVerdictMarkers(p, reg, listed)
	reported := map[string]bool{}
	for _, pkg := range p.pkgs {
		if !reg.stores.Contains(p.relPath(pkg.Types)) {
			continue
		}
		scope := pkg.Types.Scope()
		for _, name := range scope.Names() {
			v, ok := scope.Lookup(name).(*types.Var)
			if !ok || !v.Exported() || !strings.HasPrefix(name, "Err") || !types.AssignableTo(v.Type(), errorType) {
				continue
			}
			canonical := p.canonical(v)
			if !listed[canonical] && !listed[p.key(v)] && !reported[canonical] {
				reported[canonical] = true
				findings = append(findings, finding{rule: registryRule, pos: p.position(v.Pos()), fn: p.key(v), msg: "unlisted error sentinel: register it as protected or non-protected"})
			}
		}
	}
	return findings
}

// checkVerdictMarkers keeps the static class inventory aligned with the
// interface used by prooferr.JoinOutcome. Check the declarations themselves,
// including registered sentinels outside the store packages.
func checkVerdictMarkers(p *program, reg *registry, listed map[string]bool) []finding {
	const key = symbol.ProofPkg + "DurabilityVerdict"
	obj, ok := p.lookup(key)
	if !ok {
		return []finding{{rule: registryRule, pos: "-", fn: key, msg: "verdict marker not found"}}
	}
	marker, ok := obj.Type().Underlying().(*types.Interface)
	if !ok {
		return []finding{{rule: registryRule, pos: p.position(obj.Pos()), fn: key, msg: "verdict marker must be an interface"}}
	}
	var findings []finding
	for key := range listed {
		v, ok := p.objects[key].(*types.Var)
		if !ok {
			continue // resolveRegistry reports absent declarations.
		}
		protected := slices.Contains(reg.classes, key)
		marked := types.Implements(v.Type(), marker)
		switch {
		case protected && !marked:
			findings = append(findings, finding{rule: registryRule, pos: p.position(v.Pos()), fn: key, msg: "protected sentinel must implement prooferr.DurabilityVerdict"})
		case !protected && (marked || markedInitializer(p, v, marker)):
			findings = append(findings, finding{rule: registryRule, pos: p.position(v.Pos()), fn: key, msg: "non-protected sentinel must not implement prooferr.DurabilityVerdict"})
		}
	}
	for _, fn := range p.sortedFuncs() {
		findings = append(findings, checkVerdictMethod(p, reg, fn, marker)...)
	}
	return findings
}

// An explicit error type can hide the concrete type of a direct initializer.
func markedInitializer(p *program, v *types.Var, marker *types.Interface) bool {
	init := p.values[v]
	if init == nil {
		return false
	}
	owner := p.initializers[p.fset.File(init.Pos())]
	return types.Implements(owner.pkg.TypesInfo.TypeOf(init), marker)
}

// An Is method can give an otherwise unrelated error the identity of a
// protected class. Check direct comparisons with the method's target. This
// does not follow user-defined matching through helper calls or fields.
func checkVerdictMethod(p *program, reg *registry, fn *funcDecl, marker *types.Interface) []finding {
	if fn.decl.Name.Name != "Is" || fn.decl.Recv == nil {
		return nil
	}
	info := fn.pkg.TypesInfo
	method, ok := info.Defs[fn.decl.Name].(*types.Func)
	if !ok {
		return nil
	}
	sig := method.Signature()
	if !unmarkedErrorMatcher(sig, marker) {
		return nil
	}
	var findings []finding
	for n := range ast.Preorder(fn.decl.Body) {
		binary, ok := n.(*ast.BinaryExpr)
		if !ok || binary.Op != token.EQL {
			continue
		}
		target, class := binary.X, binary.Y
		if callsite.Object(info, target) != sig.Params().At(0) {
			target, class = class, target
		}
		if callsite.Object(info, target) != sig.Params().At(0) {
			continue
		}
		keys, _ := sentinelKeys(p, reg, fn, class)
		for _, key := range protectedKeys(reg, keys) {
			findings = append(findings, finding{rule: registryRule, pos: p.position(class.Pos()), fn: fn.key, msg: "error matching " + shortName(key) + " must implement prooferr.DurabilityVerdict"})
		}
	}
	return findings
}

func unmarkedErrorMatcher(sig *types.Signature, marker *types.Interface) bool {
	errType := types.Universe.Lookup("error").Type()
	// A value's Is method is also in *T's method set. When only *T
	// implements error, it is the pointer that must carry the marker.
	receiver := sig.Recv().Type()
	if !types.AssignableTo(receiver, errType) {
		receiver = types.NewPointer(receiver)
	}
	return sig.Params().Len() == 1 && types.Identical(sig.Params().At(0).Type(), errType) &&
		sig.Results().Len() == 1 && types.Identical(sig.Results().At(0).Type(), types.Typ[types.Bool]) &&
		types.AssignableTo(receiver, errType) && !types.Implements(receiver, marker)
}
