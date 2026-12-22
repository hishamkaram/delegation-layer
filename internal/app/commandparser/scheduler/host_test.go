package scheduler_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandparser"
	"github.com/hishamkaram/delegation-layer/internal/retention"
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

func TestSchedulerServeRetentionIntent(t *testing.T) {
	const operation = "upgrade-v1:0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		name          string
		flags         []string
		age           string
		duration      time.Duration
		save, disable bool
		handoff       string
	}{
		{name: "default"},
		{name: "temporary", flags: []string{"--retention-older-than", "30d"}, age: "30d", duration: 30 * 24 * time.Hour},
		{name: "save", flags: []string{"--save-retention", "--retention-older-than=30d"}, age: "30d", duration: 30 * 24 * time.Hour, save: true},
		{name: "disable", flags: []string{"--disable-retention"}, disable: true},
		{name: "handoff", flags: []string{"--scheduler-handoff=" + operation, "--retention-older-than", "12h"}, age: "12h", duration: 12 * time.Hour, handoff: operation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := commandparser.ParseArguments(append([]string{"scheduler", "serve"}, tc.flags...))
			if err != nil {
				t.Fatal(err)
			}
			if got.SchedulerRetentionOlderThan != tc.age || got.SchedulerRetentionAge != tc.duration ||
				got.SchedulerSaveRetention != tc.save || got.SchedulerDisableRetention != tc.disable || got.SchedulerHandoff != tc.handoff {
				t.Fatalf("unexpected retention intent: %+v, age %s", got.SchedulerOptions, got.SchedulerRetentionAge)
			}
		})
	}
}

func TestSchedulerRetentionRejectsAmbiguousChanges(t *testing.T) {
	const handoff = "--scheduler-handoff=upgrade-v1:0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		flags  []string
		reason string
	}{
		{[]string{"--save-retention"}, "--save-retention requires --retention-older-than"},
		{[]string{"--disable-retention", "--retention-older-than=30d"}, "--disable-retention cannot be combined"},
		{[]string{"--disable-retention", "--save-retention"}, "--disable-retention cannot be combined"},
		{[]string{handoff, "--retention-older-than=1d", "--save-retention"}, "--scheduler-handoff"},
		{[]string{"--disable-retention", handoff}, "--scheduler-handoff"},
		{[]string{"--save-retention=false", handoff}, "--scheduler-handoff"},
	} {
		_, err := commandparser.ParseArguments(append([]string{"scheduler", "serve"}, tc.flags...))
		if err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("%q: got %v, want error containing %q", tc.flags, err, tc.reason)
		}
	}
	for _, flags := range [][]string{{"--retention-older-than="}, {"--retention-older-than", ""}, {"--save-retention", "--retention-older-than=0m"}} {
		_, err := commandparser.ParseArguments(append([]string{"scheduler", "serve"}, flags...))
		if !errors.Is(err, retention.ErrInvalidAge) {
			t.Errorf("%q: got %v, want invalid age", flags, err)
		}
	}
}

func TestRetentionChangesAreServeOnly(t *testing.T) {
	for _, flags := range [][]string{{"--save-retention", "--retention-older-than=1d"}, {"--disable-retention"}} {
		for _, argv := range [][]string{
			{"scheduler", "run"},
			{"scheduler", "status"},
			{"scheduler", "stop"},
			{"scheduler", "migrate"},
			{"tasks", "prune", "--older-than=30d", "--apply"},
		} {
			_, err := commandparser.ParseArguments(append(argv, flags...))
			if err == nil || !strings.Contains(err.Error(), flags[0]) {
				t.Errorf("%q %q: expected flag rejection, got %v", argv, flags, err)
			}
		}
	}
}
