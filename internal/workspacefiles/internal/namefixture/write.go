package namefixture

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"unicode/utf8"
)

// Write prefers real byte names on every filesystem that accepts them. Only an
// observed EILSEQ refusal selects the explicit, normalization-stable UTF-8 name.
func Write(t *testing.T, directory, byteName, unicodeName string, data []byte, onUnsupported func(string)) string {
	t.Helper()
	bytePath, unicodePath := filepath.Join(directory, byteName), filepath.Join(directory, unicodeName)
	if utf8.ValidString(bytePath) || !utf8.ValidString(unicodePath) {
		t.Fatal("filename fixture lost its byte/Unicode distinction")
	}
	created, err := deviceFixtureCreatedPath(bytePath, unicodePath, os.WriteFile(bytePath, data, 0o600))
	if err != nil {
		t.Fatal(err)
	}
	if created == bytePath {
		t.Log("filesystem accepted the real non-UTF-8 filename")
		return created
	}
	t.Log("filesystem refused the non-UTF-8 filename with EILSEQ; exercising exact Unicode projection")
	onUnsupported(bytePath)
	if err = os.WriteFile(unicodePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return created
}

func deviceFixtureCreatedPath(bytePath, unicodePath string, createErr error) (string, error) {
	if createErr == nil {
		return bytePath, nil
	}
	// os.WriteFile's PathError may wrap EILSEQ. Joined or unrelated faults do
	// not establish this capability partition and must remain fatal to setup.
	cause := createErr
	for errors.Unwrap(cause) != nil {
		cause = errors.Unwrap(cause)
	}
	var joined interface{ Unwrap() []error }
	if errors.As(cause, &joined) {
		return "", createErr
	}
	var errno syscall.Errno
	if errors.As(cause, &errno) && errors.Is(errno, syscall.EILSEQ) {
		return unicodePath, nil
	}
	return "", createErr
}
