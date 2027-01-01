package privatefile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func TestValidatePrivateFileKeepsItsMessages(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(dir, "private")
	if err := os.Mkdir(private, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(private, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path      string
		mode      os.FileMode
		directory bool
		message   string
	}{
		{path: file, mode: 0o600},
		{path: file, mode: 0o644, message: "unsafe owner or mode on " + file},
		{path: private, mode: 0o600, message: "unexpected file type on " + private},
	}
	for _, tc := range cases {
		if err := os.Chmod(tc.path, tc.mode); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		err = Validate(f, tc.directory)
		if closeErr := f.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		switch {
		case tc.message == "" && err != nil:
			t.Errorf("%s: %v", tc.path, err)
		case tc.message != "" && (!errors.Is(err, task.ErrEvidenceFault) || !strings.HasSuffix(err.Error(), tc.message)):
			t.Errorf("%s err=%v, want evidence fault %q", tc.path, err, tc.message)
		}
	}
	if err := os.Chmod(private, 0o700); err != nil {
		t.Fatal(err)
	}
}

// The refusal names the directory that is unsafe, not the one the caller
// wanted, and stays whole only without a second refusal.
func TestUnsafeOnlyNamesTheUnsafeDirectory(t *testing.T) {
	root := t.TempDir()
	wanted := filepath.Join(root, "task", "lifetime")
	if err := errors.Join(os.MkdirAll(wanted, 0o700), os.Chmod(root, 0o700), os.Chmod(filepath.Dir(wanted), 0o755)); err != nil {
		t.Fatal(err)
	}
	current, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Descend(current, "task/lifetime", wanted)
	if unsafe, whole := UnsafeOnly(err); !whole || unsafe.Name() != "task" || !unsafe.Directory {
		t.Fatalf("whole %t: %v", whole, err)
	}
	if unsafe, whole := UnsafeOnly(prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("reading: %w", err))); !whole || unsafe.Name() != "task" {
		t.Errorf("a reader that adds the class again hides %v", unsafe)
	}
	classed := prooferr.Classify(task.ErrInvariantFault, prooferr.Classify(task.ErrEvidenceFault, err))
	if unsafe, whole := UnsafeOnly(classed); !whole || unsafe.Name() != "task" {
		t.Errorf("two readers that each add a class hide %v", unsafe)
	}
	for _, fault := range []error{os.ErrClosed, task.ErrInvariantFault, fmt.Errorf("%w: other detail", task.ErrEvidenceFault)} {
		if unsafe, whole := UnsafeOnly(errors.Join(err, fault)); whole {
			t.Errorf("%v hides %v", unsafe, fault)
		}
	}
}
