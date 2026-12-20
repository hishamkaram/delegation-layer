// Package markauthority prevents interface dispatch from hiding a journal fault marker.
package markauthority

import (
	"go/ast"
	"go/types"
	"slices"

	"golang.org/x/tools/refactor/satisfy"
)

// Escapes finds interface conversions that erase the registered method's
// identity. A matching method spelling alone conveys no transaction authority.
// Report the containing file once per method. Finder records type pairs,
// including implicit conversions in calls and returns, without expression positions.
func Escapes(info *types.Info, file *ast.File, markers []string, key func(types.Object) string) []string {
	var finder satisfy.Finder
	finder.Find(info, []*ast.File{file})
	var result []string
	for pair := range finder.Result {
		target := types.NewMethodSet(pair.LHS)
		for i := range target.Len() {
			method := target.At(i).Obj()
			obj, _, _ := types.LookupFieldOrMethod(pair.RHS, false, method.Pkg(), method.Name())
			if obj == nil {
				continue
			}
			identity := key(obj)
			if slices.Contains(markers, identity) && !slices.Contains(result, identity) {
				result = append(result, identity)
			}
		}
	}
	slices.Sort(result)
	return result
}
