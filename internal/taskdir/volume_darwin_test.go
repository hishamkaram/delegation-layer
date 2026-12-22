package taskdir

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/volumeorigin"
)

func observedDirectory(t *testing.T, s *Store) volumeorigin.Observation {
	t.Helper()
	pin, err := s.PinRootContext(t.Context())
	testassert.Must(t, err)
	dir, err := os.Open(s.Root)
	testassert.Must(t, err)
	o, supported, err := volumeorigin.Observe(dir, volumeorigin.Directory{RootID: s.RootID, Path: s.Root, Device: pin.Device(), Inode: pin.Inode()})
	testassert.Must(t, errors.Join(err, dir.Close()))
	if !supported {
		t.Skip("requires macOS startup Data volume")
	}
	return o
}

func TestRebootRootToken(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	past := observedDirectory(t, s)
	past.Boot = "darwin:boot-session:127f7e84-7ed3-40a3-bfac-812897e10c7d"
	past.Device++
	rec, err := past.Seal()
	testassert.Must(t, err)
	data, err := controlrecord.MarshalCanonical(rec)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(s.Root, "upgrade-origin.json"), data, 0o600))
	origin := taskrootbinding.RootContextCoordinates{Device: past.Device, Inode: past.Inode}
	expected, err := taskrootbinding.ConnectorRootToken(s.RootID, origin)
	testassert.Must(t, err)
	token, err := s.RootTokenContext(t.Context())
	testassert.Must(t, err)
	if token != expected {
		t.Fatal("same Data volume lost its saved root token on a different boot")
	}
	pin, err := s.PinRootContext(t.Context())
	testassert.Must(t, err)
	if pin.Device() == past.Device || pin.UpgradeDevice() != past.Device {
		t.Fatal("live and persisted devices were conflated")
	}
	reader := storefixture.ReadOnly(t, s.Root, OpenReadOnlyStoreContext)
	observation, err := reader.InspectConnectorContext(t.Context(), "")
	testassert.Must(t, err)
	if _, err = reader.PrepareRootContextReconciliation(t.Context(), expected, origin); !errors.Is(err, ErrRootContextNotRequired) {
		t.Fatalf("unnecessary physical repair: %v", err)
	}
	if observation.RootToken != expected {
		t.Fatal("passive inspection disagrees with active owner")
	}
}

// A historical profile (A), an intervening supervisor upgrade (B) and
// confirmation after a second restart (C) have three distinct devices.
func TestRebootKeepsExplicitBindingSeparateFromDrain(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	ctx := t.Context()
	past := observedDirectory(t, s)
	past.Device++
	past.Boot = "darwin:boot-session:127f7e84-7ed3-40a3-bfac-812897e10c7d"
	seal, err := past.Seal()
	testassert.Must(t, err)
	data, err := controlrecord.MarshalCanonical(seal)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(s.Root, volumeOriginName), data, 0o600))
	origin, token := rootContextOrigin(t, s)
	prepared, err := rootContextReader(t, s).PrepareRootContextReconciliation(ctx, token, origin)
	testassert.Must(t, err)
	_, err = s.ConfirmRootContextReconciliation(ctx, token, origin, prepared.Challenge, true, rootContextGate(t, s))
	testassert.Must(t, err)
	pin, err := s.PinRootContext(ctx)
	testassert.Must(t, err)
	actual, err := s.RootTokenContext(ctx)
	testassert.Must(t, err)
	if actual != token || pin.UpgradeDevice() != past.Device || pin.Device() != prepared.Accepted.Device || pin.Device() == past.Device {
		t.Fatal("explicit identity changed the drain or live device")
	}
	record, err := readStoreRootRecord(ctx, s)
	testassert.Must(t, err)
	record.ContextBinding.Accepted.Device = past.Device
	data, err = controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	testassert.Must(t, os.WriteFile(filepath.Join(s.Root, "root.json"), data, 0o600))
	if got, readErr := s.RootTokenContext(ctx); got != "" || !errors.Is(readErr, taskfault.ErrIdentityMismatch) {
		t.Fatalf("witness bypassed explicit binding: %v", readErr)
	}
}

func TestRootRejectsConflictingVolumeProof(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*volumeorigin.Observation)
	}{
		{"same boot device", func(o *volumeorigin.Observation) { o.Device++ }},
		{"machine", func(o *volumeorigin.Observation) { o.Machine[0] ^= 1 }},
		{"volume", func(o *volumeorigin.Observation) { o.Volume[0] ^= 1 }},
		{"birth", func(o *volumeorigin.Observation) { o.BirthSeconds-- }},
		{"inode", func(o *volumeorigin.Observation) { o.Inode++ }},
		{"path", func(o *volumeorigin.Observation) { o.Path += ".old" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			o := observedDirectory(t, s)
			tc.change(&o)
			rec, err := o.Seal()
			testassert.Must(t, err)
			data, err := controlrecord.MarshalCanonical(rec)
			testassert.Must(t, err)
			testassert.Must(t, os.WriteFile(filepath.Join(s.Root, "upgrade-origin.json"), data, 0o600))
			if token, readErr := s.RootTokenContext(t.Context()); token != "" || !errors.Is(readErr, taskfault.ErrIdentityMismatch) {
				t.Fatalf("conflicting physical proof returned token=%v error=%v", token != "", readErr)
			}
		})
	}
}

func TestUpgradeOriginEnrollment(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	observedDirectory(t, s)
	ctx := t.Context()
	token, err := s.RootTokenContext(ctx)
	testassert.Must(t, err)
	path := filepath.Join(s.Root, "upgrade-origin.json")
	if err = s.PreserveUpgradeOriginContext(ctx, "wrong"); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("wrong preimage: %v", err)
	}
	if _, err = os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected publication: %v", err)
	}
	testassert.Must(t, s.PreserveUpgradeOriginContext(ctx, token))
	before, err := os.Stat(path)
	testassert.Must(t, err)
	testassert.Must(t, s.PreserveUpgradeOriginContext(ctx, token))
	after, err := os.Stat(path)
	testassert.Must(t, err)
	if !os.SameFile(before, after) {
		t.Fatal("receipt was replaced")
	}
	reader := storefixture.ReadOnly(t, s.Root, OpenReadOnlyStoreContext)
	actual, err := reader.InspectConnectorContext(ctx, "")
	testassert.Must(t, err)
	if token != actual.RootToken {
		t.Fatal("changed token at enrollment")
	}
	testassert.Must(t, os.WriteFile(path, []byte("{"), 0o600))
	if err = s.PreserveUpgradeOriginContext(ctx, token); err == nil {
		t.Fatal("re-enrolled over damaged proof")
	}
	if result, readErr := reader.InspectConnectorContext(ctx, ""); readErr == nil || result.RootToken != "" {
		t.Fatal("accepted a damaged proof")
	}
}

// Inject a competing publisher at the actual link boundary, after the
// original read found nothing. A nil winner represents a failed write.
type originFault struct {
	faultfixture.BaseFaultInjector
	winner  []byte
	barrier bool
	linked  bool
	fault   error
}

func (f *originFault) OnLink(_, dest string) error {
	if filepath.Base(dest) != volumeOriginName {
		return nil
	}
	f.linked = true
	if f.barrier {
		return nil
	}
	if f.winner == nil {
		return f.fault
	}
	return os.WriteFile(dest, f.winner, 0o600)
}

func (f *originFault) OnPostLinkDirBarrier(dest string) error {
	if f.barrier && filepath.Base(dest) == volumeOriginName {
		return f.fault
	}
	return nil
}

func TestUpgradeOriginPublication(t *testing.T) {
	for _, result := range []string{"absent", "matching", "conflicting", "unreadable", "barrier"} {
		t.Run(result, func(t *testing.T) {
			checkOriginPublication(t, result)
		})
	}
}

func publicationFault(t *testing.T, result string, now volumeorigin.Observation) *originFault {
	t.Helper()
	f := &originFault{fault: errors.New("interrupted publication")}
	switch result {
	case "matching", "conflicting":
		if result == "conflicting" {
			now.BirthSeconds--
		}
		seal, e := now.Seal()
		testassert.Must(t, e)
		f.winner, e = controlrecord.MarshalCanonical(seal)
		testassert.Must(t, e)
	case "unreadable":
		f.winner = []byte("{")
	case "barrier":
		f.barrier = true
	}

	return f
}

func verifyOriginBarrier(t *testing.T, s *Store, path, token string) {
	t.Helper()
	ctx := t.Context()
	before, e := os.Stat(path)
	testassert.Must(t, e)
	s.SetFaultInjector(&prooffixture.OneShot{})
	err := s.PreserveUpgradeOriginContext(ctx, token)
	s.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("accepted before successful barrier: %v", err)
	}
	testassert.Must(t, s.PreserveUpgradeOriginContext(ctx, token))
	after, e := os.Stat(path)
	testassert.Must(t, e)
	if !os.SameFile(before, after) {
		t.Fatal("replaced visible winner")
	}
}

func checkOriginPublication(t *testing.T, result string) {
	t.Helper()
	s := storefixture.Open(t, InitStore)
	now := observedDirectory(t, s)
	ctx := t.Context()
	token, err := s.RootTokenContext(ctx)
	testassert.Must(t, err)

	f := publicationFault(t, result, now)
	path := filepath.Join(s.Root, volumeOriginName)
	s.SetFaultInjector(f)
	err = s.PreserveUpgradeOriginContext(ctx, token)
	s.SetFaultInjector(nil)
	f.verifyWinner(t, path)
	switch result {
	case "absent":
		if !errors.Is(err, f.fault) {
			t.Fatalf("missing write error: %v", err)
		}
		if _, e := os.Stat(path); !os.IsNotExist(e) {
			t.Fatalf("failed write published: %v", e)
		}
	case "matching":
		testassert.Must(t, err)
	case "conflicting":
		if !prooferr.DecisionIs(err, task.ErrInvariantFault) {
			t.Fatalf("conflicting winner: %v", err)
		}
		return
	case "unreadable":
		if !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("unreadable winner: %v", err)
		}
		return
	case "barrier":
		if !errors.Is(err, prooferr.ErrUncertainDurability) {
			t.Fatalf("barrier failure: %v", err)
		}
		verifyOriginBarrier(t, s, path, token)
	}
	testassert.Must(t, s.PreserveUpgradeOriginContext(ctx, token))
	actual, e := s.RootTokenContext(ctx)
	if e != nil || actual != token {
		t.Fatalf("lost verified root: %v", e)
	}
}

func (f *originFault) verifyWinner(t *testing.T, path string) {
	t.Helper()
	if !f.linked {
		t.Fatal("did not reach publication")
	}
	if f.winner != nil {
		saved, e := os.ReadFile(path)
		testassert.Must(t, e)
		if !bytes.Equal(f.winner, saved) {
			t.Fatal("winner overwritten")
		}
	}
}
