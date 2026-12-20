// Package cohesion requires current architectural decisions for unusually
// large maintained sources. Size selects files for review, never a verdict.
package cohesion

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// These are nearest-rank P99 line counts in a595183, before package moves.
// Small groups use their maximum. A PR cannot raise its own reference by
// adding files. See the module organization contract for recalibration.
func reference(name string) int {
	switch {
	case strings.HasSuffix(name, "_test.go"):
		return 924
	case strings.HasSuffix(name, ".go"):
		return 770
	case path.Base(name) == "Makefile" || strings.HasSuffix(name, ".mk"):
		return 478
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".py", ".pyi":
		return 1017
	case ".mjs", ".js", ".cjs", ".ts", ".tsx", ".jsx":
		return 529
	case ".yml", ".yaml":
		return 1011
	case ".sh", ".bash", ".zsh":
		return 764
	}
	return 0
}

type decision struct {
	Path       string `json:"path"`
	SHA256     string `json:"sha256"`
	Owner      string `json:"owner"`
	Invariant  string `json:"invariant"`
	Consumers  string `json:"consumers"`
	Constraint string `json:"constraint"`
}

type source struct {
	path   string
	lines  int
	digest string
}

func measure(name string, data []byte) (source, bool) {
	limit := reference(name)
	if limit == 0 {
		if !bytes.HasPrefix(data, []byte("#!")) {
			return source{}, false
		}
		// An extensionless script still needs an owner.
		limit = 764
	}
	lines := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}
	if lines <= limit {
		return source{}, false
	}
	return source{name, lines, fmt.Sprintf("%x", sha256.Sum256(data))}, true
}

func evaluate(sources []source, decisions []decision) error {
	current := make(map[string]decision, len(decisions))
	var issues []error
	for _, d := range decisions {
		if _, ok := current[d.Path]; ok {
			issues = append(issues, fmt.Errorf("%q: duplicate ownership decision", d.Path))
		}
		current[d.Path] = d
	}
	for _, s := range sources {
		d, ok := current[s.path]
		delete(current, s.path)
		if !ok || d.SHA256 != s.digest {
			issues = append(issues, fmt.Errorf("%q (%d lines): review ownership and split independent decisions or document current cohesion in %s (sha256 %s)", s.path, s.lines, policy, s.digest))
			continue
		}
		for _, field := range []string{d.Owner, d.Invariant, d.Consumers, d.Constraint} {
			if strings.TrimSpace(field) == "" {
				issues = append(issues, fmt.Errorf("%q: incomplete ownership decision in %s, require owner, invariant, consumers and extraction constraint", s.path, policy))
				break
			}
		}
	}
	var stale []string
	for name := range current {
		stale = append(stale, name)
	}
	slices.Sort(stale)
	for _, name := range stale {
		issues = append(issues, fmt.Errorf("%q: remove stale ownership decision from %s", name, policy))
	}
	return errors.Join(issues...)
}
