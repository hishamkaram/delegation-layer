package callsite

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/assignment"
)

// Reference is one resolved object use inside a function body.
type Reference struct {
	ID     *ast.Ident
	Object types.Object
	// Deferred is true inside a function literal handed only as a call
	// argument, directly or through a local variable used only as one, or
	// for a function value that is neither invoked where it is named nor
	// through a local variable invoked outside such a literal.
	Deferred bool
	// Compared is true for an operand of == or !=: a mode check, not a use.
	Compared bool
}

// References calls visit for every resolved object use inside body.
func References(info *types.Info, body *ast.BlockStmt, visit func(Reference)) {
	invoked, compared := callAndComparedIdents(info, body)
	eager := eagerFunctionValues(info, body)
	walkDepth(info, body, func(n ast.Node, depth int) {
		if x, ok := n.(*ast.Ident); ok {
			if obj := info.Uses[x]; obj != nil {
				visit(Reference{ID: x, Object: obj, Deferred: depth > 0 || !invoked[x] && !eager[x], Compared: compared[x]})
			}
		}
	})
}

// walkDepth visits every node of body with its depth in deferred function
// literals: those handed only as call arguments, such as a final-consume
// callback, directly or through a local variable used only as one. Any other
// literal runs, or may run, where it stands: invoked in place, deferred or
// not, invoked through a variable, returned or stored.
func walkDepth(info *types.Info, body *ast.BlockStmt, visit func(n ast.Node, depth int)) {
	deferred := deferredLiterals(info, body)
	depth := 0
	var walk func(n ast.Node) bool
	walk = func(n ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok && deferred[lit] {
			depth++
			ast.Inspect(lit.Body, walk)
			depth--
			return false
		}
		if n != nil {
			visit(n, depth)
		}
		return true
	}
	ast.Inspect(body, walk)
}

// deferredLiterals returns body's function literals handed only as call
// arguments: written as one, or bound to a local variable of body whose
// every other use is one.
func deferredLiterals(info *types.Info, body *ast.BlockStmt) map[*ast.FuncLit]bool {
	index := newLiteralIndex(info, body)
	deferred := map[*ast.FuncLit]bool{}
	for _, lit := range index.literals {
		if index.arguments[lit] {
			deferred[lit] = true
			continue
		}
		v := index.bound[lit]
		if v == nil || v.Pos() < body.Pos() || v.Pos() >= body.End() {
			continue
		}
		deferred[lit] = !slices.ContainsFunc(index.uses[v], func(id *ast.Ident) bool { return !index.targets[id] && !index.arguments[id] })
	}
	return deferred
}

// literalIndex records how body's function literals and variables are used.
type literalIndex struct {
	literals  []*ast.FuncLit
	arguments map[ast.Expr]bool
	targets   map[*ast.Ident]bool
	bound     map[*ast.FuncLit]*types.Var
	uses      map[*types.Var][]*ast.Ident
}

func newLiteralIndex(info *types.Info, body *ast.BlockStmt) literalIndex {
	index := literalIndex{
		arguments: map[ast.Expr]bool{},
		targets:   map[*ast.Ident]bool{},
		bound:     map[*ast.FuncLit]*types.Var{},
		uses:      map[*types.Var][]*ast.Ident{},
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if info.Types[x.Fun].IsType() {
				return true
			}
			for _, arg := range x.Args {
				index.arguments[Unconverted(info, arg)] = true
			}
		case *ast.FuncLit:
			index.literals = append(index.literals, x)
		case *ast.AssignStmt:
			index.bind(info, x.Lhs, x.Rhs)
			for _, target := range x.Lhs {
				if id, isIdent := target.(*ast.Ident); isIdent {
					index.targets[id] = true
				}
			}
		case *ast.ValueSpec:
			index.bind(info, assignment.Names(x), x.Values)
		case *ast.Ident:
			if v, isVar := info.Uses[x].(*types.Var); isVar {
				index.uses[v] = append(index.uses[v], x)
			}
		}
		return true
	})
	return index
}

// bind records each literal assigned to a variable.
func (index literalIndex) bind(info *types.Info, lhs, rhs []ast.Expr) {
	if len(lhs) != len(rhs) {
		return
	}
	for i, value := range rhs {
		if lit, isLit := Unconverted(info, value).(*ast.FuncLit); isLit {
			index.bound[lit] = assignment.Variable(info, lhs[i])
		}
	}
}

// eagerFunctionValues returns the names of functions and method values
// assigned to a local variable that body invokes outside a deferred literal,
// directly or through a chain of local aliases: `claim := op.Claim;
// claim(ctx)` runs the method where it stands.
func eagerFunctionValues(info *types.Info, body *ast.BlockStmt) map[*ast.Ident]bool {
	called := map[*types.Var]bool{}
	walkDepth(info, body, func(n ast.Node, depth int) {
		if call, ok := n.(*ast.CallExpr); ok && depth == 0 {
			if v := assignment.Variable(info, Unconverted(info, call.Fun)); v != nil {
				called[v] = true
			}
		}
	})
	eager := map[*ast.Ident]bool{}
	for v := range called {
		for _, value := range aliasedValues(info, body, v) {
			if id := NameIdent(value); id != nil {
				if _, isFunc := info.Uses[id].(*types.Func); isFunc {
					eager[id] = true
				}
			}
		}
	}
	return eager
}

// callAndComparedIdents indexes the names invoked as callees and the names
// compared with == or != inside body.
func callAndComparedIdents(info *types.Info, body *ast.BlockStmt) (invoked, compared map[*ast.Ident]bool) {
	invoked, compared = map[*ast.Ident]bool{}, map[*ast.Ident]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if id := NameIdent(Unconverted(info, x.Fun)); id != nil {
				invoked[id] = true
			}
		case *ast.BinaryExpr:
			if x.Op != token.EQL && x.Op != token.NEQ {
				return true
			}
			for _, operand := range []ast.Expr{x.X, x.Y} {
				if id := NameIdent(operand); id != nil {
					compared[id] = true
				}
			}
		}
		return true
	})
	return invoked, compared
}
