package scheduler_test

import (
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
)

func TestSchedulerHostArguments(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state with spaces")
	for _, action := range []string{"serve", "status", "stop"} {
		for _, argv := range [][]string{
			{"--root", root, "scheduler", action, "--json"},
			{"scheduler", "--root", root, "--json", action},
			{"scheduler", action, "--root=" + root, "--json"},
		} {
			got, err := commandparser.ParseArguments(argv)
			if err != nil {
				t.Fatalf("ParseArguments(%q): %v", argv, err)
			}
			if got.Command != "scheduler" || got.SchedulerAction != action || got.Root != root || !got.JSON {
				t.Fatalf("ParseArguments(%q) changed request: %+v", argv, got)
			}
		}
	}
}

func TestSchedulerResidentFlagsRequireExactPair(t *testing.T) {
	for _, argv := range [][]string{
		{"scheduler", "run", "--scheduler-host-read-fd=3"},
		{"scheduler", "run", "--scheduler-host-read-fd=0", "--scheduler-host-write-fd=0"},
		{"scheduler", "run", "--scheduler-host-read-fd=4", "--scheduler-host-write-fd=3"},
		{"scheduler", "serve", "--scheduler-host-read-fd=3", "--scheduler-host-write-fd=4"},
	} {
		if _, err := commandparser.ParseArguments(argv); err == nil {
			t.Fatalf("invalid resident request accepted: %q", argv)
		}
	}
	got, err := commandparser.ParseArguments([]string{"scheduler", "run", "--scheduler-host-read-fd=3", "--scheduler-host-write-fd=4"})
	if err != nil || !got.SchedulerResident || got.SchedulerHostReadFD != 3 || got.SchedulerHostWriteFD != 4 {
		t.Fatalf("private child argv changed: %+v, %v", got, err)
	}
}

func TestHandoffOperationIsServeOnly(t *testing.T) {
	flag := "--scheduler-handoff=upgrade-v1:0123456789abcdef0123456789abcdef"
	got, err := commandparser.ParseArguments([]string{"scheduler", "serve", flag})
	if err != nil || got.SchedulerHandoff != "upgrade-v1:0123456789abcdef0123456789abcdef" {
		t.Fatalf("missing handoff operation %q: %v", got.SchedulerHandoff, err)
	}
	for _, flags := range [][]string{{flag, flag}, {"--scheduler-handoff="}} {
		if _, parseErr := commandparser.ParseArguments(append([]string{"scheduler", "serve"}, flags...)); parseErr == nil {
			t.Fatal("empty or duplicate handoff accepted")
		}
	}
	for _, action := range []string{"status", "stop", "run", "migrate"} {
		if _, err := commandparser.ParseArguments([]string{"scheduler", action, flag}); err == nil {
			t.Fatalf("unexpected handoff on %s", action)
		}
	}
}
