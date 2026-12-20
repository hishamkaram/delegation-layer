package commandenv

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestInheritedCommandEnvironmentCopiesCaptureAndAppendsImplicitEntries(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "work") + string(filepath.Separator)
	for _, captured := range [][]string{nil, {}, {"DELEGATE_TEST_INHERITED_MARKER=selected-marker", "PWD=/stale"}} {
		supplied := slices.Clone(captured)
		got := Inherited(captured, directory)
		want := append(slices.Clone(supplied), implicitWorkingDirectoryEntries(directory)...)
		if got == nil || !slices.Equal(got, want) {
			t.Fatalf("environment for %q = %q, want %q", captured, got, want)
		}
		if len(captured) != 0 {
			got[0] = "MUTATED=1"
			if !slices.Equal(captured, supplied) {
				t.Fatalf("result aliased the captured environment: %q", captured)
			}
		}
	}
}
