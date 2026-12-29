// Package raceenv owns the race-runtime options that tests give to the
// race-built processes they start.
package raceenv

import (
	"fmt"
	"os"
	"strings"
)

const variable = "GORACE"

// Options keeps the caller's race options and any exit delay it chose. Without
// one, the main goroutine of a race-built process sleeps a full second before
// every exit. Ending at once can only miss a race that first happens in that
// second, while the process is already exiting.
func Options(options string) string {
	if strings.Contains(options, "atexit_sleep_ms=") {
		return options
	}
	return strings.TrimPrefix(options+" atexit_sleep_ms=0", " ")
}

// Prepare returns a copy of environment for a race-built child, with exactly
// one race entry. It never reads the process environment.
func Prepare(environment []string) []string {
	options := ""
	prepared := make([]string, 0, len(environment)+1)
	for _, entry := range environment {
		if value, found := strings.CutPrefix(entry, variable+"="); found {
			options = value
			continue
		}
		prepared = append(prepared, entry)
	}
	return append(prepared, variable+"="+Options(options))
}

// ShortenChildExits applies Options to this process, so every child that
// inherits its environment gets them. TestMain calls it after dispatching
// subprocess roles and before running tests. The calling process keeps its own
// exit delay, because its runtime has already read its options.
func ShortenChildExits() {
	if err := os.Setenv(variable, Options(os.Getenv(variable))); err != nil {
		panic(fmt.Errorf("set race options for test children: %w", err))
	}
}
