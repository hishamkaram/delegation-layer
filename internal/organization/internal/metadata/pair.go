// Package metadata recognizes tool-defined file pairs in the same directory.
package metadata

import "path"

// Stem groups the repository Go pin used by CI with the Go module,
// and an npm lockfile with the manifest it supplements.
func Stem(name string, present map[string]bool) (string, bool) {
	if name == ".go-version" && present["go.mod"] && present["go.sum"] {
		return "go", true
	}
	if path.Base(name) == "package-lock.json" && present[path.Join(path.Dir(name), "package.json")] {
		return "package", true
	}
	return "", false
}
