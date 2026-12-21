// Package typedsource loads one module with independent views of production
// and test sources. Both share the same file set and type identities.
package typedsource

import (
	"errors"
	"fmt"
	"go/ast"
	"os"
	"strings"

	"golang.org/x/tools/go/packages"
)

// File retains the correct type environment for a single source file.
type File struct {
	Syntax  *ast.File
	Package *packages.Package
	Test    bool
}

// Module never indexes a production declaration twice via its test variant.
type Module struct {
	Production []*packages.Package
	Files      []File
}

func Load(dir string) (Module, error) {
	cfg := &packages.Config{
		Mode: packages.LoadSyntax | packages.NeedModule | packages.NeedForTest,
		Dir:  dir, Tests: true,
		Env:        append(os.Environ(), "GOWORK=off"),
		BuildFlags: []string{"-mod=readonly"},
	}
	pkgs, err := packages.Load(cfg, "./...")
	if err != nil {
		return Module{}, fmt.Errorf("load module %s: %w", dir, err)
	}
	var failures []error
	packages.Visit(pkgs, nil, func(pkg *packages.Package) {
		for _, problem := range pkg.Errors {
			failures = append(failures, fmt.Errorf("%s: %s", pkg.PkgPath, problem.Error()))
		}
	})
	if len(failures) > 0 {
		return Module{}, errors.Join(failures...)
	}
	var result Module
	seen := map[string]bool{}
	for _, pkg := range pkgs {
		if pkg.Name == "main" && strings.HasSuffix(pkg.ID, ".test") {
			continue
		}
		if pkg.Module == nil {
			return Module{}, fmt.Errorf("load module %s: package %s has no module", dir, pkg.PkgPath)
		}
		if pkg.ForTest == "" {
			result.Production = append(result.Production, pkg)
		}
		for _, f := range pkg.Syntax {
			name := pkg.Fset.PositionFor(f.Pos(), false).Filename
			test := strings.HasSuffix(name, "_test.go")
			if test != (pkg.ForTest != "") || seen[name] {
				continue
			}
			seen[name] = true
			result.Files = append(result.Files, File{Syntax: f, Package: pkg, Test: test})
		}
	}
	if len(result.Production) == 0 || len(result.Files) == 0 {
		return Module{}, fmt.Errorf("load module %s: no production sources", dir)
	}
	return result, nil
}
