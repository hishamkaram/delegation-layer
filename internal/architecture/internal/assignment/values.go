package assignment

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

func Operands(n ast.Node) (lhs, rhs []ast.Expr) {
	switch s := n.(type) {
	case *ast.AssignStmt:
		return s.Lhs, s.Rhs
	case *ast.ValueSpec:
		return Names(s), s.Values
	default:
		return nil, nil
	}
}

// Values returns every value body assigns to v: nil for a
// declaration without a value, and the whole call for a multi-value
// assignment. addressed is true when body takes v's address.
func Values(info *types.Info, body *ast.BlockStmt, v *types.Var) (values []ast.Expr, addressed bool) {
	ast.Inspect(body, func(n ast.Node) bool {
		if s, ok := n.(*ast.UnaryExpr); ok {
			addressed = addressed || s.Op == token.AND && Variable(info, s.X) == v
		}
		lhs, rhs := Operands(n)
		for i, target := range lhs {
			if Variable(info, target) == v {
				values = append(values, ValueAt(lhs, rhs, i))
			}
		}
		return true
	})
	return values, addressed
}

// ValueAt is the value assigned to lhs[i]: nil when there is none.
func ValueAt(lhs, rhs []ast.Expr, i int) ast.Expr {
	switch len(rhs) {
	case 0:
		return nil
	case len(lhs):
		return rhs[i]
	}
	return rhs[0]
}

// Variable resolves a plain identifier to the variable it names.
func Variable(info *types.Info, expr ast.Expr) *types.Var {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok {
		return nil
	}
	if v, isVar := info.Defs[id].(*types.Var); isVar {
		return v
	}
	if v, isVar := info.Uses[id].(*types.Var); isVar {
		return v
	}
	return nil
}

// LocalTo reports v declared inside body.
func LocalTo(body *ast.BlockStmt, v *types.Var) bool {
	return v.Pos() >= body.Pos() && v.Pos() < body.End()
}

func BlockStatements(n ast.Node) []ast.Stmt {
	switch b := n.(type) {
	case *ast.BlockStmt:
		return b.List
	case *ast.CaseClause:
		return b.Body
	case *ast.CommClause:
		return b.Body
	}
	return nil
}

// Writes reports n assigning v, or taking its address, anywhere inside it.
func Writes(info *types.Info, n ast.Node, v *types.Var) bool {
	found := false
	ast.Inspect(n, func(m ast.Node) bool {
		if unary, ok := m.(*ast.UnaryExpr); ok && unary.Op == token.AND && Variable(info, Root(info, unary.X)) == v {
			found = true
		}
		if slices.ContainsFunc(Targets(info, m), func(id *ast.Ident) bool { return Variable(info, id) == v }) {
			found = true
		}
		return !found
	})
	return found
}

// Targets returns the root variables written by an assignment, an
// increment or a range assigning existing variables, through fields,
// indexes and dereferences.
func Targets(info *types.Info, n ast.Node) []*ast.Ident {
	var lhs []ast.Expr
	switch s := n.(type) {
	case *ast.AssignStmt:
		lhs = s.Lhs
	case *ast.IncDecStmt:
		lhs = []ast.Expr{s.X}
	case *ast.RangeStmt:
		if s.Tok == token.ASSIGN {
			lhs = slices.DeleteFunc([]ast.Expr{s.Key, s.Value}, func(e ast.Expr) bool { return e == nil })
		}
	}
	var result []*ast.Ident
	for _, expr := range lhs {
		if id := Root(info, expr); id != nil {
			result = append(result, id)
		}
	}
	return result
}

func Root(info *types.Info, expr ast.Expr) *ast.Ident {
	for {
		switch e := expr.(type) {
		case *ast.Ident:
			return e
		case *ast.SelectorExpr:
			if info.Selections[e] == nil { // package-qualified variable
				return e.Sel
			}
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.StarExpr:
			expr = e.X
		case *ast.ParenExpr:
			expr = e.X
		default:
			return nil
		}
	}
}

func Names(vs *ast.ValueSpec) []ast.Expr {
	names := make([]ast.Expr, len(vs.Names))
	for i, name := range vs.Names {
		names[i] = name
	}
	return names
}
