// Package layer enforces import direction, independently of write privileges.
package layer

import (
	"slices"
	"strings"
)

// Within matches import paths at a package segment boundary.
func Within(path, root string) bool {
	return path == root || strings.HasPrefix(path, root+"/")
}

// Fixture identifies namespaces reserved for fixture code. An import
// from production cannot grant itself a test-only permission.
func Fixture(path string) bool {
	for part := range strings.SplitSeq(path, "/") {
		if part == "testutil" || part == "testsupport" || strings.HasSuffix(part, "fixture") {
			return true
		}
	}
	return false
}

// Rule returns the violated contract for one direct, resolved import.
// Test sources may compose real entry points. Runtime code must not reach
// test helpers, even through an intervening package.
func Rule(from, to string, test, runtime bool) string {
	if runtime && Fixture(to) {
		return "runtime imports test support"
	}
	if test || Fixture(from) {
		return ""
	}
	if Fixture(to) {
		return "non-test package imports test support"
	}
	if to == "internal/app" && Within(from, "internal") && !Within(from, "internal/tui") {
		return "application composition belongs to entry points"
	}
	if Within(from, "internal/app/response") && (Within(to, "internal/app/responsehuman") || Within(to, "internal/app/responsejson")) {
		return "response data imports presentation"
	}
	if display(to) && !watches(from, to) {
		return "only code that shows a task to a person may read display output"
	}
	return coordinationImport(from, to)
}

// display identifies the packages that describe provider output to people.
func display(path string) bool {
	inner, provider := strings.CutPrefix(path, "internal/provider/")
	return provider && slices.Contains(strings.Split(inner, "/"), "display")
}

// watches lists who may use them. A package that runs a task or decides its
// result is never one of them, so display output cannot change an outcome. A
// provider may only name its own converter in its registration.
func watches(from, to string) bool {
	name, provider := strings.CutPrefix(from, "internal/provider/")
	registration := provider && !strings.Contains(name, "/") && to == from+"/display"
	return from == "internal/provider" || registration || display(from) || Within(from, "internal/attach") || from == "internal/tasklifecycle/observe/workingdetail"
}

func coordinationImport(from, to string) string {
	if Within(from, "internal/admission/profile") && Within(to, "internal/admission/preparation") {
		return "profile imports its preparation coordinator"
	}
	if Within(from, "internal/taskdir") && Within(to, "internal/tasklifecycle") {
		return "storage imports task orchestration"
	}
	if (Within(from, "internal/workspace") || Within(from, "internal/workspacefiles")) && Within(to, "internal/workspaces") {
		return "workspace primitives import workspace orchestration"
	}
	if Within(from, "internal/app/commandinput") && Within(to, "internal/app/commandparser") {
		return "command data imports its parser"
	}
	return domainImport(from, to)
}

func domainImport(from, to string) string {
	if Within(from, "internal/task") || Within(from, "internal/controlrecord") || Within(from, "internal/boundedio") {
		for _, outer := range []string{"internal/app", "internal/taskdir", "internal/pueue", "internal/lifetime", "internal/supervisor", "internal/tasklifecycle", "internal/execution", "internal/guardian", "internal/admission"} {
			if Within(to, outer) {
				return "domain imports runtime"
			}
		}
	}
	return ""
}
