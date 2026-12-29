package controlenv

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestDefaultEnvironmentKeepsControlValuesAndDropsAmbientState(t *testing.T) {
	control := map[string]string{
		"HOME":                    filepath.Join(t.TempDir(), "home"),
		"PATH":                    "/usr/bin:/bin",
		"USER":                    "fixture-user",
		"LOGNAME":                 "fixture-login",
		"SHELL":                   "/bin/sh",
		"LANG":                    "C",
		"LC_ALL":                  "C.UTF-8",
		"LC_CTYPE":                "C.UTF-8",
		"TZ":                      "UTC",
		"TMPDIR":                  "/tmp",
		"TMP":                     "/tmp",
		"TEMP":                    "/tmp",
		"__CF_USER_TEXT_ENCODING": "0x0:0:0",
	}
	if runtime.GOOS == "linux" {
		control["XDG_DATA_HOME"] = filepath.Join(t.TempDir(), "data")
		control["XDG_CONFIG_HOME"] = filepath.Join(t.TempDir(), "config")
		control["XDG_RUNTIME_DIR"] = filepath.Join(t.TempDir(), "runtime")
	}
	for key, value := range control {
		t.Setenv(key, value)
	}
	const secret = "pueue-client-secret-sentinel"
	t.Setenv("DLP_PUEUE_SECRET_SENTINEL", secret)

	entries := ForCommand(nil)
	if entries == nil {
		t.Fatal("nil options environment was left as an ambient-inheritance request")
	}
	values := make(map[string]string, len(entries))
	for _, entry := range entries {
		key, value, ok := strings.Cut(entry, "=")
		if !ok || !defaultEnvironmentKey(key) {
			t.Fatalf("default environment contains an unapproved entry: %q", entry)
		}
		values[key] = value
	}
	for key, want := range control {
		if got, ok := values[key]; !ok || got != want {
			t.Fatalf("default environment lost control variable %s: got=%q present=%t want=%q", key, got, ok, want)
		}
	}
	if _, present := values["DLP_PUEUE_SECRET_SENTINEL"]; present || strings.Contains(strings.Join(entries, "\x00"), secret) {
		t.Fatal("default environment exposed an unrelated ambient sentinel")
	}
}

func TestEnvironmentForCommandPreservesExplicitValuesAndEmpty(t *testing.T) {
	explicit := []string{"DLP_PUEUE_SECRET_SENTINEL=caller-controlled", "PATH=/explicit"}
	if got := ForCommand(explicit); !slices.Equal(got, explicit) {
		t.Fatalf("explicit environment was rewritten: got=%q want=%q", got, explicit)
	}
	got := ForCommand([]string{})
	if got == nil || len(got) != 0 {
		t.Fatalf("explicit empty environment changed meaning: %#v", got)
	}
	if got := ForCommand(nil); got == nil {
		t.Fatal("nil environment did not resolve to a bounded child environment")
	}
}

func TestDefaultEnvironmentFromUsesSelectedSnapshot(t *testing.T) {
	t.Setenv("LANG", "issue91-caller")
	selected := []string{"LANG=issue91-selected", "DELEGATE_UNRELATED_TEST_VALUE=drop"}
	filtered := From(selected)
	if !slices.Equal(filtered, []string{"LANG=issue91-selected"}) {
		t.Fatal("control filtering did not select only the supplied control value")
	}
	filtered[0] = "LANG=changed"
	if selected[0] != "LANG=issue91-selected" || os.Getenv("LANG") != "issue91-caller" {
		t.Fatal("control filtering changed its input or the caller")
	}
	for _, empty := range [][]string{nil, {}} {
		if result := From(empty); result == nil || len(result) != 0 {
			t.Fatal("empty control input inherited caller values")
		}
	}
}

func TestRaceOptionsPassOnlyInRaceBuilds(t *testing.T) {
	selected := []string{"GORACE=exitcode=73", "LANG=C"}
	want := []string{"LANG=C"}
	if raceOptionsPass {
		want = selected
	}
	if got := From(selected); !slices.Equal(got, want) {
		t.Fatalf("control environment = %q, want %q", got, want)
	}
	t.Setenv("GORACE", "exitcode=73")
	if got := From([]string{"LANG=C"}); !slices.Equal(got, []string{"LANG=C"}) {
		t.Fatalf("supplied snapshot gained ambient race options: %q", got)
	}
}
