package claimrecord_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type inspectionGuardClaim struct {
	name    string
	claim   func(context.Context, time.Time) (bool, error)
	already error
}

func inspectionGuardClaims(op *opjournal.Operation) []inspectionGuardClaim {
	return []inspectionGuardClaim{
		{name: recordname.Submission, already: task.ErrAlreadySubmitted, claim: func(ctx context.Context, now time.Time) (bool, error) {
			permit, err := op.ClaimSubmissionContext(ctx, now)
			return permit != nil, err
		}},
		{name: recordname.Start, already: task.ErrAlreadyStarted, claim: func(ctx context.Context, now time.Time) (bool, error) {
			permit, err := op.ClaimStartContext(ctx, now)
			return permit != nil, err
		}},
	}
}

func TestInspectionClaimReadPreservesPermissionFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the superuser can read a mode-000 file")
	}
	store, op := opfixture.Open(t, opjournal.OpenOperation, "")
	now := time.Unix(101, 0)
	for _, claim := range inspectionGuardClaims(op) {
		t.Run(claim.name, func(t *testing.T) {
			permit, err := claim.claim(t.Context(), now)
			if err != nil || !permit {
				t.Fatalf("initial claim = %t, %v", permit, err)
			}
			path := filepath.Join(filepath.Join(store.Root, "inspections", op.Request().IdentityID()), claim.name)
			opfixture.Must(t, os.Chmod(path, 0))
			t.Cleanup(func() { opfixture.Must(t, os.Chmod(path, 0o600)) })
			fault := &submissionProofFault{failing: true}
			store.SetFaultInjector(fault)
			t.Cleanup(func() { store.SetFaultInjector(nil) })
			permit, err = claim.claim(t.Context(), now)
			requireClaimReadDenied(t, claim.name, permit, err)
			if claim.name == recordname.Submission {
				claimed, readErr := op.SubmissionClaimedContext(t.Context())
				requireClaimReadDenied(t, claim.name, claimed, readErr)
			}
			if fault.proofs != 0 {
				t.Errorf("denied opens caused %d proofs", fault.proofs)
			}
			fault.failing = false
			opfixture.Must(t, os.Chmod(path, 0o600))
			permit, err = claim.claim(t.Context(), now)
			if permit || !prooferr.DecisionIs(err, claim.already) || fault.proofs != 1 {
				t.Fatalf("restored claim = %t, %v after %d proofs, want the existing guard", permit, err, fault.proofs)
			}
		})
	}
}

func requireClaimReadDenied(t *testing.T, name string, granted bool, err error) {
	t.Helper()
	var fact *controlfact.ControlFactError
	if granted || !errors.Is(err, syscall.EACCES) || !errors.As(err, &fact) || fact.Name != name {
		t.Fatalf("unreadable guard = %t, %v, want permission failure identifying %s", granted, err, name)
	}
	if errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, prooferr.ErrUncertainDurability) || strings.Contains(err.Error(), "invalid persisted") {
		t.Errorf("permission failure mislabeled as a record verdict: %v", err)
	}
}

func TestInspectionClaimReadPreservesRecordFindings(t *testing.T) {
	for _, tc := range []struct {
		name    string
		arrange func(string) error
	}{
		{"malformed", func(path string) error { return os.WriteFile(path, []byte("{"), 0o600) }},
		{"symlink", func(path string) error { return os.Symlink("request.json", path) }},
		{"unsafe mode", func(path string) error {
			if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
				return err
			}
			return os.Chmod(path, 0o644)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, op := opfixture.Open(t, opjournal.OpenOperation, "")
			dir := filepath.Join(store.Root, "inspections", op.Request().IdentityID())
			opfixture.Must(t, tc.arrange(filepath.Join(dir, recordname.Submission)))
			read := func() error {
				claimed, err := op.SubmissionClaimedContext(t.Context())
				if claimed {
					t.Fatal("invalid guard established submission")
				}
				return err
			}
			if tc.name == "malformed" {
				journaltest.RequireVerdictOnlyOnceProven(t, store, dir, 1, task.ErrEvidenceFault, read)
			}
			err := read()
			if !prooferr.DecisionIs(err, task.ErrEvidenceFault) || !strings.Contains(err.Error(), "invalid persisted "+recordname.Submission) {
				t.Fatalf("invalid claim lost its record context: %v", err)
			}
		})
	}
}

func terminateInspectionForClaimTest(t *testing.T, op *opjournal.Operation) {
	t.Helper()
	lifetimefixture.Register(t, op, lifetimefixture.Facts(op.Deadline()))
	termination, err := op.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationCompleted)
	opfixture.Must(t, err)
	if !termination.ScopeEmpty {
		t.Fatal("inspection fixture did not publish empty-scope termination")
	}
}

func TestInspectionClosedClaimReplayRemainsReadbackOnly(t *testing.T) {
	for claimIndex := range 2 {
		store, op := opfixture.OpenOwned(t, opjournal.OpenOperation)
		claim := inspectionGuardClaims(op)[claimIndex]
		t.Run(claim.name, func(t *testing.T) {
			now := time.Now().UTC()
			permit, err := claim.claim(t.Context(), now)
			opfixture.Must(t, err)
			if !permit {
				t.Fatal("initial claim did not yield its one permit")
			}
			path := filepath.Join(store.Root, "inspections", op.Request().TaskID, claim.name)
			before, err := os.ReadFile(path)
			opfixture.Must(t, err)
			terminateInspectionForClaimTest(t, op)

			if permit, err = claim.claim(t.Context(), now.Add(time.Nanosecond)); permit || !errors.Is(err, claim.already) {
				t.Fatalf("closed guard replay = permit %t, error %v; want readback-only %v", permit, err, claim.already)
			}
			if permit, err = claim.claim(t.Context(), op.Deadline()); permit || !errors.Is(err, contract.ErrAdmissionExpired) {
				t.Fatalf("expired replay = permit %t, error %v; want admission expiry", permit, err)
			}
			after, err := os.ReadFile(path)
			opfixture.Must(t, err)
			if !bytes.Equal(before, after) {
				t.Fatal("readback changed the immutable guard")
			}
		})
	}
}

func TestInspectionClosedLifetimeRefusesMissingClaim(t *testing.T) {
	for claimIndex := range 2 {
		store, op := opfixture.OpenOwned(t, opjournal.OpenOperation)
		claim := inspectionGuardClaims(op)[claimIndex]
		t.Run(claim.name, func(t *testing.T) {
			terminateInspectionForClaimTest(t, op)
			permit, err := claim.claim(t.Context(), time.Now().UTC())
			if permit || !errors.Is(err, task.ErrTerminalTask) {
				t.Fatalf("new closed-lifetime claim = permit %t, error %v; want terminal refusal", permit, err)
			}
			path := filepath.Join(store.Root, "inspections", op.Request().TaskID, claim.name)
			if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("closed lifetime published a new guard: %v", statErr)
			}
		})
	}
}

func TestInspectionClosedClaimReplayRejectsInvalidGuard(t *testing.T) {
	for claimIndex := range 2 {
		for _, invalid := range []string{"malformed", "wrong digest"} {
			store, op := opfixture.OpenOwned(t, opjournal.OpenOperation)
			claim := inspectionGuardClaims(op)[claimIndex]
			t.Run(claim.name+"/"+invalid, func(t *testing.T) {
				now := time.Now().UTC()
				_, err := claim.claim(t.Context(), now)
				opfixture.Must(t, err)
				path := filepath.Join(store.Root, "inspections", op.Request().TaskID, claim.name)
				before, err := os.ReadFile(path)
				opfixture.Must(t, err)
				terminateInspectionForClaimTest(t, op)
				corrupt := []byte("not-json")
				if invalid == "wrong digest" {
					corrupt = bytes.Replace(before, []byte(op.Digest()), []byte(strings.Repeat("b", 64)), 1)
				}
				opfixture.Must(t, os.WriteFile(path, corrupt, 0o600))
				permit, err := claim.claim(t.Context(), now)
				if permit || !errors.Is(err, task.ErrEvidenceFault) || errors.Is(err, claim.already) {
					t.Fatalf("invalid closed guard = permit %t, error %v; want evidence fault", permit, err)
				}
				after, err := os.ReadFile(path)
				opfixture.Must(t, err)
				if !bytes.Equal(corrupt, after) {
					t.Fatal("rejected replay rewrote invalid guard")
				}
			})
		}
	}
}

func TestInspectionClosedClaimReplayHonorsCallerContext(t *testing.T) {
	for claimIndex := range 2 {
		_, op := opfixture.OpenOwned(t, opjournal.OpenOperation)
		claim := inspectionGuardClaims(op)[claimIndex]
		t.Run(claim.name, func(t *testing.T) {
			now := time.Now().UTC()
			_, err := claim.claim(t.Context(), now)
			opfixture.Must(t, err)
			terminateInspectionForClaimTest(t, op)
			canceled, cancel := context.WithCancel(t.Context())
			cancel()
			expired, expire := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
			defer expire()
			for _, caller := range []struct {
				ctx  context.Context
				want error
			}{{canceled, context.Canceled}, {expired, context.DeadlineExceeded}} {
				permit, err := claim.claim(caller.ctx, now)
				if permit || !errors.Is(err, caller.want) || errors.Is(err, claim.already) {
					t.Fatalf("closed guard context = permit %t, error %v; want %v", permit, err, caller.want)
				}
			}
		})
	}
}
