// Command check-organization checks maintained paths on every CI change scope.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/organization"
	"github.com/hishamkaram/delegation-layer/internal/organization/cohesion"
	"github.com/hishamkaram/delegation-layer/internal/organization/dependencies"
	"github.com/hishamkaram/delegation-layer/internal/sourceinventory"
)

func check(root string) error {
	paths, err := sourceinventory.Maintained(root)
	if err != nil {
		return err
	}
	var failures []error
	canonical, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	canonical, err = filepath.EvalSymlinks(canonical)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(paths))
	for _, file := range paths {
		name, relErr := filepath.Rel(canonical, file)
		if relErr != nil {
			return relErr
		}
		names = append(names, filepath.ToSlash(name))
	}
	tree := os.DirFS(canonical)
	groups, err := organization.Families(tree, names)
	if err != nil {
		return err
	}
	for _, group := range groups {
		files := make([]string, 0, len(group))
		for _, path := range group {
			files = append(files, filepath.Base(path))
		}
		failures = append(failures, fmt.Errorf("%s: %q share a grouping prefix. Move each responsibility to its owning package with local names", filepath.Dir(group[0]), files))
	}
	failures = append(failures, cohesion.Check(tree, names), dependencies.Check(tree, names))
	return errors.Join(failures...)
}

func main() {
	if err := check("."); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
