// Package slotfixture stages interrupted or damaged GUI journal records.
package slotfixture

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/guijournal"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/invocation"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/liveness"
)

// RefuseReplacement fails the active pointer's barrier only after its replacement is visible.
func RefuseReplacement(view invocation.Reader, prior string, fault error) func(string) error {
	return func(path string) error {
		if path == view.Path() {
			active, found, readErr := view.Active()
			if readErr != nil || !found {
				return errors.Join(guiupgrade.ErrRecord, readErr)
			}
			if active.Invocation != prior {
				return fault
			}
		}
		return guijournal.Barrier(path)
	}
}

func HoldAlive(t *testing.T, path string) {
	t.Helper()
	lease, err := liveness.Claim(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	})
}

func MutateRequest(t *testing.T, kind, path string, request guiupgrade.Request) {
	t.Helper()
	var err error
	switch kind {
	case "mode":
		err = os.Chmod(path, 0o644)
	case "symlink":
		if err = os.Remove(path); err == nil {
			err = os.Symlink(filepath.Join(t.TempDir(), "not-request"), path)
		}
	case "root pin":
		request.ExpectedRoot += "-changed"
		var data []byte
		data, err = json.Marshal(request)
		if err == nil {
			err = os.WriteFile(path, data, 0o600)
		}
	case "unknown field":
		var data []byte
		data, err = os.ReadFile(path)
		if err == nil {
			data = bytes.TrimSpace(data)
			data = append(data[:len(data)-1], []byte(",\"outside\":true}")...)
			err = os.WriteFile(path, data, 0o600)
		}
	case "locator":
	}
	if err != nil {
		t.Fatal(err)
	}
}

func StagingFault(t *testing.T, kind, path string) {
	t.Helper()
	var err error
	if kind == "partial" || kind == "mode" {
		err = os.WriteFile(path, []byte(`{"invocation":`), 0o600)
		if err == nil && kind == "mode" {
			err = os.Chmod(path, 0o644)
		}
	} else {
		target := filepath.Join(t.TempDir(), "retained")
		if err = os.WriteFile(target, []byte("retained"), 0o600); err == nil {
			if kind == "symlink" {
				err = os.Symlink(target, path)
			} else {
				err = os.Link(target, path)
			}
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

func ReconciliationCrash(t *testing.T, slot invocation.Slot, old guiupgrade.Request, operation string, afterPointer bool) guiupgrade.Request {
	t.Helper()
	next := old
	var err error
	next.Invocation, err = guijournal.RandomID()
	if err != nil {
		t.Fatal(err)
	}
	next.ExpectedOperation, next.PATHSource = operation, "prior_receipt"
	if err = slot.Stage(next); err != nil {
		t.Fatal(err)
	}
	if afterPointer {
		if err = slot.PublishActive(next); err != nil {
			t.Fatal(err)
		}
	}
	return next
}

func AssertSeed(t *testing.T, slot invocation.Slot, before guiupgrade.Request, operation string, starts int) {
	t.Helper()
	after, found, readErr := slot.Active()
	if readErr != nil || !found || after != before || starts != 1 {
		t.Fatalf("staging cleanup changed pendingA/PATH or bootstrap: starts=%d err=%v", starts, readErr)
	}
	result, found, readErr := slot.Result(after)
	if readErr != nil || !found || result.OperationID != operation || !result.Pending {
		t.Fatal("old pending result was discarded")
	}
}
