// Package assertion checks the test-only interface for raw cause inspection.
package assertion

import (
	"go/ast"
	"go/token"
	"go/types"
)

const Owner = "internal/testutil/causeassert"

// Bound requires a direct test failure channel. A raw match must never
// become an ordinary decision returned to the caller.
func Bound(fn *types.Func) bool {
	if fn == nil {
		return false
	}
	sig := fn.Signature()
	if sig.Recv() != nil || sig.Results().Len() != 0 || sig.Params().Len() == 0 {
		return false
	}
	first, ok := types.Unalias(sig.Params().At(0).Type()).(*types.Pointer)
	if !ok {
		return false
	}
	named, ok := types.Unalias(first.Elem()).(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "testing" && named.Obj().Name() == "T"
}

// Problem describes declarations that could export more than an assertion.
func Problem(decl ast.Decl, info *types.Info) string {
	switch node := decl.(type) {
	case *ast.FuncDecl:
		fn, ok := info.Defs[node.Name].(*types.Func)
		if !ok || !Bound(fn) {
			return "raw cause assertion must take *testing.T and return no value"
		}
	case *ast.GenDecl:
		if node.Tok != token.IMPORT {
			return "only test assertions may be declared in the raw cause owner"
		}
	}
	return ""
}
