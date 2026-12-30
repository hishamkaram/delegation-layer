package generationrecord

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func Stage(t *testing.T, saved supervisorref.SupervisorRef, options pueue.Options, publishedData []byte) (supervisorref.SupervisorRef, []byte) {
	t.Helper()
	config := testfile.Read(t, saved.ConfigPath)
	config = append(config, []byte("\n# interrupted comment-only identity publication\n")...)
	if err := os.WriteFile(saved.ConfigPath, config, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	current, err := pueue.Bind(ctx, saved.ClientExecutable, saved.ConfigPath, options)
	probefixture.SettleSupervisorProbeTestClient(t, current, err)
	if err != nil {
		t.Fatalf("resolve comment-only config successor: %v", err)
	}
	observed := current.Binding()
	if observed.ConfigDigest == saved.ConfigDigest || observed.ResolvedConfigSHA256 != saved.ResolvedConfigSHA256 || observed.Endpoint != saved.Endpoint {
		t.Fatalf("comment-only fixture changed endpoint semantics: saved=%+v current=%+v", saved, observed)
	}
	successor := saved
	successor.ConfigDigest = observed.ConfigDigest
	// The pending journal has the same envelope as the production-published
	// identity. Reuse that record, replacing only its observed config binding.
	publication := DecodePublication(t, publishedData)
	publication["binding"], err = controlrecord.MarshalCanonical(successor)
	if err != nil {
		t.Fatal(err)
	}
	pendingData, err := controlrecord.MarshalCanonical(publication)
	if err != nil {
		t.Fatal(err)
	}
	pendingPath := filepath.Join(filepath.Dir(saved.ConfigPath), "identity.pending.json")
	if writeErr := os.WriteFile(pendingPath, pendingData, 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	root := filepath.Dir(filepath.Dir(saved.ConfigPath))
	if complete, migrationErr := generationhistory.Complete(root, saved); migrationErr != nil || complete {
		t.Fatalf("fixture is not a valid unfinished identity publication: complete=%t err=%v", complete, migrationErr)
	}
	return successor, pendingData
}

func DecodePublication(t *testing.T, data []byte) map[string]json.RawMessage {
	t.Helper()
	var publication map[string]json.RawMessage
	if err := controlrecord.DecodeStrict(data, &publication); err != nil {
		t.Fatal(err)
	}
	return publication
}

func RequireDaemon(t *testing.T, path string, want supervisorref.SupervisorRef) {
	t.Helper()
	var got DaemonIdentity
	if err := controlrecord.DecodeStrict(testfile.Read(t, path), &got); err != nil {
		t.Fatal(err)
	}
	if got != IdentityFor(want) {
		t.Fatalf("daemon identity = %+v, want binding %+v", got, want)
	}
}
