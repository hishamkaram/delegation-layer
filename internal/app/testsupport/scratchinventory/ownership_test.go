package scratchinventory

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBaselineInvocationScratchKeepsExactOwners(t *testing.T) {
	parent := t.TempDir()
	for _, name := range []string{"delegate-turn-baseline-1", "delegate-turn-baseline-2", "delegation-layer-verified-1", "delegation-layer-verified-2", "unexpected"} {
		if err := os.Mkdir(filepath.Join(parent, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	observed := Read(parent)
	if observed.err != nil {
		t.Fatal(observed.err)
	}
	baseline := observed.entries["delegate-turn-baseline-1"]
	verifier := observed.entries["delegation-layer-verified-1"]
	before := Inventory{entries: map[string]os.FileInfo{"delegation-layer-verified-1": verifier}}
	valid := Inventory{entries: map[string]os.FileInfo{"delegation-layer-verified-1": verifier, "delegate-turn-baseline-1": baseline}}
	if name, err := invocation(before, valid); err != nil || name != "delegate-turn-baseline-1" {
		t.Fatalf("valid preflight owners: baseline=%q err=%v", name, err)
	}
	cases := map[string]Inventory{
		"missing baseline": before,
		"second baseline": {entries: map[string]os.FileInfo{
			"delegation-layer-verified-1": verifier, "delegate-turn-baseline-1": baseline, "delegate-turn-baseline-2": observed.entries["delegate-turn-baseline-2"],
		}},
		"unexpected sibling": {entries: map[string]os.FileInfo{
			"delegation-layer-verified-1": verifier, "unexpected": observed.entries["unexpected"],
		}},
		"replaced verifier": {entries: map[string]os.FileInfo{
			"delegation-layer-verified-1": observed.entries["delegation-layer-verified-2"], "delegate-turn-baseline-1": baseline,
		}},
		"missing verifier": {entries: map[string]os.FileInfo{"delegate-turn-baseline-1": baseline}},
	}
	for name, during := range cases {
		t.Run(name, func(t *testing.T) {
			if directory, err := invocation(before, during); err == nil {
				t.Fatalf("accepted invalid scratch ownership: baseline=%q", directory)
			}
		})
	}
}
