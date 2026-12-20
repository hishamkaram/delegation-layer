package claimname

import (
	"go/ast"
	"go/constant"
	"go/types"
	"slices"
)

// ClaimProblems reports a generic claim of a dedicated guard name, or
// of a name it cannot resolve to a constant.
func ClaimProblems(info *types.Info, args []ast.Expr, names []string) []string {
	var findings []string
	for _, arg := range args {
		tv := info.Types[arg]
		if basic, ok := tv.Type.Underlying().(*types.Basic); !ok || basic.Info()&types.IsString == 0 {
			continue
		}
		if tv.Value == nil {
			findings = append(findings, "generic claim of an unresolved guard name "+types.ExprString(arg))
			continue
		}
		if name := constant.StringVal(tv.Value); slices.Contains(names, name) {
			findings = append(findings, "generic claim of dedicated guard "+name)
		}
	}
	return findings
}
