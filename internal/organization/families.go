// Package organization detects filename families which stand in for packages.
// It makes no inference about which code may own state or perform a mutation.
package organization

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/hishamkaram/delegation-layer/internal/organization/internal/buildvariant"
	"github.com/hishamkaram/delegation-layer/internal/organization/internal/metadata"
	"github.com/hishamkaram/delegation-layer/internal/organization/internal/schedulerstate"
)

// Families returns every conflicting path, sorted for stable diagnostics.
// A bare name also belongs to its prefixed family. An ordinary
// Go implementation, its platform variants and its tests form one stem.
func Families(tree fs.FS, paths []string) ([][]string, error) {
	present := make(map[string]bool, len(paths))
	for _, p := range paths {
		present[p] = true
	}
	type key struct{ directory, prefix string }
	groups := make(map[key]map[string][]string)
	for _, path := range paths {
		name := logicalName(filepath.Base(path))
		if canonical, ok := metadata.Stem(path, present); ok {
			name = canonical
		} else if canonical, ok := schedulerstate.Stem(path, present); ok {
			name = canonical
		} else if strings.HasSuffix(path, ".go") {
			var err error
			name, err = buildvariant.Stem(tree, path, name, present)
			if err != nil {
				return nil, err
			}
		}
		// Leading separators mark private or hidden files. The first word
		// still identifies the family, including in test__name.py.
		name = strings.TrimLeftFunc(name, separator)
		head := leadingWord(name)
		if head == "" {
			continue
		}
		if head == name {
			// A pair like Reader.go and reader.py has no grouping suffix.
			name = strings.ToLower(name)
		}
		k := key{filepath.Dir(path), strings.ToLower(head)}
		if groups[k] == nil {
			groups[k] = make(map[string][]string)
		}
		groups[k][name] = append(groups[k][name], path)
	}
	var conflicts [][]string
	for _, stems := range groups {
		if len(stems) < 2 {
			continue
		}
		var files []string
		for _, members := range stems {
			files = append(files, members...)
		}
		slices.Sort(files)
		conflicts = append(conflicts, files)
	}
	slices.SortFunc(conflicts, func(a, b []string) int { return strings.Compare(a[0], b[0]) })
	return conflicts, nil
}

func logicalName(file string) string {
	file = strings.TrimPrefix(file, ".")
	ext := filepath.Ext(file)
	stem := strings.TrimSuffix(file, ext)
	switch ext {
	case ".py":
		return strings.TrimPrefix(stem, "test_")
	case ".js", ".mjs", ".cjs":
		return strings.TrimSuffix(stem, ".test")
	case ".go":
		stem = strings.TrimSuffix(stem, "_test")
		// Strip only compiler suffixes used by the supported build matrix.
		for _, suffix := range []string{"_amd64", "_arm64"} {
			if strings.HasSuffix(stem, suffix) {
				stem = strings.TrimSuffix(stem, suffix)
				break
			}
		}
		for _, suffix := range []string{"_linux", "_darwin"} {
			if strings.HasSuffix(stem, suffix) {
				return strings.TrimSuffix(stem, suffix)
			}
		}
	}
	return stem
}

func separator(r rune) bool {
	return r == '-' || r == '_' || r == '.' || unicode.IsSpace(r)
}

func leadingWord(stem string) string {
	var previous rune
	var previousStart int
	for pos, current := range stem {
		if separator(current) {
			if pos == len(stem)-1 {
				return stem
			}
			return stem[:pos]
		}
		if unicode.IsUpper(current) && (unicode.IsLower(previous) || unicode.IsDigit(previous)) {
			return stem[:pos]
		}
		// In XMLRead the last uppercase letter starts the next word.
		if previousStart > 0 && unicode.IsUpper(previous) && unicode.IsLower(current) {
			return stem[:previousStart]
		}
		previousStart, previous = pos, current
	}
	return stem
}
