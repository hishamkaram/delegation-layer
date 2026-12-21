// Package dependencies applies the same direct import policy to maintained Go
// source even when a platform or build constraint excludes it from type loading.
package dependencies

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/architecture/layer"
	"golang.org/x/mod/modfile"
)

func Check(tree fs.FS, names []string) error {
	data, err := fs.ReadFile(tree, "go.mod")
	if err != nil {
		return err
	}
	module := modfile.ModulePath(data)
	if module == "" {
		return errors.New("go.mod: missing module identity for dependency checks")
	}
	var failures []error
	for _, name := range names {
		if path.Ext(name) != ".go" {
			continue
		}
		if err := checkImports(tree, module, name); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func checkImports(tree fs.FS, module, name string) error {
	data, err := fs.ReadFile(tree, name)
	if err != nil {
		return err
	}
	files := token.NewFileSet()
	parsed, err := parser.ParseFile(files, name, data, parser.ImportsOnly|parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	from := path.Dir(name)
	test := strings.HasSuffix(name, "_test.go")
	var failures []error
	for _, spec := range parsed.Imports {
		target, decodeErr := strconv.Unquote(spec.Path.Value)
		if decodeErr != nil {
			return fmt.Errorf("%s: import: %w", files.Position(spec.Pos()), decodeErr)
		}
		to, internal := strings.CutPrefix(target, module+"/")
		if !internal {
			continue
		}
		if msg := layer.Rule(from, to, test, !test && layer.Within(from, "cmd")); msg != "" {
			failures = append(failures, fmt.Errorf("%s: %s (%s imports %s)", files.Position(spec.Pos()), msg, from, to))
		}
	}
	return errors.Join(failures...)
}
