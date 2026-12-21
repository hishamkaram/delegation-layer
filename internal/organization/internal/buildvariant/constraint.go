// Package buildvariant identifies named Go platform companions whose
// selection depends on source constraints instead of compiler suffixes.
package buildvariant

import (
	"fmt"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"strings"
)

// Stem collapses a platform companion only when the declared selection
// accounts for that suffix. A missing or unrelated condition keeps the name.
func Stem(tree fs.FS, name, stem string, present map[string]bool) (string, error) {
	base, other := strings.CutSuffix(stem, "_other")
	if !other && !strings.HasSuffix(stem, "_unix") {
		return stem, nil
	}
	condition, err := selection(tree, name)
	if err != nil {
		return "", fmt.Errorf("read platform constraint in %s: %w", name, err)
	}
	if !other && condition == "unix" {
		return strings.TrimSuffix(stem, "_unix"), nil
	}
	// Keep the compiler suffix and test role of the candidate. A production
	// file or another architecture cannot supply its missing counterpart.
	suffix, matched := strings.CutPrefix(path.Base(name), stem)
	if other && matched && complementary(condition, path.Join(path.Dir(name), base), suffix, present) {
		return base, nil
	}
	return stem, nil
}

func complementary(expr, base, suffix string, present map[string]bool) bool {
	linux, darwin := present[base+"_linux"+suffix], present[base+"_darwin"+suffix]
	switch {
	case linux && darwin:
		return expr == "!linux && !darwin" || expr == "!darwin && !linux"
	case linux:
		return expr == "!linux"
	case darwin:
		return expr == "!darwin"
	default:
		return false
	}
}

func selection(tree fs.FS, name string) (string, error) {
	data, err := fs.ReadFile(tree, name)
	if err != nil {
		return "", err
	}
	parsed, err := parser.ParseFile(token.NewFileSet(), name, data, parser.PackageClauseOnly|parser.ParseComments)
	if err != nil {
		return "", err
	}
	var predicate string
	for _, group := range parsed.Comments {
		for _, line := range group.List {
			if line.Pos() >= parsed.Package || !constraint.IsGoBuild(line.Text) {
				continue
			}
			if predicate != "" {
				return "", fmt.Errorf("multiple go:build directives")
			}
			expr, parseErr := constraint.Parse(line.Text)
			if parseErr != nil {
				return "", parseErr
			}
			predicate = expr.String()
		}
	}
	return predicate, nil
}
