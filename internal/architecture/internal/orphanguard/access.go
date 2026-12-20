// Package orphanguard confines deliberate detached launches to their test authority.
package orphanguard

import (
	"go/ast"
	"go/types"
)

const owner = "internal/lifetime/testsupport/orphan"

type Use struct {
	Name string
	ID   *ast.Ident
}

// Outside returns low-level process operations outside the fixed child
// launcher, including method expressions, aliases and test sources.
func Outside(pkg string, test bool, file *ast.File, info *types.Info) []Use {
	var uses []Use
	for _, decl := range file.Decls {
		if launcher(decl, pkg, test) {
			continue
		}
		for node := range ast.Preorder(decl) {
			id, ok := node.(*ast.Ident)
			if !ok || id.Name != "StartProcess" && id.Name != "Release" {
				continue
			}
			fn, ok := info.Uses[id].(*types.Func)
			if !ok || fn.Pkg() == nil || fn.Pkg().Path() != "os" {
				continue
			}
			key := fn.Origin().FullName()
			if key == "os.StartProcess" || key == "(*os.Process).Release" {
				uses = append(uses, Use{Name: key, ID: id})
			}
		}
	}
	return uses
}

func launcher(decl ast.Decl, pkg string, test bool) bool {
	fn, ok := decl.(*ast.FuncDecl)
	return ok && !test && pkg == owner && fn.Recv == nil && fn.Name.Name == "start"
}
