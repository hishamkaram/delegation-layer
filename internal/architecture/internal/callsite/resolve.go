package callsite

import (
	"go/ast"
	"go/types"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/assignment"
)

// Object resolves an identifier or qualified selector to its
// object, following parentheses.
func Object(info *types.Info, expr ast.Expr) types.Object {
	switch e := Unconverted(info, expr).(type) {
	case *ast.Ident:
		return info.Uses[e]
	case *ast.SelectorExpr:
		return info.Uses[e.Sel]
	case *ast.IndexExpr:
		return Object(info, e.X)
	case *ast.IndexListExpr:
		return Object(info, e.X)
	}
	return nil
}

// Unconverted strips conversions that preserve a function value or box a
// value in an interface. A one-argument function call is not a conversion.
func Unconverted(info *types.Info, expr ast.Expr) ast.Expr {
	for {
		expr = ast.Unparen(expr)
		call, ok := expr.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 || !info.Types[call.Fun].IsType() {
			return expr
		}
		switch info.TypeOf(call).Underlying().(type) {
		case *types.Signature, *types.Interface:
			expr = call.Args[0]
		default:
			return expr
		}
	}
}

// Callee resolves the static callee of call, including methods, method
// values of interfaces, renamed imports and generic instantiations.
func Callee(info *types.Info, call *ast.CallExpr) *types.Func {
	fn, ok := Object(info, call.Fun).(*types.Func)
	if !ok {
		return nil
	}
	return fn.Origin()
}

// NameIdent returns the identifier naming expr: a plain or qualified name.
func NameIdent(expr ast.Expr) *ast.Ident {
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return e
	case *ast.SelectorExpr:
		return e.Sel
	}
	return nil
}

// ArgumentFuncs returns the functions and methods arg names, directly or as
// a value of the local variable of body it is, followed through aliases.
func ArgumentFuncs(info *types.Info, body *ast.BlockStmt, arg ast.Expr) []*types.Func {
	values := []ast.Expr{arg}
	if v := assignment.Variable(info, arg); v != nil && assignment.LocalTo(body, v) {
		values = aliasedValues(info, body, v)
	}
	var funcs []*types.Func
	for _, value := range values {
		if fn, ok := Object(info, value).(*types.Func); ok {
			funcs = append(funcs, fn)
		}
	}
	return funcs
}

// Target is a function a call may run, with the call's arguments
// aligned to its parameters.
type Target struct {
	Func *types.Func
	Args []ast.Expr
}

// Resolve returns call's static callee, and every function or method
// value held by the local variable of body it calls through, directly or
// through a chain of local aliases: `submit := client.SubmitStagedWithGate;
// submit(...)`. A method expression, called directly or through a
// variable, passes its receiver first.
func Resolve(info *types.Info, body *ast.BlockStmt, call *ast.CallExpr) []Target {
	var targets []Target
	if fn := Callee(info, call); fn != nil {
		targets = append(targets, Target{Func: fn, Args: alignedArgs(info, call.Fun, call.Args)})
	}
	v := assignment.Variable(info, Unconverted(info, call.Fun))
	if v == nil {
		return targets
	}
	for _, value := range aliasedValues(info, body, v) {
		if fn, ok := Object(info, value).(*types.Func); ok {
			targets = append(targets, Target{Func: fn.Origin(), Args: alignedArgs(info, value, call.Args)})
		}
	}
	return targets
}

// aliasedValues returns every value body assigns to v, replacing a value
// that is itself a local variable of body by that variable's own values:
// `f := op.Claim; g := f` gives g the value op.Claim. A cycle of aliases
// contributes nothing further.
func aliasedValues(info *types.Info, body *ast.BlockStmt, v *types.Var) []ast.Expr {
	var result []ast.Expr
	seen := map[*types.Var]bool{}
	var follow func(*types.Var)
	follow = func(v *types.Var) {
		if seen[v] {
			return
		}
		seen[v] = true
		values, _ := assignment.Values(info, body, v)
		for _, value := range values {
			value = Unconverted(info, value)
			if alias := assignment.Variable(info, value); alias != nil && assignment.LocalTo(body, alias) {
				follow(alias)
				continue
			}
			result = append(result, value)
		}
	}
	follow(v)
	return result
}

// BoundReceivers returns the operands of the selectors call invokes: its
// own function, and each value of the local variable it calls through,
// directly or through a chain of local aliases.
func BoundReceivers(info *types.Info, body *ast.BlockStmt, call *ast.CallExpr) []ast.Expr {
	funs := []ast.Expr{call.Fun}
	if v := assignment.Variable(info, Unconverted(info, call.Fun)); v != nil {
		funs = append(funs, aliasedValues(info, body, v)...)
	}
	var receivers []ast.Expr
	for _, fun := range funs {
		if sel, ok := Unconverted(info, fun).(*ast.SelectorExpr); ok {
			receivers = append(receivers, sel.X)
		}
	}
	return receivers
}

// alignedArgs returns args aligned with the parameters of the function fun
// names: a method expression such as (*T).M(recv, ...) passes its receiver
// first.
func alignedArgs(info *types.Info, fun ast.Expr, args []ast.Expr) []ast.Expr {
	if sel, ok := Unconverted(info, fun).(*ast.SelectorExpr); ok && len(args) > 0 {
		if selection := info.Selections[sel]; selection != nil && selection.Kind() == types.MethodExpr {
			return args[1:]
		}
	}
	return args
}
