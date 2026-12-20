package runtimegraph

import (
	"github.com/hishamkaram/delegation-layer/internal/architecture/layer"
	"golang.org/x/tools/go/packages"
)

// Runtime follows production command imports using the canonical package graph.
// A fixture-shaped package newly reachable from a real binary cannot opt out.
func Runtime(module string, production []*packages.Package) map[string]bool {
	byPath := map[string]*packages.Package{}
	for _, pkg := range production {
		byPath[pkg.PkgPath] = pkg
	}
	seen := map[string]bool{}
	var visit func(string)
	visit = func(path string) {
		pkg := byPath[path]
		if pkg == nil || seen[path] {
			return
		}
		seen[path] = true
		for _, dep := range pkg.Imports {
			visit(dep.PkgPath)
		}
	}
	for path := range byPath {
		if layer.Within(path, module+"/cmd") {
			visit(path)
		}
	}
	return seen
}
