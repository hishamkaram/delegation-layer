package baselinekey_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	wresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/baselinekey"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/capturefixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/gitfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

func TestTurnBaselineRequiresOpenObligatedTaskUseAndIsCreateOnce(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	source := gitfixture.Source(t)
	if err := resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')}
	reservation, err := resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	baseline := capturefixture.Baseline(resource.Request().WorkspaceID, source, reservation, strings.Repeat("c", 40))
	if err = resource.RecordTurnBaseline(t.Context(), baseline); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("baseline without capture obligation error=%v, want evidence fault", err)
	}
	if err = resource.RecordCaptureObligation(t.Context(), reservation, usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('f'), SHA256: journaltest.SHA('f')}); err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordTurnBaseline(t.Context(), baseline); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("baseline for another obligated subject error=%v, want identity mismatch", err)
	}
	if _, err = resource.TurnBaseline(t.Context(), reservation.Sequence); !task.RecordAbsent(err) {
		t.Fatalf("refused baseline was published: %v", err)
	}
}

func TestTurnBaselineCreateOnceReplayConflictAndClosure(t *testing.T) {
	_, resource, _ := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	source := gitfixture.Source(t)
	if err := resource.RecordSource(t.Context(), source); err != nil {
		t.Fatal(err)
	}
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: journaltest.ID('d'), SHA256: journaltest.SHA('e')}
	reservation, err := resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordCaptureObligation(t.Context(), reservation, subject); err != nil {
		t.Fatal(err)
	}
	baseline := capturefixture.Baseline(resource.Request().WorkspaceID, source, reservation, strings.Repeat("c", 40))
	if err = resource.RecordTurnBaseline(t.Context(), baseline); err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordTurnBaseline(t.Context(), baseline); err != nil {
		t.Fatalf("matching replay was refused: %v", err)
	}
	conflict := capturefixture.Baseline(resource.Request().WorkspaceID, source, reservation, strings.Repeat("e", 40))
	if err = resource.RecordTurnBaseline(t.Context(), conflict); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflicting baseline error=%v, want evidence fault", err)
	}
	stored, err := resource.TurnBaseline(t.Context(), reservation.Sequence)
	if err != nil || stored != baseline {
		t.Fatalf("stored baseline=%+v, %v; want original winner", stored, err)
	}
	inventory, err := resource.TurnBaselines(t.Context())
	if err != nil || len(inventory) != 1 || inventory[0] != baseline {
		t.Fatalf("baseline inventory=%+v, %v", inventory, err)
	}
	if err = resource.CloseReservation(t.Context(), reservation, "unavailable", ""); err != nil {
		t.Fatal(err)
	}
	if err = resource.RecordTurnBaseline(t.Context(), baseline); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("baseline after closed use error=%v, want invalid permit", err)
	}
}

func TestTurnBaselineReadsNeverClassifyCorruptionAsAbsent(t *testing.T) {
	store, resource, request := journalfixture.Open(t, wresource.EstablishResource)
	defer journalfixture.Close(t, resource)
	if err := resource.RecordSource(t.Context(), gitfixture.Source(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := resource.TurnBaseline(t.Context(), 1); !task.RecordAbsent(err) {
		t.Fatalf("absent legacy baseline error=%v, want authoritative absence", err)
	}
	path := filepath.Join(store.Root, "workspaces", request.WorkspaceID, baselinekey.Name(1))
	original := []byte("{not-json}\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := resource.TurnBaseline(t.Context(), 1)
	if !errors.Is(err, task.ErrEvidenceFault) || task.RecordAbsent(err) {
		t.Fatalf("corrupt baseline error=%v, want evidence fault without absence", err)
	}
	if _, err = resource.TurnBaselines(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("corrupt baseline inventory error=%v, want evidence fault", err)
	}
	stored, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(stored, original) {
		t.Fatalf("corrupt baseline was replaced: %q, %v", stored, err)
	}
}
