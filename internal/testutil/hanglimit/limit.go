// Package hanglimit owns the one wait limit that tests use to detect stuck work.
package hanglimit

import "time"

// Duration only detects work that never finishes; no test measures it. A slow
// host needs more than a few seconds: one command's captured output took up to
// 8 seconds to parse under the race detector on an overloaded one. A test whose
// subject is an expiry reaches the blocked state first and then uses its own
// limit.
const Duration = time.Minute

// Budgets yields growing limits, all below Duration, for an operation that
// always lasts until its deadline. A slow host can use up a short one before the
// operation reaches the state under test, so callers try the next budget and
// fail only after the last.
func Budgets(yield func(time.Duration) bool) {
	for budget := time.Second; budget < Duration; budget *= 2 {
		if !yield(budget) {
			return
		}
	}
}
