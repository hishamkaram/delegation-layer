package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// These finite command fixtures exercise control policy and filesystem effects;
// they are not proof of a native Pueue daemon or resident authority.
func TestProbeSavedPrivateCompatibleErrorsNeverRecover(t *testing.T) {
	for _, name := range []string{"missing config", "malformed config", "malformed binding", "uncertain status", "unrelated saved", "canceled"} {
		t.Run(name, func(t *testing.T) {
			fixture := newCompletedPrivateSuccessorTestFixture(t, true)
			ctx, saved, want := prepareSavedProbeTestDecision(t, fixture, name)
			before := fixturefiles.Tree(t, fixture.stateRoot)
			client, err := ProbeSavedPrivateCompatible(ctx, fixture.stateRoot, saved, fixture.options, nil)
			closeSavedProbeTestClient(t, client, err)
			if client != nil || !errors.Is(err, want) {
				t.Fatalf("probe: client present=%t err=%v, want %v", client != nil, err, want)
			}
			fixturefiles.AssertAfterProbe(t, fixture.stateRoot, before)
			supervisorfixture.AssertStarts(t, fixture.stateRoot, 2)
		})
	}
}

func prepareSavedProbeTestDecision(t *testing.T, fixture completedPrivateSuccessorTestFixture, name string) (context.Context, supervisorref.SupervisorRef, error) {
	t.Helper()
	saved, ctx := fixture.saved, t.Context()
	configBytes, readErr := os.ReadFile(saved.ConfigPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	t.Cleanup(func() {
		if restoreErr := os.WriteFile(saved.ConfigPath, configBytes, 0o600); restoreErr != nil {
			t.Error(restoreErr)
		}
	})
	var want error = protocol.ErrBinding
	switch name {
	case "missing config":
		if err := os.Remove(saved.ConfigPath); err != nil {
			t.Fatal(err)
		}
	case "malformed config":
		want = protocol.ErrConfiguration
		fixturefiles.WriteBytes(t, saved.ConfigPath, []byte("not: [yaml"))
	case "malformed binding":
		fixturefiles.WriteBytes(t, identityrecord.BindingPath(fixture.stateRoot), []byte("{"))
	case "uncertain status":
		fixturefiles.WriteBytes(t, filepath.Join(fixture.stateRoot, privatepath.SupervisorDirectory, "test-status.json"), []byte("{"))
	case "unrelated saved":
		saved.ConfigDigest = taskdigest.ComputeSHA256([]byte("unrelated generation"))
		want = nil
	case "canceled":
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		ctx = canceled
		want = context.Canceled
	}
	return ctx, saved, want
}

func TestProbeSavedPrivateCompatibleDoesNotCreateMissingLease(t *testing.T) {
	fixture := newCompletedPrivateSuccessorTestFixture(t, false)
	if err := os.Remove(filepath.Join(fixture.stateRoot, privatepath.SupervisorDirectory, "bootstrap.lock")); err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Tree(t, fixture.stateRoot)
	client, err := ProbeSavedPrivateCompatible(t.Context(), fixture.stateRoot, fixture.saved, fixture.options, nil)
	closeSavedProbeTestClient(t, client, err)
	if client != nil || err != nil {
		t.Fatalf("missing lease: client present=%t err=%v", client != nil, err)
	}
	fixturefiles.AssertAfterProbe(t, fixture.stateRoot, before)
}

func closeSavedProbeTestClient(t *testing.T, client *Client, probeErr error) {
	t.Helper()
	if closeErr := client.CloseAfterPending(probeErr); closeErr != nil {
		t.Errorf("close warm client: %v", closeErr)
	}
}

func TestProbeSavedPrivateCloseFaultCannotBecomeNotReady(t *testing.T) {
	closeFault := errors.New("owned client cleanup fault")
	observedFault := errors.New("uncertain observation")
	for _, uncertain := range []bool{false, true} {
		t.Run(map[bool]string{false: "not ready", true: "observation fault"}[uncertain], func(t *testing.T) {
			cleanupCount := 0
			client := &Client{cleanup: func() error { cleanupCount++; return closeFault }}
			var probeErr error
			if uncertain {
				probeErr = observedFault
			}
			// An observation fault releases its client through the same transition
			// finalizer used by observePrivateWithGate, retaining original close causes.
			if uncertain {
				probeErr = failPrivateTransitionClient(client, PrivateEndpointObservation{}, probeErr)
				client = nil
			}
			result, err := finishSavedPrivateProbe(supervisorref.SupervisorRef{}, client, false, probeErr)
			if result != nil || !errors.Is(err, closeFault) {
				t.Fatalf("cleanup fault became clean not-ready: %v", err)
			}
			if uncertain && !errors.Is(err, observedFault) {
				t.Fatalf("lost observation fault: %v", err)
			}
			if cleanupCount != 1 {
				t.Fatalf("cleanup count=%d", cleanupCount)
			}
		})
	}
}

func TestProbeSavedPrivateCompatibleAbsentRootDoesNotInitialize(t *testing.T) {
	parent := testsupport.CanonicalTemp(t)
	root := filepath.Join(parent, "missing")
	saved := testsupport.ValidBinding()
	saved.ConfigPath = supervisorroot.ConfigPath(root)
	before := fixturefiles.Tree(t, parent)
	client, err := ProbeSavedPrivateCompatible(t.Context(), root, saved, Options{}, nil)
	closeSavedProbeTestClient(t, client, err)
	if client != nil || !errors.Is(err, protocol.ErrBinding) || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("absent root: client present=%t err=%v", client != nil, err)
	}
	fixturefiles.AssertAfterProbe(t, parent, before)
}

func TestProbeSavedPrivateCompatibleRefusedSocketIsNotRecoveryPermission(t *testing.T) {
	fixture := newRefusedPrivateEndpointFixture(t)
	before := fixturefiles.Tree(t, fixture.StateRoot)
	client, err := ProbeSavedPrivateCompatible(t.Context(), fixture.StateRoot, fixture.client.Binding(), fixture.client.options, nil)
	closeSavedProbeTestClient(t, client, err)
	if client != nil || err != nil {
		t.Fatalf("refused endpoint: client present=%t err=%v", client != nil, err)
	}
	fixture.assertSocketPreserved(t)
	fixturefiles.AssertAfterProbe(t, fixture.StateRoot, before)
	supervisorfixture.AssertStarts(t, fixture.StateRoot, 1)
}

// A socket has identity/mode but no readable file bytes. All regular control
// files retain the same byte/mode/time comparison as successor observer tests;
// the refused-socket test also checks the actual native inode independently.
