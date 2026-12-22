package activation_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

func TestGrantAndRestoreCannotBothWin(t *testing.T) {
	for _, decision := range []activation.Phase{activation.Granted, activation.Restoring} {
		t.Run(string(decision), func(t *testing.T) {
			exerciseDecision(t, decision)
		})
	}
}

func exerciseDecision(t *testing.T, decision activation.Phase) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	id := "upgrade-v1:" + strings.Repeat("3", 32)
	root := filepath.Join(home, "root")
	err := activation.WithLease(t.Context(), func(l *activation.Lease) error {
		s := l.Snapshot()
		s.Change = &activation.Change{Phase: activation.Preparing, Operation: id, Installation: activation.Installation{Channel: "shell", Bin: filepath.Join(home, "bin")}, Roots: []string{root, root + "2"}, Target: filepath.Join(home, "release"), Plan: json.RawMessage("{}")}
		if err := l.Save(s); err != nil {
			return err
		}
		competing := activation.WithLease(t.Context(), func(*activation.Lease) error { return errors.New("second owner acquired lease") })
		if !errors.Is(competing, activation.ErrConflict) {
			t.Errorf("overlap: %v", competing)
		}
		s.Change.Phase = decision
		if err := l.Save(s); err != nil {
			return err
		}
		s.Change.Phase = activation.Granted
		if decision == activation.Granted {
			s.Change.Phase = activation.Restoring
		}
		if err := l.Save(s); !errors.Is(err, activation.ErrConflict) {
			t.Errorf("reversal: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	assertAuthorized(t, id, root, decision)
}

func assertAuthorized(t *testing.T, id, root string, decision activation.Phase) {
	state, err := activation.Read()
	if err != nil {
		t.Fatal(err)
	}
	if state.ForRoot(root+"3") != nil {
		t.Fatal("independent root was paused")
	}
	for _, participant := range []string{root, root + "2"} {
		c := state.ForRoot(participant)
		if !c.Paused() {
			t.Fatal("decided upgrade lost service gate")
		}
		for _, action := range []infraupgrade.UpgradeAction{infraupgrade.UpgradeBegin, infraupgrade.UpgradeAbandon, infraupgrade.UpgradeComplete} {
			allowed := action == infraupgrade.UpgradeAbandon && decision == activation.Restoring || action == infraupgrade.UpgradeComplete && decision == activation.Granted
			err = c.Authorize(infraupgrade.UpgradeRequest{Action: action, OperationID: infraupgrade.UpgradeOperationID(id)})
			if (err == nil) != allowed {
				t.Errorf("action %s: %v", action, err)
			}
		}
	}
}

func TestUnreadableDecisionNeverMeansIdle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	d, err := activation.Directory()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(d, "activation.json"), []byte(`{"schema":1,"schema":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = activation.Pending(home); !errors.Is(err, activation.ErrInvalid) {
		t.Fatalf("damaged record: %v", err)
	}
}
