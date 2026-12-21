package infrastructure

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/chunkfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contextreadfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/publicationfixture"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contextread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/launchfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/originfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func contextForJournal(t *testing.T, journal *intentJournal) infralaunch.LaunchContext {
	t.Helper()
	record := launchfixture.LaunchContextFixture(t)
	record.Root, record.RootID = journal.pin.Root(), journal.pin.RootID()
	return record
}

func TestInfrastructureContextStagingDoesNotRequireResidentLease(t *testing.T) {
	journal, _ := journalFixture(t)
	other, acquired, err := journal.tryAcquire(t.Context())
	if other != nil || acquired || err != nil {
		t.Fatalf("fixture resident lease is not held: %v %v", acquired, err)
	}
	record := contextForJournal(t, journal)
	reference, created, err := journal.stageContext(t.Context(), record)
	if err != nil || !created {
		t.Fatalf("immutable content staging blocked by resident: %v %v", created, err)
	}
	replay, created, err := journal.stageContext(t.Context(), record)
	if err != nil || created || replay != reference {
		t.Fatalf("idempotent content changed: %v %v", created, err)
	}
	got, err := journal.readContext(t.Context(), reference)
	if err != nil || !slices.Equal(got.ControlEnvironment, record.ControlEnvironment) || got.MaintenanceEnvironment == nil {
		t.Fatalf("staged snapshots changed: %v", err)
	}
	got.ControlEnvironment[0] = "HOME=/observer"
	requirePassiveContextSnapshot(t, journal, reference, record)
}

func requirePassiveContextSnapshot(t *testing.T, journal *intentJournal, reference infralaunch.LaunchContextReference, record infralaunch.LaunchContext) {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), journal.pin.Root(), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	passive, err := contextread.Passive(t.Context(), reader, reference)
	if err != nil || !slices.Equal(passive.ControlEnvironment, record.ControlEnvironment) {
		t.Fatalf("passive read substituted observer environment: %v", err)
	}
}

func TestInfrastructureContextRefusesForeignOrChangedContent(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	foreign := record.Clone()
	foreign.RootID = strings.Repeat("e", 32)
	if _, created, err := journal.stageContext(t.Context(), foreign); created || !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("foreign context staged: %v %v", created, err)
	}
	reference, _, err := journal.stageContext(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	name, err := recordpath.ContextName(reference)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(journal.pin.Root(), "infrastructure", name)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(before, []byte("linux"), []byte("darwin"), 1)
	if bytes.Equal(before, changed) {
		t.Fatal("fixture did not change manifest metadata")
	}
	if err = os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = journal.readContext(t.Context(), reference); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("changed snapshot accepted: %v", err)
	}
	if _, created, stageErr := journal.stageContext(t.Context(), record); created || !errors.Is(stageErr, task.ErrEvidenceFault) {
		t.Fatalf("conflicting content winner accepted: %v %v", created, stageErr)
	}
}

func TestInfrastructureContextMalformedReadRedactsValues(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	reference, _, err := journal.stageContext(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	name, err := recordpath.ContextName(reference)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(journal.pin.Root(), "infrastructure", name)
	if err = os.WriteFile(path, []byte(`{"private-value-must-not-leak":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = journal.readContext(t.Context(), reference); err == nil || strings.Contains(err.Error(), "private-value-must-not-leak") {
		t.Fatalf("malformed context diagnostics leaked values: %v", err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), journal.pin.Root(), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if _, err = contextread.Passive(t.Context(), reader, reference); !errors.Is(err, task.ErrEvidenceFault) || strings.Contains(err.Error(), "private-value-must-not-leak") {
		t.Fatalf("malformed passive context lost fault or leaked values: %v", err)
	}
}

// Cancellation occurs after a real first chunk read, not before the reader starts.
func TestInfrastructureContextCancellationBetweenChunksIsNotEvidenceFault(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	record.ControlEnvironment = []string{"PAYLOAD=" + strings.Repeat("x", infralaunch.ContextChunkBytes)}
	reference, _, err := journal.stageContext(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var reader *contextreadfixture.Cancelling
	var got infralaunch.LaunchContext
	journalRecords(t, journal, func(_ *taskdir.ControlTransaction, real transactionread.Reader) {
		reader = contextreadfixture.CancelAfterFirst(real, cancel)
		got, err = contextread.ReadContextRecords(ctx, reader, reference, journal.pin)
	})
	if reader.Reads() != 1 {
		t.Fatalf("cancellation did not stop before next chunk I/O: %d", reader.Reads())
	}
	if !errors.Is(err, context.Canceled) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("reader cancellation classified as evidence fault: %v", err)
	}
	if got.ControlEnvironment != nil || got.MaintenanceEnvironment != nil {
		t.Fatal("canceled read returned partial context")
	}
	if strings.Contains(err.Error(), "PAYLOAD") || strings.Contains(err.Error(), "xxxx") {
		t.Fatal("canceled read rendered payload")
	}
}

// A context reference names published content, so neither an unproven
// intermediate chunk nor an unproven manifest yields one; the retry then
// proves the linked records and returns the reference.
func TestStageLaunchContextReturnsNoReferenceForUnprovenPublication(t *testing.T) {
	for _, prefix := range []string{"envchunk-", "context-"} {
		t.Run(prefix, func(t *testing.T) {
			journal, _ := journalFixture(t)
			record := contextForJournal(t, journal)
			record.ControlEnvironment = []string{"K=" + strings.Repeat("x", 3*infralaunch.ContextChunkBytes)}
			fault := publicationfixture.FailBarrier(prefix)
			journal.store.SetFaultInjector(fault)
			reference, err := StageLaunchContext(t.Context(), journal.store, record)
			journal.store.SetFaultInjector(nil)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Calls() != 1 {
				t.Fatalf("unproven %s publication: barriers=%d error=%v", prefix, fault.Calls(), err)
			}
			if reference != (infralaunch.LaunchContextReference{}) {
				t.Fatalf("unproven %s publication returned a context reference", prefix)
			}
			reference, err = StageLaunchContext(t.Context(), journal.store, record)
			if err != nil || reference.ValidateContext(record, record.Root, record.RootID) != nil {
				t.Fatalf("context staging after the proof: %v", err)
			}
		})
	}
}

// launchContextCancellations cancels a transactional launch-context read after
// its manifest read: before the second chunk, or at the final check.
var launchContextCancellations = []struct {
	name     string
	function string
	passes   int
}{
	{"mid-chunk", ".readVerifiedContextChunk", 1},
	{"tail", ".ReadContextRecords", 0},
}

func TestLaunchContextReadKeepsCancellationOverAFailedProof(t *testing.T) {
	for _, stage := range launchContextCancellations {
		for _, tc := range proofOutcomes {
			t.Run(stage.name+"/"+tc.name, func(t *testing.T) {
				journal, reference := multiChunkContextJournal(t)
				ctx := cancelAtCheck(t.Context(), stage.function, stage.passes)
				var got infralaunch.LaunchContext
				err := unprovenJournalResult(t, journal, tc.failProof, func() error {
					var readErr error
					got, readErr = journal.readContext(ctx, reference)
					return readErr
				})
				requireRedactedCancellationKept(t, err, tc.failProof)
				if got.ControlEnvironment != nil || got.MaintenanceEnvironment != nil {
					t.Fatal("a canceled read returned launch data")
				}
			})
		}
	}
}

func TestIntentPublicationKeepsContextCancellationOverAFailedProof(t *testing.T) {
	for _, stage := range launchContextCancellations {
		for _, tc := range proofOutcomes {
			t.Run(stage.name+"/"+tc.name, func(t *testing.T) {
				journal, lease := journalFixture(t)
				intent := journalIntent(t, journal, 1)
				intent.Inputs.Context = stageMultiChunkContext(t, journal)
				startupfixture.RefreshIntentDigest(t, &intent)
				ctx := cancelAtCheck(t.Context(), stage.function, stage.passes)
				err := unprovenJournalResult(t, journal, tc.failProof, func() error {
					_, putErr := journal.putIntent(ctx, lease, intent)
					return putErr
				})
				requireRedactedCancellationKept(t, err, tc.failProof)
				if _, statErr := os.Stat(filepath.Join(journal.store.Root, "infrastructure", recordpath.IntentName(1))); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("a canceled publication wrote its intent: %v", statErr)
				}
			})
		}
	}
}

// multiChunkContextJournal stages one launch context spanning several chunks.
func multiChunkContextJournal(t *testing.T) (*intentJournal, infralaunch.LaunchContextReference) {
	t.Helper()
	journal, _ := journalFixture(t)
	return journal, stageMultiChunkContext(t, journal)
}

func stageMultiChunkContext(t *testing.T, journal *intentJournal) infralaunch.LaunchContextReference {
	t.Helper()
	record := contextForJournal(t, journal)
	record.ControlEnvironment = []string{"PAYLOAD=" + strings.Repeat("x", 2*infralaunch.ContextChunkBytes)}
	reference, _, err := journal.stageContext(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	return reference
}

// requireRedactedCancellationKept also requires the payload never to render.
func requireRedactedCancellationKept(t *testing.T, err error, failProof bool) {
	t.Helper()
	requireCancellationKept(t, err, failProof)
	if strings.Contains(err.Error(), "PAYLOAD") || strings.Contains(err.Error(), "xxxx") {
		t.Fatalf("a canceled context read rendered its payload: %v", err)
	}
}

func TestIntentPublicationKeepsRootPinCancellationOverAFailedProof(t *testing.T) {
	for _, tc := range proofOutcomes {
		t.Run(tc.name, func(t *testing.T) {
			journal, lease := journalFixture(t)
			intent := journalIntent(t, journal, 1)
			// The lease transaction pins the root twice before its callback; the
			// callback's recheck after its reads is canceled inside its pin.
			ctx := cancelAtCheck(t.Context(), ".(*Store).PinRootContext", 5)
			err := unprovenJournalResult(t, journal, tc.failProof, func() error {
				_, putErr := journal.putIntent(ctx, lease, intent)
				return putErr
			})
			requireCancellationKept(t, err, tc.failProof)
			if _, statErr := os.Stat(filepath.Join(journal.store.Root, "infrastructure", recordpath.IntentName(1))); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("a canceled publication wrote its intent: %v", statErr)
			}
		})
	}
}

// A manifest that does not match its reference is an evidence fault about the
// records read, so over a failed proof it is withheld, unlike a cancellation.
func TestLaunchContextReadWithholdsEvidenceFaultOverAFailedProof(t *testing.T) {
	for _, tc := range proofOutcomes {
		t.Run(tc.name, func(t *testing.T) {
			journal, reference := multiChunkContextJournal(t)
			// The same manifest name, read and then refused for its digest.
			reference.SHA256 = reference.SHA256[:32] + strings.Repeat("0", 32)
			err := unprovenJournalResult(t, journal, tc.failProof, func() error {
				_, readErr := journal.readContext(t.Context(), reference)
				return readErr
			})
			if tc.failProof {
				if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
					t.Fatalf("missing launch context over a failed proof = %v; want uncertain durability alone", err)
				}
				return
			}
			if !prooferr.DecisionIs(err, task.ErrEvidenceFault) {
				t.Fatalf("missing launch context over a proven journal = %v; want an evidence fault", err)
			}
		})
	}
}

func TestContextChunksRoundTripEscapedAndNonUTF8Payload(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	record.ControlEnvironment = []string{"VALUE=" + strings.Repeat("\x01", infralaunch.ContextChunkBytes+27), "RAW=\xff\xfe"}
	record.MaintenanceEnvironment = []string{"PATH=selected\xff"}
	reference, created, err := journal.stageContext(t.Context(), record)
	if err != nil || !created {
		t.Fatalf("stage: %v %v", created, err)
	}
	manifest, chunks, err := infralaunch.EncodeLaunchContext(record)
	if err != nil || len(chunks) < 2 {
		t.Fatalf("multi-chunk fixture: %v", err)
	}
	if manifest.Head == "" || infralaunch.ContextChunkCount(int(manifest.ControlBytes+manifest.MaintenanceBytes)) != len(chunks) {
		t.Fatal("chunk identities missing")
	}
	restored, err := journal.readContext(t.Context(), reference)
	if err != nil || !slices.Equal(record.ControlEnvironment, restored.ControlEnvironment) || !slices.Equal(record.MaintenanceEnvironment, restored.MaintenanceEnvironment) {
		t.Fatalf("lossless active roundtrip: %v", err)
	}
	reader := contextPassiveReader(t, journal)
	restored, err = contextread.Passive(t.Context(), reader, reference)
	if err != nil || !slices.Equal(record.ControlEnvironment, restored.ControlEnvironment) || !slices.Equal(record.MaintenanceEnvironment, restored.MaintenanceEnvironment) {
		t.Fatalf("lossless passive roundtrip: %v", err)
	}
}

func contextPassiveReader(t *testing.T, journal *intentJournal) *taskdir.ReadOnlyStore {
	t.Helper()
	reader, err := taskdir.OpenReadOnlyStoreContext(t.Context(), journal.pin.Root(), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return reader
}

func TestContextChunksEmptyRoles(t *testing.T) {
	record := launchfixture.LaunchContextFixture(t)
	record.ControlEnvironment, record.MaintenanceEnvironment = []string{}, []string{}
	manifest, chunks, err := infralaunch.EncodeLaunchContext(record)
	if err != nil || manifest.Head != "" || len(chunks) != 0 {
		t.Fatalf("empty manifest: %v", err)
	}
	restored, err := infralaunch.DecodeContextPayload(manifest, []byte{})
	if err != nil || restored.ControlEnvironment == nil || restored.MaintenanceEnvironment == nil {
		t.Fatalf("empty roles changed: %v", err)
	}
}

func TestContextChunksStorageAboveFormerRoleCap(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	record.ControlEnvironment = []string{"K=" + strings.Repeat("x", 20*1024*1024)}
	reference, created, err := journal.stageContext(t.Context(), record)
	if err != nil || !created {
		t.Fatalf("storage-only large role refused: %v %v", created, err)
	}
	restored, err := journal.readContext(t.Context(), reference)
	if err != nil || !slices.Equal(restored.ControlEnvironment, record.ControlEnvironment) {
		t.Fatalf("large storage roundtrip: %v", err)
	}
	requirePassiveContextSnapshot(t, journal, reference, record)
}

func writeChunkedContextFixture(t *testing.T, journal *intentJournal, manifest infralaunch.Manifest, chunks []infralaunch.Chunk) infralaunch.LaunchContextReference {
	t.Helper()
	for _, chunk := range chunks {
		digest, err := infraprotocol.Digest(controlrecord.MarshalCanonical(chunk))
		if err != nil {
			t.Fatal(err)
		}
		name, err := recordpath.ContextChunkName(digest)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = publishContextRecord(t.Context(), journal, name, chunk); err != nil {
			t.Fatal(err)
		}
	}
	digest, err := infraprotocol.Digest(controlrecord.MarshalCanonical(manifest))
	if err != nil {
		t.Fatal(err)
	}
	reference := infralaunch.LaunchContextReference{SHA256: digest}
	name, err := recordpath.ContextName(reference)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = publishContextRecord(t.Context(), journal, name, manifest); err != nil {
		t.Fatal(err)
	}
	return reference
}

func TestContextChunkShapeAndIdentityRefusals(t *testing.T) {
	for _, kind := range []string{"swapped", "missing", "truncated", "extra", "short-middle", "oversize", "protocol", "wrong-next", "missing-link", "extra-link", "early-tail"} {
		t.Run(kind, func(t *testing.T) { checkContextChunkRefusal(t, kind) })
	}
}

func checkContextChunkRefusal(t *testing.T, kind string) {
	t.Helper()
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	record.ControlEnvironment = []string{"K=" + strings.Repeat("a", infralaunch.ContextChunkBytes) + strings.Repeat("b", infralaunch.ContextChunkBytes) + "tail"}
	manifest, chunks, err := infralaunch.EncodeLaunchContext(record)
	if err != nil {
		t.Fatal(err)
	}
	chunkfixture.PrepareShape(t, kind, &manifest, chunks)
	reference := writeChunkedContextFixture(t, journal, manifest, chunks)
	chunkfixture.DamageRecord(t, journal.pin.Root(), kind, chunks)

	requireContextBothReadersRefuse(t, journal, reference, "")
}

func requireContextBothReadersRefuse(t *testing.T, journal *intentJournal, reference infralaunch.LaunchContextReference, secret string) {
	t.Helper()
	_, activeErr := journal.readContext(t.Context(), reference)
	_, passiveErr := contextread.Passive(t.Context(), contextPassiveReader(t, journal), reference)
	for _, err := range []error{activeErr, passiveErr} {
		if err == nil || !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("invalid context accepted/lost evidence cause: %v", err)
		}
		if secret != "" && strings.Contains(err.Error(), secret) {
			t.Fatal("context diagnostics rendered payload")
		}
	}
}

func TestContextChunkMalformedDecodeRedactsBothReaders(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	reference, _, err := journal.stageContext(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	manifest, _, err := infralaunch.EncodeLaunchContext(record)
	if err != nil {
		t.Fatal(err)
	}
	name, err := recordpath.ContextChunkName(manifest.Head)
	if err != nil {
		t.Fatal(err)
	}
	secret := "cHJpdmF0ZS1wYXlsb2Fk"
	if err = os.WriteFile(filepath.Join(journal.pin.Root(), "infrastructure", name), []byte(`{"protocol":1,"data":"`+secret+`","`+secret+`":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	requireContextBothReadersRefuse(t, journal, reference, secret)
}

func TestContextPayloadDuplicateKeyErrorsAreRedacted(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	manifest, _, err := infralaunch.EncodeLaunchContext(record)
	if err != nil {
		t.Fatal(err)
	}
	secret := "private-duplicate-key"
	payload := []byte(secret + "=a\x00" + secret + "=b\x00")
	chunk := infralaunch.Chunk{Protocol: infraprotocol.RecordProtocolVersion, Data: payload}
	digest, err := infraprotocol.Digest(controlrecord.MarshalCanonical(chunk))
	if err != nil {
		t.Fatal(err)
	}
	manifest.ControlBytes, manifest.MaintenanceBytes = int64(len(payload)), 0
	manifest.Head = digest
	reference := writeChunkedContextFixture(t, journal, manifest, []infralaunch.Chunk{chunk})
	requireContextBothReadersRefuse(t, journal, reference, secret)
}

func TestContextInterruptedStagePublishesNoManifest(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	record.ControlEnvironment = []string{"K=" + strings.Repeat("x", infralaunch.ContextChunkBytes+4)}
	digest, err := record.Digest()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fault := publicationfixture.Interrupt(cancel)
	journal.store.SetFaultInjector(fault)
	if _, created, stageErr := journal.stageContext(ctx, record); created || !errors.Is(stageErr, context.Canceled) {
		t.Fatalf("interrupted stage: %v %v", created, stageErr)
	}
	manifest, chunks, encodeErr := infralaunch.EncodeLaunchContext(record)
	if encodeErr != nil {
		t.Fatal(encodeErr)
	}
	tailDigest, digestErr := infraprotocol.Digest(controlrecord.MarshalCanonical(chunks[len(chunks)-1]))
	if digestErr != nil {
		t.Fatal(digestErr)
	}
	tailName, nameErr := recordpath.ContextChunkName(tailDigest)
	if nameErr != nil {
		t.Fatal(nameErr)
	}
	if filepath.Base(fault.Published()) != tailName || tailDigest == manifest.Head {
		t.Fatal("interrupted publisher did not publish the tail first")
	}
	name, err := recordpath.ContextName(infralaunch.LaunchContextReference{SHA256: digest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(filepath.Join(journal.pin.Root(), "infrastructure", name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial stage published manifest: %v", err)
	}
}

func TestIntentRequiresCompleteBoundContext(t *testing.T) {
	for _, kind := range []string{"missing", "foreign", "incomplete"} {
		t.Run(kind, func(t *testing.T) { checkIntentContextIntegrity(t, kind) })
	}
}

func checkIntentContextIntegrity(t *testing.T, kind string) {
	t.Helper()
	journal, lease := journalFixture(t)
	intent := journalIntent(t, journal, 1)
	record := contextForJournal(t, journal)
	if kind == "foreign" {
		record.RootID = originfixture.OriginTestRootID
	}
	manifest, chunks, err := infralaunch.EncodeLaunchContext(record)
	if err != nil {
		t.Fatal(err)
	}
	if kind == "incomplete" {
		record.ControlEnvironment = []string{"K=different"}
		manifest, chunks, err = infralaunch.EncodeLaunchContext(record)
		if err != nil {
			t.Fatal(err)
		}
	}
	intent.Inputs.Context = invalidContextReferenceFixture(t, journal, kind, manifest, chunks)
	startupfixture.RefreshIntentDigest(t, &intent)
	if created, putErr := journal.putIntent(t.Context(), lease, intent); created || putErr == nil {
		t.Fatalf("invalid %s context accepted: %v %v", kind, created, putErr)
	}
	if _, err = journal.readIntent(t.Context(), 1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid context created intent: %v", err)
	}
}

func TestContextChunkPrefixCollisionPreservesWinner(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	manifest, _, err := infralaunch.EncodeLaunchContext(record)
	if err != nil {
		t.Fatal(err)
	}
	name, err := recordpath.ContextChunkName(manifest.Head)
	if err != nil {
		t.Fatal(err)
	}
	winner := infralaunch.Chunk{Protocol: infraprotocol.RecordProtocolVersion, Data: []byte("different winner")}
	if _, err = publishContextRecord(t.Context(), journal, name, winner); err != nil {
		t.Fatal(err)
	}
	before, err := controlrecord.MarshalCanonical(winner)
	if err != nil {
		t.Fatal(err)
	}
	reference, created, err := journal.stageContext(t.Context(), record)
	if created || !errors.Is(err, task.ErrEvidenceFault) || reference != (infralaunch.LaunchContextReference{}) {
		t.Fatalf("prefix collision accepted: %v %v", created, err)
	}
	after, err := os.ReadFile(filepath.Join(journal.pin.Root(), "infrastructure", name))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("collision winner replaced: %v", err)
	}
	digest, err := infraprotocol.Digest(controlrecord.MarshalCanonical(manifest))
	if err != nil {
		t.Fatal(err)
	}
	manifestName, err := recordpath.ContextName(infralaunch.LaunchContextReference{SHA256: digest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(filepath.Join(journal.pin.Root(), "infrastructure", manifestName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("collision published manifest: %v", err)
	}
}

func TestContextCancellationAndClosedRefusal(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	reference, _, err := journal.stageContext(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	reader := contextPassiveReader(t, journal)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err = journal.stageContext(ctx, record); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stage: %v", err)
	}
	if _, err = journal.readContext(ctx, reference); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled active read: %v", err)
	}
	if _, err = contextread.Passive(ctx, reader, reference); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled passive read: %v", err)
	}
	if err = journal.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err = journal.stageContext(t.Context(), record); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed stage: %v", err)
	}
	if _, err = journal.readContext(t.Context(), reference); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed read: %v", err)
	}
}

func TestContextZeroChunkManifestRoundTripsStorage(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	record.ControlEnvironment, record.MaintenanceEnvironment = []string{}, []string{}
	reference, _, err := journal.stageContext(t.Context(), record)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := journal.readContext(t.Context(), reference)
	if err != nil || restored.ControlEnvironment == nil || restored.MaintenanceEnvironment == nil || len(restored.ControlEnvironment) != 0 || len(restored.MaintenanceEnvironment) != 0 {
		t.Fatalf("zero-chunk active read: %v", err)
	}
	restored, err = contextread.Passive(t.Context(), contextPassiveReader(t, journal), reference)
	if err != nil || restored.ControlEnvironment == nil || restored.MaintenanceEnvironment == nil {
		t.Fatalf("zero-chunk passive read: %v", err)
	}
}

func TestContextPayloadRequiresExactRoleTerminators(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	record.ControlEnvironment, record.MaintenanceEnvironment = []string{"X=1"}, []string{"Y=2"}
	manifest, chunks, err := infralaunch.EncodeLaunchContext(record)
	if err != nil {
		t.Fatal(err)
	}
	// The total and all chunk identities remain valid; only the declared role
	// boundary is moved inside an entry, which must not become another scope.
	manifest.ControlBytes--
	manifest.MaintenanceBytes++
	reference := writeChunkedContextFixture(t, journal, manifest, chunks)
	requireContextBothReadersRefuse(t, journal, reference, "")
}

func TestContextStageRechecksRootDuringPublication(t *testing.T) {
	journal, _ := journalFixture(t)
	record := contextForJournal(t, journal)
	root := journal.pin.Root()
	publicationfixture.ReplaceRoot(t, journal.store, root)
	reference, created, err := journal.stageContext(t.Context(), record)
	if created || !errors.Is(err, taskfault.ErrIdentityMismatch) || reference != (infralaunch.LaunchContextReference{}) {
		t.Fatalf("root changed during chunk publication: %v %v", created, err)
	}
	digest, err := record.Digest()
	if err != nil {
		t.Fatal(err)
	}
	name, err := recordpath.ContextName(infralaunch.LaunchContextReference{SHA256: digest})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Lstat(filepath.Join(root+"-retained", "infrastructure", name)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("root replacement published manifest: %v", err)
	}
}

func invalidContextReferenceFixture(t *testing.T, journal *intentJournal, kind string, manifest infralaunch.Manifest, chunks []infralaunch.Chunk) infralaunch.LaunchContextReference {
	t.Helper()
	if kind == "missing" {
		return infralaunch.LaunchContextReference{SHA256: taskdigest.ComputeSHA256([]byte("missing"))}
	}
	reference := writeChunkedContextFixture(t, journal, manifest, chunks)
	if kind == "incomplete" {
		chunkfixture.RemoveHead(t, journal.pin.Root(), manifest.Head)
	}
	return reference
}

func TestContextManifestInvalidCountsRefuseBeforeChunkIO(t *testing.T) {
	journal, _ := journalFixture(t)
	manifest, _, err := infralaunch.EncodeLaunchContext(contextForJournal(t, journal))
	if err != nil {
		t.Fatal(err)
	}
	for _, counts := range [][2]int64{{-1, 0}, {0, -1}, {1<<63 - 1, 1}, {1, 1<<63 - 1}} {
		changed := manifest
		changed.ControlBytes, changed.MaintenanceBytes = counts[0], counts[1]
		digest, digestErr := infraprotocol.Digest(controlrecord.MarshalCanonical(changed))
		if digestErr != nil {
			t.Fatal(digestErr)
		}
		reader := contextreadfixture.ManifestOnly(changed)
		_, readErr := contextread.ReadContextRecords(t.Context(), reader, infralaunch.LaunchContextReference{SHA256: digest}, journal.pin)
		if !errors.Is(readErr, infraorigin.ErrIdentity) || reader.Reads() != 0 {
			t.Fatalf("invalid counts reached chunk I/O: reads=%d error=%v", reader.Reads(), readErr)
		}
	}
	maximum := int64(int(^uint(0) >> 1))
	manifest.ControlBytes, manifest.MaintenanceBytes = maximum, 0
	if err = manifest.Validate(); err != nil {
		t.Fatalf("native integer representable count refused: %v", err)
	}
}
