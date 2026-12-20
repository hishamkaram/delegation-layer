package cohesion

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func TestOwnershipDecisionTracksOneCurrentSource(t *testing.T) {
	const name = "lease/migration_test.go"
	data := []byte("package lease\n\nvar recoveryCases = [...]int{\n" + strings.Repeat("  1,\n", 1000) + "}\n")
	d := decision{Path: name, SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Owner: "lease", Invariant: "Interrupted settlement cannot republish", Consumers: "recovery matrix", Constraint: "One transaction fixture owns the lease throughout recovery"}
	changed := slices.Clone(data)
	changed[len(changed)-5] = '2'
	invalid := d
	invalid.Constraint = " "
	for _, tc := range []struct {
		label, path string
		content     []byte
		records     []decision
		want        string
	}{
		{"current", name, data, []decision{d}, ""},
		{"changed", name, changed, []decision{d}, "review ownership"},
		{"renamed", "lease/recovery_test.go", data, []decision{d}, "review ownership"},
		{"removed", "", nil, []decision{d}, "stale"},
		{"shrank", name, []byte("package lease\n"), []decision{d}, "stale"},
		{"duplicate", name, data, []decision{d, d}, "duplicate"},
		{"empty constraint", name, data, []decision{invalid}, "incomplete"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			records, err := json.Marshal(tc.records)
			if err != nil {
				t.Fatal(err)
			}
			tree := fstest.MapFS{policy: {Data: records}}
			names := []string{policy}
			if tc.path != "" {
				tree[tc.path] = &fstest.MapFile{Data: tc.content}
				names = append(names, tc.path)
			}
			err = Check(tree, names)
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("ownership error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestMaintainedProgramsNeedDecisionsAcrossBuildVariants(t *testing.T) {
	for _, name := range []string{"task/guard_darwin_arm64.go", "worker_linux_test.go", "fixtures/test_capture.py", "scripts/run.sh", "cli.mjs", "Makefile", ".github/workflows/job.yml", "bin/entry"} {
		t.Run(name, func(t *testing.T) {
			data := []byte("#!/bin/sh\n" + strings.Repeat("run\n", 2480))
			tree := fstest.MapFS{name: {Data: data}}
			err := Check(tree, []string{name})
			if err == nil || !strings.Contains(err.Error(), name) {
				t.Fatalf("missed outlier %s: %v", name, err)
			}
		})
	}
}

func TestInvalidPolicyCannotAuthorizeFiles(t *testing.T) {
	for _, data := range []string{"null", "[] []", "[{\"unknown\":true}]", "{"} {
		if Check(fstest.MapFS{policy: {Data: []byte(data)}}, []string{policy}) == nil {
			t.Errorf("accepted %q", data)
		}
	}
	if err := Check(fstest.MapFS{}, []string{"source.py"}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("lost read failure: %v", err)
	}
}
