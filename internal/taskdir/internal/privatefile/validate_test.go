package privatefile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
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
