package fixturerecord

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestNativeFixtureRecordDoesNotExposePartialEncoding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "identity.json")
	partial, finish, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- Publish(path, false, func(writer io.Writer) error {
			_, err := io.WriteString(writer, `{"pid":`)
			close(partial)
			<-finish
			if err == nil {
				_, err = io.WriteString(writer, "123}\n")
			}
			return err
		})
	}()
	select {
	case <-partial:
	case err := <-done:
		t.Fatalf("publisher exited before partial encoding: %v", err)
	case <-time.After(hanglimit.Duration):
		close(finish)
		select {
		case <-done:
		case <-time.After(hanglimit.Duration):
			t.Fatal("publisher did not exit after release")
		}
		t.Fatal("publisher did not enter encoding")
	}
	_, inspectErr := os.Stat(path)
	close(finish)
	writeErr := <-done
	if !errors.Is(inspectErr, os.ErrNotExist) || writeErr != nil {
		t.Fatalf("partial publication: stat=%v write=%v", inspectErr, writeErr)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "{\"pid\":123}\n" {
		t.Fatalf("complete record=%q err=%v", data, err)
	}
	err = Publish(path, false, func(writer io.Writer) error {
		_, writeErr := io.WriteString(writer, "replacement")
		return writeErr
	})
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("create-once replacement error=%v", err)
	}
}

func TestPublicationRejectsReboundStage(t *testing.T) {
	encodeFault := errors.New("encode failed")
	for _, tc := range []struct {
		name    string
		replace bool
		parent  bool
		fault   error
	}{
		{name: "create once"},
		{name: "replace", replace: true},
		{name: "abort", fault: encodeFault},
		{name: "parent", parent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "receipts")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "identity")
			stage := path + ".tmp"
			interposed := false
			err := Publish(path, tc.replace, func(w io.Writer) error {
				if _, err := io.WriteString(w, "my record"); err != nil {
					return err
				}
				if err := substituteStage(stage, tc.parent); err != nil {
					return err
				}
				interposed = true
				return tc.fault
			})
			if !interposed {
				t.Fatalf("replacement not installed: %v", err)
			}
			if err == nil || (tc.fault != nil && !errors.Is(err, tc.fault)) {
				t.Errorf("publication error=%v, want refusal retaining any encoder failure", err)
			}
			requireUntouchedStage(t, path, tc.parent)
		})
	}
}

func substituteStage(stage string, parent bool) error {
	if parent {
		dir := filepath.Dir(stage)
		if err := os.Rename(dir, dir+"-held"); err != nil {
			return err
		}
		if err := os.Mkdir(dir, 0o700); err != nil {
			return err
		}
	} else if err := os.Rename(stage, stage+"-held"); err != nil {
		return err
	}
	return os.WriteFile(stage, []byte("other"), 0o600)
}

func requireUntouchedStage(t *testing.T, path string, parent bool) {
	t.Helper()
	if data, err := os.ReadFile(path + ".tmp"); err != nil || string(data) != "other" {
		t.Errorf("replacement stage=%q err=%v", data, err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("published a foreign stage: %v", err)
	}
	if parent {
		detached := filepath.Join(filepath.Dir(path)+"-held", filepath.Base(path))
		if _, err := os.Lstat(detached); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("published in detached directory: %v", err)
		}
	}
}

func TestPublicationReleasesOwnedFailureForRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "handshake")
	fault := errors.New("no complete handshake")
	err := Publish(path, false, func(w io.Writer) error {
		_, writeErr := io.WriteString(w, "partial")
		return errors.Join(writeErr, fault)
	})
	if !errors.Is(err, fault) {
		t.Fatalf("encoder failure: %v", err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial handshake exposed: %v", err)
	}
	if err := Publish(path, false, func(w io.Writer) error {
		_, err := io.WriteString(w, "retry")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if result, err := os.ReadFile(path); err != nil || string(result) != "retry" {
		t.Fatalf("retry=%q err=%v", result, err)
	}
}
