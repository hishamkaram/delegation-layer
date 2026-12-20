// Package architecture holds the type-aware durability architecture guard.
// It is test-only: `go test ./internal/architecture` loads the module with
// go/packages and enforces the rules in agents/_data/delegation-invariants.md
// §4 and §5 that review alone kept missing.
package architecture

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// reportEnv prints the full typed inventory of findings.
const reportEnv = "DELEGATE_ARCH_REPORT"

func TestDurabilityArchitecture(t *testing.T) {
	start := time.Now()
	p, err := loadProgram(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.funcs) == 0 {
		t.Fatal("empty inventory: no declared functions loaded")
	}
	findings := check(p, durabilityRegistry())
	registryProblems, violations := splitRegistry(findings)
	for _, problem := range registryProblems {
		t.Error(problem)
	}
	if os.Getenv(reportEnv) == "1" {
		t.Log("\n" + inventory(violations))
	}
	t.Logf("%d packages, %d functions, %d findings in %s", len(p.pkgs), len(p.funcs), len(violations), time.Since(start).Round(time.Millisecond))
	for _, violation := range violations {
		t.Error(violation)
	}
}

func splitRegistry(findings []finding) (registryProblems, violations []finding) {
	for _, f := range findings {
		if f.rule == registryRule {
			registryProblems = append(registryProblems, f)
		} else {
			violations = append(violations, f)
		}
	}
	return registryProblems, violations
}

// inventory renders every finding, then counts per package and rule.
func inventory(findings []finding) string {
	lines := make([]string, 0, len(findings))
	counts := map[string]map[string]int{}
	for _, f := range findings {
		lines = append(lines, f.String())
		pkg := filepath.Dir(strings.SplitN(f.pos, ":", 2)[0])
		if counts[pkg] == nil {
			counts[pkg] = map[string]int{}
		}
		counts[pkg][f.rule]++
	}
	sort.Strings(lines)
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(line + "\n")
	}
	b.WriteString("\nper-package counts:\n")
	pkgs := make([]string, 0, len(counts))
	for pkg := range counts {
		pkgs = append(pkgs, pkg)
	}
	sort.Strings(pkgs)
	for _, pkg := range pkgs {
		rules := make([]string, 0, len(counts[pkg]))
		for rule, n := range counts[pkg] {
			rules = append(rules, fmt.Sprintf("%s=%d", rule, n))
		}
		sort.Strings(rules)
		fmt.Fprintf(&b, "%s %s\n", pkg, strings.Join(rules, " "))
	}
	fmt.Fprintf(&b, "total %d\n", len(findings))
	return b.String()
}
