package submissiongate

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/assignment"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/callsite"
)

// MissingGate returns the submitted gate argument when it is provably nil.
func MissingGate(info *types.Info, body *ast.BlockStmt, target callsite.Target) ast.Expr {
	if arg := gateArgument(target); arg != nil && nilGate(info, body, arg) {
		return arg
	}
	return nil
}

func gateArgument(target callsite.Target) ast.Expr {
	params := target.Func.Signature().Params()
	for i := range params.Len() {
		if params.At(i).Name() == "gate" && i < len(target.Args) {
			return target.Args[i]
		}
	}
	return nil
}

// nilGate reports a gate that is nil at arg: definitely nil, or a local
// variable of body, whose address is never taken, whose last unconditional
// assignment before arg, with no other write between them, gives it a
// definitely nil value.
func nilGate(info *types.Info, body *ast.BlockStmt, arg ast.Expr) bool {
	arg = callsite.Unconverted(info, arg)
	if definitelyNil(info, body, arg, map[*types.Var]bool{}) {
		return true
	}
	v := assignment.Variable(info, arg)
	if v == nil || !assignment.LocalTo(body, v) {
		return false
	}
	if _, addressed := assignment.Values(info, body, v); addressed {
		return false
	}
	last, value := lastUnconditionalValue(info, body, v, arg)
	if last == nil || !definitelyNil(info, body, value, map[*types.Var]bool{}) {
		return false
	}
	return !writesBetween(info, body, v, last.End(), arg.Pos())
}

// definitelyNil reports expr nil on every path: the literal nil, the zero
// value of a declaration without one (a nil expr), or a local variable of
// body whose address is never taken and whose every value, followed through
// local aliases, is definitely nil. A variable bound elsewhere, such as by
// range, has no recorded value.
func definitelyNil(info *types.Info, body *ast.BlockStmt, expr ast.Expr, path map[*types.Var]bool) bool {
	expr = callsite.Unconverted(info, expr)
	if expr == nil || info.Types[expr].IsNil() {
		return true
	}
	v := assignment.Variable(info, expr)
	if v == nil || path[v] || !assignment.LocalTo(body, v) {
		return false
	}
	values, addressed := assignment.Values(info, body, v)
	if addressed || len(values) == 0 {
		return false
	}
	path[v] = true
	defer delete(path, v)
	return !slices.ContainsFunc(values, func(value ast.Expr) bool { return !definitelyNil(info, body, value, path) })
}

// lastUnconditionalValue returns the last statement before arg that
// assigns v unconditionally, being a statement of a block that encloses
// arg, and the value it assigns; nil when there is none.
func lastUnconditionalValue(info *types.Info, body *ast.BlockStmt, v *types.Var, arg ast.Expr) (ast.Stmt, ast.Expr) {
	var last ast.Stmt
	var value ast.Expr
	for _, block := range enclosingBlocks(body, arg) {
		for _, stmt := range block {
			if stmt.End() > arg.Pos() {
				break
			}
			if assigned, ok := statementValue(info, stmt, v); ok && (last == nil || stmt.Pos() > last.Pos()) {
				last, value = stmt, assigned
			}
		}
	}
	return last, value
}

// enclosingBlocks returns the statement lists of body that contain node,
// outermost first.
func enclosingBlocks(body *ast.BlockStmt, node ast.Node) [][]ast.Stmt {
	var blocks [][]ast.Stmt
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil || n.Pos() > node.Pos() || n.End() < node.End() {
			return false
		}
		if stmts := assignment.BlockStatements(n); stmts != nil {
			blocks = append(blocks, stmts)
		}
		return true
	})
	return blocks
}

// statementValue returns the value stmt assigns v, when it is an
// assignment or declaration of v.
func statementValue(info *types.Info, stmt ast.Stmt, v *types.Var) (ast.Expr, bool) {
	var lhs, rhs []ast.Expr
	switch s := stmt.(type) {
	case *ast.AssignStmt:
		lhs, rhs = s.Lhs, s.Rhs
	case *ast.DeclStmt:
		decl, ok := s.Decl.(*ast.GenDecl)
		if !ok {
			return nil, false
		}
		for _, spec := range decl.Specs {
			if vs, isValue := spec.(*ast.ValueSpec); isValue {
				for i, name := range vs.Names {
					if assignment.Variable(info, name) == v {
						return assignment.ValueAt(assignment.Names(vs), vs.Values, i), true
					}
				}
			}
		}
		return nil, false
	default:
		return nil, false
	}
	for i, target := range lhs {
		if assignment.Variable(info, target) == v {
			return assignment.ValueAt(lhs, rhs, i), true
		}
	}
	return nil, false
}

// writesBetween reports any write of v inside body strictly between from
// and to.
func writesBetween(info *types.Info, body *ast.BlockStmt, v *types.Var, from, to token.Pos) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if n != nil && n.Pos() >= from && n.End() <= to && assignment.Writes(info, n, v) {
			found = true
		}
		return !found
	})
	return found
}
