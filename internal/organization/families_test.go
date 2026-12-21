package organization_test

import (
	"reflect"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/hishamkaram/delegation-layer/internal/organization"
)

func TestPackageFamilies(t *testing.T) {
	for _, pair := range [][]string{
		{"x_access.go", "x_read.go"},
		{"parallel_store_test.go", "parallel_test.go"},
		{"x.go", "x_read.go", "x_test.go"},
		{"x_darwin_test.go", "x_read_linux.go"},
		{"test_x.py", "x_write.py"},
		{"x_access_darwin_test.go", "x_read_linux_arm64.go"},
		{"testdata/x-access.json", "testdata/x_read_test.go"},
		{"xAccess.mjs", "xRead.test.mjs"},
		{"XMLAccess.go", "XMLRead_test.go"},
		{"IOAccess.go", "io_read.py"},
		{"test_x_access.py", "x_read.py"},
		{"_capture_read.py", "_capture_write.py"},
		{"_capture_read.py", "test__capture_write.py"},
		{"_capture_read.mjs", "captureWrite.mjs"},
		{"x-access.sh", "x_read.md"},
		{".github/x-access.yml", ".github/x-read.toml"},
		{"x_other.go", "x_read.go"},
	} {
		tree := fstest.MapFS{"x_other.go": &fstest.MapFile{Data: []byte("package x\n")}}
		got := families(t, tree, pair)
		if !reflect.DeepEqual(got, [][]string{pair}) {
			t.Fatalf("family %q reported as %q", pair, got)
		}
	}
}

func TestCohesionAndNativeVariants(t *testing.T) {
	paths := []string{
		"x/Reader.go", "x/Runner.go", "x/access.go", "x/read.go", "x/read_test.go", "x/read_linux.go", "x/read_darwin_arm64_test.go",
		"y/read.go", "x/reader.py", "x/test_reader.py", "x/test_access.py", "x/view.mjs", "x/view.test.mjs",
		"worker/input_frame.go", "worker/input_frame_linux_test.go", "reader/input_limit.go", "x/entrypoint.sh", "x/entry.css",
		"private/_capture.py", "private/test__capture.py", "private/__init__.py", "private/__main__.py",
	}
	if got := families(t, nil, paths); len(got) > 0 {
		t.Fatalf("valid owner or native pairing rejected: %q", got)
	}
}

func families(t *testing.T, tree fstest.MapFS, paths []string) [][]string {
	t.Helper()
	found, err := organization.Families(tree, paths)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestNativeFilesDoNotHideNewSiblings(t *testing.T) {
	const dir = "internal/app/testdata/scheduler-v1/state/"
	const task = dir + "tasks/cccccccccccccccccccccccccccccccc/"
	for _, tc := range []struct {
		pair  []string
		extra string
	}{
		{[]string{"go.mod", "go.sum", ".go-version"}, "go-check.sh"},
		{[]string{"tools/package.json", "tools/package-lock.json"}, "tools/package-config.js"},
		{[]string{dir + "root.json", task + "task.json", task + "provider.start", task + "provider.exit", task + "provider.started.json"}, task + "provider.extra.json"},
		{[]string{dir + "root.json", task + "task.json", task + "lifetime/worker.json", task + "lifetime/worker-wait.json"}, task + "lifetime/worker-cache.json"},
	} {
		if got := families(t, nil, tc.pair); len(got) != 0 {
			t.Errorf("contract records split: %q", got)
		}
		extended := append(slices.Clone(tc.pair), tc.extra)
		if got := families(t, nil, extended); len(got) != 1 || !slices.Contains(got[0], tc.extra) {
			t.Errorf("new sibling %q escaped: %q", tc.extra, got)
		}
	}
}

func TestPlatformSelectionMustBeProven(t *testing.T) {
	for _, tc := range []struct {
		base, variant, expr string
		reject              bool
	}{
		{"lock_linux.go", "lock_other.go", "!linux", false},
		{"lock_linux_test.go", "lock_other_test.go", "!linux", false},
		{"lock_darwin_arm64_test.go", "lock_other_arm64_test.go", "!darwin", false},
		{"lock_darwin_arm64_test.go", "lock_other_amd64_test.go", "!darwin", true},
		{"lock_linux.go", "lock_other_test.go", "!linux", true},
		{"lock_linux.go", "lock_other.go", "!darwin", true},
		{"lock_linux.go", "lock_other.go", "!linux && !darwin", true},
		{"lock_darwin.go", "lock_other.go", "!darwin", false},
		{"lock_darwin.go", "lock_other.go", "", true},
		{"lock.go", "lock_unix.go", "unix", false},
		{"lock.go", "lock_unix.go", "custom", true},
	} {
		source := "package lock\n"
		if tc.expr != "" {
			source = "//go:build " + tc.expr + "\n\n" + source
		}
		tree := fstest.MapFS{tc.variant: &fstest.MapFile{Data: []byte(source)}}
		got := families(t, tree, []string{tc.base, tc.variant})
		if (len(got) != 0) != tc.reject {
			t.Errorf("%s %s %q: got %q", tc.base, tc.variant, tc.expr, got)
		}
	}
}
