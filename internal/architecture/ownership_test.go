package architecture

import (
	"go/ast"
	"slices"
	"strconv"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/typedsource"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/assertion"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/capability"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/markauthority"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/orphanguard"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/runtimegraph"
	"github.com/hishamkaram/delegation-layer/internal/architecture/layer"
)

// checkOwnership runs on both production and test syntax. Use the actual
// declaring package, even for selectors spelled through an alias or dot import.
func checkOwnership(p *program, reg *registry) []finding {
	var result []finding
	runtime := runtimegraph.Runtime(p.module, p.pkgs)
	for _, source := range p.files {
		pkg := source.Package
		from := p.relPath(pkg.Types)
		if !source.Test && from == assertion.Owner {
			for _, decl := range source.Syntax.Decls {
				if issue := assertion.Problem(decl, pkg.TypesInfo); issue != "" {
					result = append(result, finding{rule: "ownership/assertion", pos: p.position(decl.Pos()), fn: from, msg: issue})
				}
			}
		}
		result = append(result, checkImports(p, source, from, !source.Test && runtime[pkg.PkgPath])...)
		for _, use := range orphanguard.Outside(from, source.Test, source.Syntax, pkg.TypesInfo) {
			result = append(result, finding{rule: "ownership/orphan", pos: p.position(use.ID.Pos()), fn: from, msg: use.Name + " outside the deliberate orphan launcher"})
		}
		for _, method := range markauthority.Escapes(pkg.TypesInfo, source.Syntax, reg.independent, p.key) {
			result = append(result, finding{rule: "ownership/mark", pos: p.position(source.Syntax.Package), fn: from, msg: shortName(method) + " exposed through an interface"})
		}
		if capability.Protected(from) {
			result = append(result, checkCapabilities(p, source, from, reg.writers)...)
		}
	}
	return result
}

func checkImports(p *program, source typedsource.File, from string, runtime bool) []finding {
	var result []finding
	for _, imp := range source.Syntax.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			result = append(result, finding{rule: registryRule, pos: p.position(imp.Pos()), fn: from, msg: err.Error()})
			continue
		}
		to := p.relative(path)
		if msg := layer.Rule(from, to, source.Test, runtime); msg != "" {
			result = append(result, finding{rule: "ownership/import", pos: p.position(imp.Pos()), fn: from, msg: msg})
		}
	}
	return result
}

func checkCapabilities(p *program, source typedsource.File, from string, writers []string) []finding {
	var result []finding
	for n := range ast.Preorder(source.Syntax) {
		id, ok := n.(*ast.Ident)
		if !ok {
			continue
		}
		obj := source.Package.TypesInfo.Uses[id]
		if obj == nil {
			continue
		}
		msg := capability.Use(p.module, from, obj)
		if msg == "" && slices.Contains(writers, originKey(p, obj)) {
			msg = "writer " + shortName(p.key(obj))
		}
		if msg != "" {
			result = append(result, finding{rule: "ownership/capability", pos: p.position(id.Pos()), fn: from, msg: msg})
		}
	}
	return result
}
