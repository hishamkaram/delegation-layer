package architecture

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/assignment"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/callsite"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/claimname"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/mutation"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/permission"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/prooforder"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/submissiongate"
)

// finding is one rule result. Rule "registry" reports the guard's own
// configuration: an unresolved owner, a stale exception or a lost seed.
type finding struct {
	rule             string
	pos              string
	fn               string
	msg              string
	observer, writer string
}

func (f finding) String() string {
	return fmt.Sprintf("%s %s [%s] %s", f.rule, f.pos, f.fn, f.msg)
}

const registryRule = "registry"

// check runs every rule over p, then applies the registered exceptions.
func check(p *program, reg *registry) []finding {
	var findings []finding
	findings = append(findings, resolveRegistry(p, reg)...)
	findings = append(findings, checkOwnership(p, reg)...)
	findings = append(findings, checkCompleteness(p, reg)...)
	marks := map[markCall]bool{}
	scope := newErrorScope(p, reg)
	named := namedCallbacks(p, reg)
	for _, fn := range p.sortedFuncs() {
		findings = append(findings, checkErrors(p, reg, scope, fn)...)
		findings = append(findings, checkCallbacks(p, reg, fn, named)...)
		findings = append(findings, checkEffects(p, reg, fn)...)
		findings = append(findings, checkObserver(p, reg, fn)...)
		findings = append(findings, checkAdmissionCalls(p, reg, fn)...)
		findings = append(findings, checkIndependentMarks(p, reg, fn, marks)...)
	}
	findings = append(findings, checkRestrictions(p, reg, marks)...)
	return applyExceptions(reg, findings)
}

// resolveRegistry fails every registered identity that no longer resolves.
func resolveRegistry(p *program, reg *registry) []finding {
	keys := slices.Concat([]string{reg.uncertain, reg.transaction, reg.guardClaim, reg.observeMode, reg.proveMode, reg.prove, reg.refuse}, reg.independent,
		reg.classes, reg.absence, reg.classOwners, reg.plainFiles, []string{reg.allCauses}, reg.observing, reg.reading, reg.effects, reg.observers, reg.modeSelectors, reg.writers, reg.gated, reg.guardOwners)
	for _, group := range reg.nonProtected {
		keys = append(keys, group.Keys...)
	}
	for _, e := range reg.exceptions {
		keys = append(keys, e.fn)
		if e.observer != "" {
			keys = append(keys, e.observer, e.writer)
		}
	}
	ownerPackages := []string{reg.effectOwner, reg.gatedOwner}
	for _, r := range reg.restrictions {
		ownerPackages = append(ownerPackages, r.Packages...)
		keys = append(keys, r.Objects...)
		for _, c := range r.Callers {
			keys = append(keys, c.Fn)
		}
	}
	var findings []finding
	for _, key := range keys {
		if _, ok := p.lookup(key); !ok {
			findings = append(findings, finding{rule: registryRule, pos: "-", fn: key, msg: "registered owner not found"})
		}
	}
	loaded := map[string]bool{}
	for _, pkg := range p.pkgs {
		loaded[p.relPath(pkg.Types)] = true
	}
	for _, owner := range ownerPackages {
		if !loaded[owner] {
			findings = append(findings, finding{rule: registryRule, pos: "-", fn: owner, msg: "registered package not found"})
		}
	}
	for _, store := range slices.Concat(reg.stores.Missing(loaded), reg.absenceExtras.Missing(loaded)) {
		findings = append(findings, finding{rule: registryRule, pos: "-", fn: store, msg: "registered store package not found"})
	}
	return findings
}

// applyExceptions drops the findings a registered exception excuses and
// reports each exception that excused none as stale.
func applyExceptions(reg *registry, findings []finding) []finding {
	used := make([]bool, len(reg.exceptions))
	result := findings[:0]
	for _, f := range findings {
		i := slices.IndexFunc(reg.exceptions, func(e exception) bool {
			return e.rule == f.rule && e.fn == f.fn && e.observer == f.observer && e.writer == f.writer
		})
		if i < 0 {
			result = append(result, f)
			continue
		}
		used[i] = true
	}
	for i, e := range reg.exceptions {
		if !used[i] {
			result = append(result, finding{rule: registryRule, pos: "-", fn: e.fn, msg: "stale exception: no " + e.rule + " finding"})
		}
	}
	return result
}

// originKey resolves an object to its generic origin's key.
func originKey(p *program, obj types.Object) string {
	switch o := obj.(type) {
	case *types.Func:
		return p.key(o.Origin())
	case *types.Var:
		return p.canonical(o.Origin())
	}
	return p.key(obj)
}

func checkRestrictions(p *program, reg *registry, marks map[markCall]bool) []finding {
	usage := permission.NewUsage(reg.restrictions)
	var findings []finding
	for _, fn := range p.sortedFuncs() {
		pkg := p.relPath(fn.pkg.Types)
		callsite.References(fn.pkg.TypesInfo, fn.decl.Body, func(ref callsite.Reference) {
			key := originKey(p, ref.Object)
			if ref.Compared {
				return
			}
			if rule, why, violation := usage.Record(pkg, fn.key, key, ref.Deferred); violation {
				findings = append(findings, finding{rule: rule, pos: p.position(ref.ID.Pos()), fn: fn.key, msg: shortName(key) + " referenced outside its owners: " + why})
			}
		})
	}
	usage.Stale(func(caller, target string) bool { return marks[markCall{caller, target}] }, func(caller, problem string) {
		findings = append(findings, finding{rule: registryRule, pos: "-", fn: caller, msg: problem})
	})
	return findings
}

// checkCallbacks: proof — a proving transaction's callback returns its value
// as data; it may not assign or write through the address of variables
// owned by its caller, which would expose a value before the transaction's
// final proof. A callback is a function literal, or a named function or
// method value handed to a proving transaction; a named callback owns
// nothing of its receiver or package. Observing callbacks and report-only
// functions keep their ordinary report results.
func checkCallbacks(p *program, reg *registry, fn *funcDecl, named map[string]bool) []finding {
	if slices.Contains(reg.observers, fn.key) {
		return nil
	}
	var findings []finding
	if named[fn.key] {
		recv := receiverVar(fn)
		findings = append(findings, callbackWrites(p, fn, fn.decl.Body, func(v *types.Var) bool {
			return v == recv || v.Pkg() != nil && v.Parent() == v.Pkg().Scope()
		})...)
	}
	observed := observingCallbacks(p, reg, fn)
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		lit, ok := n.(*ast.FuncLit)
		if !ok || observed[lit] || !transactionCallback(p, reg, fn.pkg.TypesInfo.TypeOf(lit)) {
			return true
		}
		findings = append(findings, callbackWrites(p, fn, lit.Body, func(v *types.Var) bool {
			return !v.IsField() && (v.Pos() < lit.Pos() || v.Pos() >= lit.End())
		})...)
		return true
	})
	return findings
}

// callbackWrites reports each assignment to, and each address taken of, a
// variable owned reports as the caller's: an address passed on, or held in
// a local pointer, lets the callback write the caller's variable.
func callbackWrites(p *program, fn *funcDecl, body ast.Node, owned func(*types.Var) bool) []finding {
	info := fn.pkg.TypesInfo
	var findings []finding
	report := func(target *ast.Ident, how string) {
		v, isVar := info.Uses[target].(*types.Var)
		if !isVar || !owned(v) {
			return
		}
		findings = append(findings, finding{
			rule: "proof/callback-output", pos: p.position(target.Pos()), fn: fn.key,
			msg: "transaction callback " + how + " caller-owned " + target.Name + " (" + types.TypeString(v.Type(), types.RelativeTo(fn.pkg.Types)) + ")",
		})
	}
	ast.Inspect(body, func(n ast.Node) bool {
		for _, target := range assignment.Targets(info, n) {
			report(target, "assigns")
		}
		if unary, ok := n.(*ast.UnaryExpr); ok && unary.Op == token.AND {
			if target := assignment.Root(info, unary.X); target != nil {
				report(target, "writes through the address of")
			}
		}
		return true
	})
	return findings
}

// receiverVar returns fn's named receiver, or nil.
func receiverVar(fn *funcDecl) *types.Var {
	if fn.decl.Recv == nil || len(fn.decl.Recv.List) == 0 || len(fn.decl.Recv.List[0].Names) == 0 {
		return nil
	}
	if v, ok := fn.pkg.TypesInfo.Defs[fn.decl.Recv.List[0].Names[0]].(*types.Var); ok {
		return v
	}
	return nil
}

// namedCallbacks returns the functions and methods handed by name to a
// transaction that is not observing, directly or through a local variable
// holding them: `f := s.step; dir.WithLock(ctx, f)`.
func namedCallbacks(p *program, reg *registry) map[string]bool {
	named := map[string]bool{}
	for _, fn := range p.sortedFuncs() {
		info := fn.pkg.TypesInfo
		ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || info.Types[call.Fun].IsType() || observingCall(p, reg, info, call) {
				return true
			}
			for _, arg := range call.Args {
				for _, callback := range callsite.ArgumentFuncs(info, fn.decl.Body, arg) {
					if transactionCallback(p, reg, callback.Signature()) {
						named[p.key(callback)] = true
					}
				}
			}
			return true
		})
	}
	return named
}

// observingCallbacks returns the callbacks fn hands directly to an
// observing transaction.
func observingCallbacks(p *program, reg *registry, fn *funcDecl) map[*ast.FuncLit]bool {
	info := fn.pkg.TypesInfo
	observed := map[*ast.FuncLit]bool{}
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || !observingCall(p, reg, info, call) {
			return true
		}
		for _, arg := range call.Args {
			if lit, isLit := callsite.Unconverted(info, arg).(*ast.FuncLit); isLit {
				observed[lit] = true
			}
		}
		return true
	})
	return observed
}

// observingCall reports a call that runs an observing transaction: an
// observing primitive, a mode-taking read in observing mode, or a report-only
// function, which may neither prove nor write.
func observingCall(p *program, reg *registry, info *types.Info, call *ast.CallExpr) bool {
	callee := callsite.Callee(info, call)
	if callee == nil {
		return false
	}
	key := p.key(callee)
	if slices.Contains(reg.reading, key) {
		return slices.ContainsFunc(call.Args, func(arg ast.Expr) bool {
			obj := callsite.Object(info, arg)
			return obj != nil && p.key(obj) == reg.observeMode
		})
	}
	return slices.Contains(reg.observing, key) || slices.Contains(reg.observers, key)
}

func proofPolicy(p *program, reg *registry) prooforder.Policy {
	return prooforder.Policy{Key: p.key, Transaction: reg.transaction, Prove: reg.prove, Refuse: reg.refuse, Effects: reg.effects}
}

func checkEffects(p *program, reg *registry, fn *funcDecl) []finding {
	if p.relPath(fn.pkg.Types) == reg.effectOwner {
		return nil
	}
	var findings []finding
	for _, violation := range proofPolicy(p, reg).Check(fn.pkg.TypesInfo, fn.decl) {
		findings = append(findings, finding{
			rule: "proof/before-effect", pos: p.position(violation.Position), fn: fn.key,
			msg: shortName(p.key(violation.Effect)) + " acts outside the journal before a checked " + violation.Transaction + ".Prove()",
		})
	}
	return findings
}

func transactionCallback(p *program, reg *registry, t types.Type) bool {
	sig, ok := t.(*types.Signature)
	if !ok {
		return false
	}
	for i := range sig.Params().Len() {
		if proofPolicy(p, reg).IsTransaction(sig.Params().At(i).Type()) {
			return true
		}
	}
	return false
}

// checkObserver: authority — a report-only function may not prove, write or read
// in proving mode, and an acting function may not call one: its report read
// proves nothing the actor could act on. It may wait for a report lock;
// named blocking primitives are restricted.
func checkObserver(p *program, reg *registry, fn *funcDecl) []finding {
	acting := actingUses(p, reg, fn)
	if slices.Contains(reg.observers, fn.key) {
		findings := make([]finding, 0, len(acting))
		for _, use := range acting {
			findings = append(findings, finding{rule: "authority/report-only", pos: p.position(use.pos), fn: fn.key, msg: "report-only function " + use.what})
		}
		return findings
	}
	if len(acting) == 0 || slices.Contains(reg.modeSelectors, fn.key) {
		return nil
	}
	var findings []finding
	callsite.References(fn.pkg.TypesInfo, fn.decl.Body, func(ref callsite.Reference) {
		if key := originKey(p, ref.Object); !ref.Compared && slices.Contains(reg.observers, key) {
			for _, use := range acting {
				findings = append(findings, finding{
					rule: "authority/acting-reader", pos: p.position(ref.ID.Pos()), fn: fn.key,
					observer: key, writer: use.writer,
					msg: "acting function uses report-only " + shortName(key) + "; it " + use.what,
				})
			}
		}
	})
	return findings
}

// actingUse is one place where a function proves, writes or reads in
// proving mode.
type actingUse struct {
	writer string
	pos    token.Pos
	what   string
}

// actingUses returns fn's references to writers and to the proving mode,
// its calls of registered external mutations, other than opens that create
// and change nothing, and its mode-taking reads whose mode is not the
// observing constant.
func actingUses(p *program, reg *registry, fn *funcDecl) []actingUse {
	var uses []actingUse
	callsite.References(fn.pkg.TypesInfo, fn.decl.Body, func(ref callsite.Reference) {
		switch key := originKey(p, ref.Object); {
		case ref.Compared:
		case slices.Contains(reg.writers, key):
			uses = append(uses, actingUse{pos: ref.ID.Pos(), writer: key, what: "uses writer " + shortName(key)})
		case key == reg.proveMode:
			uses = append(uses, actingUse{pos: ref.ID.Pos(), what: "reads in proving mode " + shortName(key)})
		}
	})
	info := fn.pkg.TypesInfo
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if effect := mutation.Callee(p.key, reg.effects, info, fn.decl.Body, call); effect != nil {
			uses = append(uses, actingUse{pos: call.Pos(), what: "mutates through " + shortName(p.key(effect))})
		}
		for _, target := range callsite.Resolve(info, fn.decl.Body, call) {
			if !slices.Contains(reg.reading, p.key(target.Func)) {
				continue
			}
			// A proving-mode name is reported as a reference above.
			if key := p.key(callsite.Object(info, modeArgument(p, reg, target))); key != reg.observeMode && key != reg.proveMode {
				uses = append(uses, actingUse{pos: call.Pos(), what: "reads in a caller-selected mode through " + shortName(p.key(target.Func))})
			}
		}
		return true
	})
	slices.SortFunc(uses, func(a, b actingUse) int { return int(a.pos - b.pos) })
	return uses
}

// modeArgument returns the argument target passes for its reading mode:
// the parameter typed like the observing mode constant, or nil.
func modeArgument(p *program, reg *registry, target callsite.Target) ast.Expr {
	observe, ok := p.lookup(reg.observeMode)
	if !ok {
		return nil
	}
	params := target.Func.Signature().Params()
	for i := range params.Len() {
		if i < len(target.Args) && types.Identical(params.At(i).Type(), observe.Type()) {
			return target.Args[i]
		}
	}
	return nil
}

// markCall distinguishes invoking a mark from merely taking a method value.
type markCall struct{ caller, method string }

// checkIndependentMarks: proof — tx.Independent, or tx.IndependentNative,
// marks a fault decided independently of the records read, so it survives
// a failed proof; a protected class inside its argument would escape the
// proof with it.
// Mark the fault, then classify: prooferr.Classify(class, tx.Independent(io)).
func checkIndependentMarks(p *program, reg *registry, fn *funcDecl, marks map[markCall]bool) []finding {
	var findings []finding
	info := fn.pkg.TypesInfo
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		for _, target := range callsite.Resolve(info, fn.decl.Body, call) {
			if !slices.Contains(reg.independent, p.key(target.Func)) || len(target.Args) != 1 {
				continue
			}
			marks[markCall{fn.key, p.key(target.Func)}] = true
			for _, class := range carriedClasses(p, reg, fn, target.Args[0], map[*types.Var]bool{}) {
				findings = append(findings, finding{rule: "proof/independent-mark", pos: p.position(call.Pos()), fn: fn.key, msg: "marks " + shortName(class) + " independent of the records read; mark the fault, then classify it"})
			}
		}
		return true
	})
	return findings
}

// carriedClasses returns the protected classes expr carries: named,
// through a composite literal, composed by errors.Join, a %w fmt.Errorf or
// prooferr.Classify, called directly or through a local alias, or held by a
// local variable of fn through any value assigned to it. A helper's result,
// a parameter or a field is not followed.
func carriedClasses(p *program, reg *registry, fn *funcDecl, expr ast.Expr, seen map[*types.Var]bool) []string {
	fn = p.sourceOf(fn, expr)
	info := fn.pkg.TypesInfo
	expr = callsite.Unconverted(info, expr)
	if call, ok := expr.(*ast.CallExpr); ok {
		var operands []ast.Expr
		for _, target := range callsite.Resolve(info, fn.decl.Body, call) {
			operands = append(operands, composedOperands(p, fn, call, target)...)
		}
		var classes []string
		for _, operand := range operands {
			classes = append(classes, carriedClasses(p, reg, fn, operand, seen)...)
		}
		return classes
	}
	keys, _ := sentinelKeys(p, reg, fn, expr)
	classes := protectedKeys(reg, keys)
	if class := literalClass(p, reg, info, expr); class != "" {
		classes = append(classes, class)
	}
	if v := assignment.Variable(info, expr); v != nil && !seen[v] && assignment.LocalTo(fn.decl.Body, v) {
		seen[v] = true
		values, _ := assignment.Values(info, fn.decl.Body, v)
		for _, value := range values {
			if value != nil {
				classes = append(classes, carriedClasses(p, reg, fn, value, seen)...)
			}
		}
	}
	slices.Sort(classes)
	return slices.Compact(classes)
}

// checkAdmissionCalls: admission — a generic claim may not take a dedicated guard
// name, and a production submission must supply its gate.
func checkAdmissionCalls(p *program, reg *registry, fn *funcDecl) []finding {
	var findings []finding
	info := fn.pkg.TypesInfo
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		for _, target := range callsite.Resolve(info, fn.decl.Body, call) {
			key := p.key(target.Func)
			if key == reg.guardClaim && !slices.Contains(reg.guardOwners, fn.key) {
				for _, problem := range claimname.ClaimProblems(info, target.Args, reg.guardNames) {
					findings = append(findings, finding{rule: "admission/generic-claim", pos: p.position(call.Pos()), fn: fn.key, msg: problem})
				}
			}
			if slices.Contains(reg.gated, key) && p.relPath(fn.pkg.Types) != reg.gatedOwner {
				if arg := submissiongate.MissingGate(info, fn.decl.Body, target); arg != nil {
					findings = append(findings, finding{rule: "admission/nil-gate", pos: p.position(arg.Pos()), fn: fn.key, msg: "production submission without a gate: " + shortName(key)})
				}
			}
		}
		return true
	})
	return findings
}
