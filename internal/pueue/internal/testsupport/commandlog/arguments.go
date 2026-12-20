package commandlog

import (
	"os"
	"strings"
	"testing"
)

func Read(t *testing.T, path string) [][]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var all [][]string
	var current []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		switch {
		case strings.HasPrefix(line, "argc="):
			current = nil
		case strings.HasPrefix(line, "arg="):
			current = append(current, strings.TrimPrefix(line, "arg="))
		case line == "---":
			all = append(all, current)
		}
	}
	return all
}

func Count(invocations [][]string, command string) int {
	count := 0
	for _, args := range invocations {
		if len(args) > 2 && args[2] == command {
			count++
		}
	}
	return count
}
