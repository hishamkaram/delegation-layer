package descriptorfixture

import (
	"errors"
	"os"
	"testing"

	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
)

// This fixture owns an actual open descriptor. It tests error-graph transport,
// not the production decision that a task's cleanup is unresolved.
type retainedWakeFileError struct {
	file  *os.File
	cause error
}

func (e *retainedWakeFileError) Error() string { return "retained wake test descriptor" }
func (e *retainedWakeFileError) Unwrap() error { return e.cause }

func New(t *testing.T) *retainedWakeFileError {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "retained-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := file.Close(); err != nil {
			t.Error(err)
		}
	})
	return &retainedWakeFileError{file: file, cause: errors.New("descriptor cleanup fault")}
}

func AssertGraph(t *testing.T, err error, retained *retainedWakeFileError) {
	t.Helper()
	var owner *retainedWakeFileError
	if !errors.Is(err, runfailure.ErrTaskCleanupUnresolved) || !errors.Is(err, retained.cause) || !errors.As(err, &owner) || owner != retained {
		t.Fatalf("selected cleanup graph lost its original resource owner: %v", err)
	}
	if _, err := owner.file.Stat(); err != nil {
		t.Fatalf("retained descriptor closed before its cleanup owner: %v", err)
	}
}
