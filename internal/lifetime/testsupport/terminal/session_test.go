//go:build linux || darwin

package terminal

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestTerminalReceiptCanRetryAfterFailedRename(t *testing.T) {
	path := filepath.Join(t.TempDir(), "receipt.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	state := terminalUIReceipt{ChildPID: 23, ChildExitCode: 143, SignalRequested: "term", ExactWait: true, ScopeEmpty: true}
	if err := writeTerminalUIReceipt(path, state); err == nil {
		t.Fatal("unexpected publication over directory")
	}
	if _, err := os.Lstat(path + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("failed rename stranded stage: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("previous"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeTerminalUIReceipt(path, state); err != nil {
		t.Fatal(err)
	}
	const expected = `{"child_pid":23,"child_exit_code":143,"signal_requested":"term","exact_wait":true,"scope_empty":true,"failure_cleanup":false}`
	if got, err := os.ReadFile(path); err != nil || string(got) != expected {
		t.Fatalf("terminal receipt=%q err=%v", got, err)
	}
}
