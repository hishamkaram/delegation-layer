package infrastructure

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	startupsettlement "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/settlement"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/transactionread"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func settlementIntent(t *testing.T, j *intentJournal, expired bool) infrastartup.StartupIntent {
	t.Helper()
	intent := journalIntent(t, j, 1)
	now := time.Now().UTC()
	intent.AcceptedAt = now.Add(-2 * time.Hour).Format(time.RFC3339Nano)
	intent.Deadline = now.Add(time.Hour).Format(time.RFC3339Nano)
	if expired {
		intent.Deadline = now.Add(-time.Hour).Format(time.RFC3339Nano)
	}
	return intent
}

func TestStartupSettlementExpiredUnassumedIsCreateOnce(t *testing.T) {
	j, lease := journalFixture(t)
	intent := settlementIntent(t, j, true)
	requireJournalPut(t, j, lease, intent)
	reference := startupfixture.SettlementReference(t, intent)
	record, created, err := j.settleStartup(t.Context(), lease, reference)
	if err != nil || !created || record.Reason != startupsettlement.UnassumedExpired {
		t.Fatalf("settlement created=%t reason=%s err=%v", created, record.Reason, err)
	}
	replay, recreated, err := j.settleStartup(t.Context(), lease, reference)
	if err != nil || recreated || replay != record {
		t.Fatalf("retry changed settlement: created=%t err=%v", recreated, err)
	}
	stored, err := j.readSettlement(t.Context(), reference)
	if err != nil || stored != record {
		t.Fatalf("history: %v", err)
	}
	if err = j.reobserveSettlement(t.Context(), reference, j.bootID); err != nil {
		t.Fatalf("ordinary history lost settled startup: %v", err)
	}
}

func TestStartupSettlementRefusesUnexpiredOrLiveAssumption(t *testing.T) {
	for _, assumed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unassumed", true: "assumed live"}[assumed], func(t *testing.T) {
			j, lease := journalFixture(t)
			intent := settlementIntent(t, j, false)
			requireJournalPut(t, j, lease, intent)
			if assumed {
				assumption, _ := evidenceForIntent(t, intent)
				if _, err := j.putAssumption(t.Context(), lease, assumption); err != nil {
					t.Fatal(err)
				}
			}
			_, created, err := j.settleStartup(t.Context(), lease, startupfixture.SettlementReference(t, intent))
			if err == nil || created {
				t.Fatalf("unsafe settlement created=%t err=%v", created, err)
			}
			requireNoSettlement(t, j, intent.Sequence)
		})
	}
}

// This finite native child is joined before any store/fixture cleanup. Its
// recorded incarnation, not an invented PID or token, supplies absent evidence.
func TestStartupSettlementAssumedNativeChildAbsent(t *testing.T) {
	requireComponentEntryTestHost(t)
	j, lease := journalFixture(t)
	intent := settlementIntent(t, j, true)
	requireJournalPut(t, j, lease, intent)
	childPath, err := exec.LookPath("true")
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(childPath)
	waited := false
	t.Cleanup(func() {
		if !waited {
			if waitErr := command.Wait(); waitErr != nil {
				t.Errorf("join finite child: %v", waitErr)
			}
		}
	})
	if err = command.Start(); err != nil {
		waited = true
		t.Fatal(err)
	}
	child, observeErr := processwatch.ObserveStartedProcess(command.Process.Pid)
	waitErr := command.Wait()
	waited = true
	if observeErr != nil || waitErr != nil {
		t.Fatalf("native child observe=%v wait=%v", observeErr, waitErr)
	}
	assumption, publication := evidenceForIntent(t, intent)
	assumption.Process = infrastartup.ProcessIdentity{PID: child.PID(), StartToken: child.StartToken()}
	publication.AssumptionSHA256, err = assumption.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	writeOwnerEvidenceFixture(t, j, recordpath.AssumptionName(1), assumption)
	writeOwnerEvidenceFixture(t, j, recordpath.PublicationName(1), publication)
	record, created, err := j.settleStartup(t.Context(), lease, assumption.Startup)
	if err != nil || !created || record.Reason != startupsettlement.AssumedAbsent || record.PublicationSHA256 == "" {
		t.Fatalf("absent child settlement: created=%t record=%+v err=%v", created, record, err)
	}
}

func TestStartupSettlementPreviousBootDoesNotProbeOldPID(t *testing.T) {
	j, lease := journalFixture(t)
	intent := settlementIntent(t, j, false)
	intent.Inputs.BootID = startupfixture.OtherStableBoot(t, j.bootID)
	intent.Inputs.RootInode++
	startupfixture.RefreshIntentDigest(t, &intent)
	putHistoricalFixture(t, j, intent)
	assumption, _ := evidenceForIntent(t, intent)
	writeOwnerEvidenceFixture(t, j, recordpath.AssumptionName(1), assumption)
	record, created, err := j.settleStartup(t.Context(), lease, assumption.Startup)
	if err != nil || !created || record.Reason != startupsettlement.PreviousBoot {
		t.Fatalf("previous boot settlement: created=%t err=%v", created, err)
	}
	calls := 0
	reason, err := startupsettlement.Observe(intent, &assumption, j.bootID, time.Now(), func(processidentity.ProcessRef) (bool, error) {
		calls++
		return false, errors.New("old PID must not be observed")
	})
	if err != nil || reason != startupsettlement.PreviousBoot || calls != 0 {
		t.Fatalf("previous boot probe count=%d reason=%s err=%v", calls, reason, err)
	}
	history, err := j.readSettlement(t.Context(), assumption.Startup)
	if err != nil || history != record {
		t.Fatalf("historical read: %v", err)
	}
}

func TestStartupSettlementRejectsBadEvidence(t *testing.T) {
	for _, fault := range []string{"malformed assumption name", "malformed settlement name", "orphan assumption", "orphan publication", "publication without assumption", "malformed assumption", "malformed publication", "wrong publication digest", "wrong assumption reference", "same boot wrong native", "not latest", "corrupt settlement", "conflicting settlement"} {
		t.Run(fault, func(t *testing.T) {
			j, lease := journalFixture(t)
			intent := settlementIntent(t, j, true)
			if fault == "same boot wrong native" {
				intent.Inputs.RootInode++
				startupfixture.RefreshIntentDigest(t, &intent)
				putHistoricalFixture(t, j, intent)
			} else {
				requireJournalPut(t, j, lease, intent)
			}
			reference := startupfixture.SettlementReference(t, intent)
			corruptSettlementFixture(t, j, lease, intent, fault)
			_, created, err := j.settleStartup(t.Context(), lease, reference)
			if err == nil || created {
				t.Fatalf("bad evidence accepted: created=%t err=%v", created, err)
			}
			if fault == "wrong publication digest" && !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("publication binding fault lost: %v", err)
			}
		})
	}
}

func corruptSettlementFixture(t *testing.T, j *intentJournal, lease *Lease, intent infrastartup.StartupIntent, fault string) {
	t.Helper()
	assumption, publication := evidenceForIntent(t, intent)
	switch fault {
	case "malformed assumption name":
		writeOwnerEvidenceFixture(t, j, "assumption-1.json", assumption)
	case "malformed settlement name":
		writeSettlementFixtureBytes(t, j, "settlement-1.json", []byte("{}"))
	case "orphan assumption":
		writeOwnerEvidenceFixture(t, j, recordpath.AssumptionName(2), assumption)
	case "orphan publication":
		writeOwnerEvidenceFixture(t, j, recordpath.PublicationName(2), publication)
	case "publication without assumption":
		writeOwnerEvidenceFixture(t, j, recordpath.PublicationName(1), publication)
	case "malformed assumption":
		writeSettlementFixtureBytes(t, j, recordpath.AssumptionName(1), []byte("{"))
	case "malformed publication":
		writeOwnerEvidenceFixture(t, j, recordpath.AssumptionName(1), assumption)
		writeSettlementFixtureBytes(t, j, recordpath.PublicationName(1), []byte("{"))
	case "wrong publication digest":
		publication.AssumptionSHA256 = taskdigest.ComputeSHA256([]byte("wrong assumption bytes"))
		writeOwnerEvidenceFixture(t, j, recordpath.AssumptionName(1), assumption)
		writeOwnerEvidenceFixture(t, j, recordpath.PublicationName(1), publication)
	case "wrong assumption reference":
		assumption.Startup.IntentSHA256 = taskdigest.ComputeSHA256([]byte("wrong intent"))
		writeOwnerEvidenceFixture(t, j, recordpath.AssumptionName(1), assumption)
	case "not latest":
		next := settlementIntent(t, j, true)
		next.Sequence = 2
		next.Epoch = "11111111111111111111111111111111"
		requireJournalPut(t, j, lease, next)
	case "corrupt settlement":
		writeSettlementFixtureBytes(t, j, recordpath.SettlementName(1), []byte("{"))
	case "conflicting settlement":
		record := startupsettlement.Record{Protocol: infraprotocol.RecordProtocolVersion, Startup: assumption.Startup, AssumptionSHA256: taskdigest.ComputeSHA256([]byte("absent evidence")), ObservedBootID: j.bootID, SettledAt: time.Now().UTC().Format(time.RFC3339Nano), Reason: startupsettlement.AssumedAbsent}
		err := j.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
			_, putErr := tx.Put(recordpath.SettlementName(1), record)
			return putErr
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestStartupSettlementRejectsWrongLeaseCancellationAndClosed(t *testing.T) {
	j, lease := journalFixture(t)
	intent := settlementIntent(t, j, true)
	requireJournalPut(t, j, lease, intent)
	reference := startupfixture.SettlementReference(t, intent)
	_, otherLease := journalFixture(t)
	if _, created, err := j.settleStartup(t.Context(), otherLease, reference); err == nil || created {
		t.Fatal("foreign lease accepted")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, created, err := j.settleStartup(canceled, lease, reference); !errors.Is(err, context.Canceled) || created {
		t.Fatalf("canceled settlement: %v", err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	if _, created, err := j.settleStartup(t.Context(), lease, reference); err == nil || created {
		t.Fatal("closed lease accepted")
	}
	requireNoSettlement(t, j, 1)
}

func requireNoSettlement(t *testing.T, j *intentJournal, sequence uint64) {
	t.Helper()
	var record startupsettlement.Record
	if err := readControlRecord(j.control, recordpath.SettlementName(sequence), &record); !task.RecordAbsent(err) {
		t.Fatalf("unexpected settlement record: %v", err)
	}
}

func writeSettlementFixtureBytes(t *testing.T, j *intentJournal, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(j.pin.Root(), "infrastructure", name), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestStartupSettlementConcurrentRetryHasOneWinner(t *testing.T) {
	j, lease := journalFixture(t)
	intent := settlementIntent(t, j, true)
	requireJournalPut(t, j, lease, intent)
	reference := startupfixture.SettlementReference(t, intent)
	type outcome struct {
		record  startupsettlement.Record
		created bool
		err     error
	}
	results := make(chan outcome, 2)
	for range 2 {
		go func() {
			record, created, err := j.settleStartup(t.Context(), lease, reference)
			results <- outcome{record, created, err}
		}()
	}
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.created == second.created || first.record != second.record {
		t.Fatalf("concurrent settlement: first=%+v second=%+v", first, second)
	}
}

func TestStartupSettlementRootReplacementRetainsOriginal(t *testing.T) {
	j, lease := journalFixture(t)
	intent := settlementIntent(t, j, true)
	requireJournalPut(t, j, lease, intent)
	root := j.pin.Root()
	moved := root + "-settlement-original"
	rootData, err := os.ReadFile(filepath.Join(root, "root.json"))
	if err != nil {
		t.Fatal(err)
	}
	renamed := false
	replacement := false
	t.Cleanup(func() {
		if replacement {
			if removeErr := os.RemoveAll(root); removeErr != nil {
				t.Errorf("remove owned replacement: %v", removeErr)
				return
			}
		}
		if renamed {
			if restoreErr := os.Rename(moved, root); restoreErr != nil {
				t.Errorf("restore original root: %v", restoreErr)
			}
		}
	})
	if err = os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	renamed = true
	if err = os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	replacement = true
	if err = os.WriteFile(filepath.Join(root, "root.json"), rootData, 0o600); err != nil {
		t.Fatal(err)
	}
	_, created, err := j.settleStartup(t.Context(), lease, startupfixture.SettlementReference(t, intent))
	if err == nil || created {
		t.Fatalf("replacement accepted: created=%t err=%v", created, err)
	}
	for _, directory := range []string{root, moved} {
		if _, statErr := os.Lstat(filepath.Join(directory, "infrastructure", recordpath.SettlementName(1))); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("replacement attempt wrote settlement: %v", statErr)
		}
	}
}

// These readers model a named immutable record disappearing after enumeration;
// they delegate all other I/O to the actual rooted production journal.
type missingSettlementEvidenceReader struct {
	startupread.OwnerReader
	missing string
	fault   error
}

func (r missingSettlementEvidenceReader) ReadAssumption(ctx context.Context, name string) (infrastartup.StartupAssumption, error) {
	if r.missing == "assumption" {
		return infrastartup.StartupAssumption{}, r.fault
	}
	return r.OwnerReader.ReadAssumption(ctx, name)
}

func (r missingSettlementEvidenceReader) ReadPublication(ctx context.Context, name string) (infrastartup.OwnerPublication, error) {
	if r.missing == "publication" {
		return infrastartup.OwnerPublication{}, r.fault
	}
	return r.OwnerReader.ReadPublication(ctx, name)
}

func TestStartupSettlementListedEvidenceMissingIsFault(t *testing.T) {
	for _, kind := range []string{"assumption", "publication"} {
		t.Run(kind, func(t *testing.T) {
			fixture := ownerJournal(t)
			writeOwnerEvidenceFixture(t, fixture.journal, recordpath.AssumptionName(1), fixture.assumption)
			if kind == "publication" {
				writeOwnerEvidenceFixture(t, fixture.journal, recordpath.PublicationName(1), fixture.publication)
			}
			journalRecords(t, fixture.journal, func(_ *taskdir.ControlTransaction, real transactionread.Reader) {
				reader := missingSettlementEvidenceReader{OwnerReader: real, missing: kind, fault: os.ErrNotExist}
				_, err := startupsettlement.ValidateInventory(t.Context(), reader, fixture.journal.pin, fixture.assumption.Startup)
				if !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrNotExist) || task.RecordAbsent(err) {
					t.Fatalf("listed missing evidence treated as absence: %v", err)
				}
				reader.fault = errors.Join(os.ErrNotExist, context.Canceled)
				_, err = startupsettlement.ValidateInventory(t.Context(), reader, fixture.journal.pin, fixture.assumption.Startup)
				if !errors.Is(err, context.Canceled) || !errors.Is(err, task.ErrEvidenceFault) || task.RecordAbsent(err) {
					t.Fatalf("joined context fault lost: %v", err)
				}
			})
		})
	}
}

// advancingEvidenceReader models a passive reader beside a healthy start: the
// owner writes its records right after the reader's first evidence read.
type advancingEvidenceReader struct {
	startupread.OwnerReader
	advance func()
}

func (r *advancingEvidenceReader) ReadAssumption(ctx context.Context, name string) (infrastartup.StartupAssumption, error) {
	record, err := r.OwnerReader.ReadAssumption(ctx, name)
	r.advanceOnce()
	return record, err
}

func (r *advancingEvidenceReader) ReadPublication(ctx context.Context, name string) (infrastartup.OwnerPublication, error) {
	record, err := r.OwnerReader.ReadPublication(ctx, name)
	r.advanceOnce()
	return record, err
}

func (r *advancingEvidenceReader) advanceOnce() {
	if advance := r.advance; advance != nil {
		r.advance = nil
		advance()
	}
}

func TestStartupEvidenceReadBesideAdvancingOwnerIsNoFault(t *testing.T) {
	fixture := ownerJournal(t)
	reader := &advancingEvidenceReader{OwnerReader: startupread.Passive(passiveJournalStore(t, fixture.journal)), advance: func() {
		writeOwnerEvidenceFixture(t, fixture.journal, recordpath.AssumptionName(1), fixture.assumption)
		writeOwnerEvidenceFixture(t, fixture.journal, recordpath.PublicationName(1), fixture.publication)
	}}
	if _, err := startupsettlement.Load(t.Context(), reader, fixture.journal.pin, fixture.assumption.Startup); err != nil {
		t.Fatalf("a healthy start was reported as damaged evidence: %v", err)
	}
	evidence, err := startupsettlement.Load(t.Context(), reader, fixture.journal.pin, fixture.assumption.Startup)
	if err != nil || evidence.Assumption == nil || evidence.Publication == nil {
		t.Fatalf("settled records were not read back: %+v %v", evidence, err)
	}
}

func passiveJournalStore(t *testing.T, journal *intentJournal) *taskdir.ReadOnlyStore {
	t.Helper()
	store, err := taskdir.OpenReadOnlyStoreContext(t.Context(), journal.pin.Root(), predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return store
}

func TestStartupSettlementMissingIntentAndBadReference(t *testing.T) {
	j, lease := journalFixture(t)
	if _, created, err := j.settleStartup(t.Context(), lease, infrastartup.StartupReference{}); err == nil || created || task.RecordAbsent(err) {
		t.Fatalf("invalid reference misclassified: %v", err)
	}
	intent := settlementIntent(t, j, true)
	reference := startupfixture.SettlementReference(t, intent)
	if _, created, err := j.settleStartup(t.Context(), lease, reference); !task.RecordAbsent(err) || created {
		t.Fatalf("missing intent: %v", err)
	}
	requireJournalPut(t, j, lease, intent)
	reference.IntentSHA256 = taskdigest.ComputeSHA256([]byte("wrong intent bytes"))
	if _, created, err := j.settleStartup(t.Context(), lease, reference); err == nil || created {
		t.Fatalf("wrong full intent digest accepted: %v", err)
	}
	requireNoSettlement(t, j, 1)
}

func TestStartupSettlementReplayStillRefusesLiveIncarnation(t *testing.T) {
	fixture := ownerJournal(t)
	requireAssumptionPut(t, fixture)
	digest, err := fixture.assumption.Digest(fixture.intent)
	if err != nil {
		t.Fatal(err)
	}
	record := startupsettlement.Record{Protocol: infraprotocol.RecordProtocolVersion, Startup: fixture.assumption.Startup, AssumptionSHA256: digest, ObservedBootID: fixture.journal.bootID, SettledAt: time.Now().UTC().Format(time.RFC3339Nano), Reason: startupsettlement.AssumedAbsent}
	// A corrupt but structurally valid claim is historical data, not proof of
	// native absence. Only the actual settlement writer may observe that fact.
	err = fixture.journal.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(recordpath.SettlementName(1), record)
		return putErr
	})
	if err != nil {
		t.Fatal(err)
	}
	data, err := fixture.journal.readSettlement(t.Context(), record.Startup)
	if err != nil || data != record {
		t.Fatalf("historical data reader performed native policy: %v", err)
	}
	_, created, err := fixture.journal.settleStartup(t.Context(), fixture.lease, record.Startup)
	if err == nil || created {
		t.Fatalf("existing claim replaced live native evidence: created=%t err=%v", created, err)
	}
	if err = fixture.journal.reobserveSettlement(t.Context(), record.Startup, fixture.journal.bootID); err == nil {
		t.Fatal("ordinary history treated a live incarnation as settled")
	}
	data, err = fixture.journal.readSettlement(t.Context(), record.Startup)
	if err != nil || data != record {
		t.Fatalf("refusal changed immutable record: %v", err)
	}
}

func TestStartupSettlementMalformedDarwinAssumptionIsNotAbsence(t *testing.T) {
	j, lease := journalFixture(t)
	intent := settlementIntent(t, j, true)
	requireJournalPut(t, j, lease, intent)
	assumption, _ := evidenceForIntent(t, intent)
	assumption.Process.StartToken = "darwin-v2:10:20:x"
	// Inject a canonical, structurally corrupt historical record through the
	// underlying store. The journal writer correctly rejects this malformed ref.
	if err := j.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(recordpath.AssumptionName(intent.Sequence), assumption)
		return putErr
	}); err != nil {
		t.Fatal(err)
	}
	_, created, err := j.settleStartup(t.Context(), lease, startupfixture.SettlementReference(t, intent))
	if !errors.Is(err, scopeerr.ErrInvalidLaunchRef) || created {
		t.Fatalf("corrupt incarnation became absence proof: created=%t err=%v", created, err)
	}
	requireNoSettlement(t, j, intent.Sequence)
}

// A settlement is returned only once its transaction, final proof included,
// succeeds: neither a fresh observation nor an existing replay escapes an
// unproven journal, and a retry after the proof answers normally.
func TestStartupSettlementReturnsNothingOverAnUnprovenJournal(t *testing.T) {
	t.Run("create", func(t *testing.T) { requireSettlementProvenBeforeAnswer(t, false) })
	t.Run("replay", func(t *testing.T) { requireSettlementProvenBeforeAnswer(t, true) })
}

func requireSettlementProvenBeforeAnswer(t *testing.T, existing bool) {
	t.Helper()
	j, lease := journalFixture(t)
	intent := settlementIntent(t, j, true)
	requireJournalPut(t, j, lease, intent)
	reference := startupfixture.SettlementReference(t, intent)
	if existing {
		if _, _, err := j.settleStartup(t.Context(), lease, reference); err != nil {
			t.Fatal(err)
		}
	}
	withUnprovenJournal(j, func() {
		for range 2 {
			record, created, err := j.settleStartup(t.Context(), lease, reference)
			requireUnproven(t, "startup settlement", err)
			if created || record != (startupsettlement.Record{}) {
				t.Fatalf("settlement answered over an unproven journal: created=%t reason=%q", created, record.Reason)
			}
		}
	})
	if !existing {
		requireNoSettlement(t, j, intent.Sequence)
	}
	record, created, err := j.settleStartup(t.Context(), lease, reference)
	if err != nil || created == existing || record.Reason != startupsettlement.UnassumedExpired {
		t.Fatalf("settlement after the proof: created=%t reason=%q err=%v", created, record.Reason, err)
	}
}

func TestSettlementReobservationKeepsCancellationOverAFailedProof(t *testing.T) {
	for _, tc := range proofOutcomes {
		t.Run(tc.name, func(t *testing.T) {
			f := waitHistoryFixtureWithSecond(t, false, true)
			ctx := canceledContext(t)
			err := unprovenHistoryResult(t, f, tc.failProof, func(tx *taskdir.ControlTransaction, reader startupread.OwnerReader, pin taskdir.RootPin) error {
				first, err := startupread.ReadPinnedIntent(ctx, reader, pin, 1)
				if err != nil {
					return err
				}
				reference, err := infrastartup.ReferenceStartup(first)
				if err != nil {
					return err
				}
				return startupsettlement.ReobserveSettlement(ctx, transactionread.Borrow(tx), reader, pin, reference, f.entry.journal.bootID)
			})
			requireCancellationKept(t, err, tc.failProof)
		})
	}
}

// cancelInFunction reports cancellation to the context checks the named
// function makes itself once it has made passes of them, modelling a
// cancellation that arrives just before one particular check.
type cancelInFunction struct {
	context.Context
	function string
	passes   int
	checks   *int
}

func cancelAtCheck(ctx context.Context, function string, passes int) cancelInFunction {
	return cancelInFunction{Context: ctx, function: function, passes: passes, checks: new(int)}
}

func (c cancelInFunction) Err() error {
	callers := make([]uintptr, 1)
	if runtime.Callers(2, callers) == 1 {
		caller, _ := runtime.CallersFrames(callers).Next()
		if strings.HasSuffix(caller.Function, c.function) {
			*c.checks++
			if *c.checks > c.passes {
				return context.Canceled
			}
		}
	}
	return c.Context.Err()
}

// expiredUnassumedJournal holds one expired unassumed attempt, ready to be
// settled.
func expiredUnassumedJournal(t *testing.T) (*intentJournal, *Lease, infrastartup.StartupReference) {
	t.Helper()
	journal, lease := journalFixture(t)
	intent := journalIntent(t, journal, 1)
	now := time.Now().UTC()
	intent.AcceptedAt = now.Add(-2 * time.Second).Format(time.RFC3339Nano)
	intent.Deadline = now.Add(-time.Second).Format(time.RFC3339Nano)
	startupfixture.RefreshIntentDigest(t, &intent)
	requireJournalPut(t, journal, lease, intent)
	reference, err := infrastartup.ReferenceStartup(intent)
	if err != nil {
		t.Fatal(err)
	}
	return journal, lease, reference
}

// newSettlementResult settles the attempt in one lease transaction, with the
// context settle derives from the test's, after before runs inside it, and
// requires that no settlement was written.
func newSettlementResult(t *testing.T, settle func(context.Context) context.Context, failProof bool, before func(*intentJournal)) error {
	t.Helper()
	journal, lease, reference := expiredUnassumedJournal(t)
	live := t.Context()
	ctx := settle(live)
	err := unprovenJournalResult(t, journal, failProof, func() error {
		return journal.withLeaseTransaction(live, lease, func(tx *taskdir.ControlTransaction) error {
			before(journal)
			_, settleErr := journal.settleStartupRecord(ctx, tx, reference)
			return settleErr
		})
	})
	if _, statErr := os.Stat(filepath.Join(journal.store.Root, "infrastructure", recordpath.SettlementName(1))); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("an unsettled attempt was written: %v", statErr)
	}
	return err
}

func TestNewSettlementKeepsLateCancellationOverAFailedProof(t *testing.T) {
	for _, tc := range proofOutcomes {
		t.Run(tc.name, func(t *testing.T) {
			// The attempt is observed and about to be settled when the
			// cancellation arrives, with its reads still unproven.
			settle := func(live context.Context) context.Context {
				return cancelAtCheck(live, ".(*intentJournal).settleStartupRecord", 0)
			}
			requireCancellationKept(t, newSettlementResult(t, settle, tc.failProof, func(*intentJournal) {}), tc.failProof)
		})
	}
}

func TestNewSettlementKeepsRootPinCancellationOverAFailedProof(t *testing.T) {
	for _, tc := range proofOutcomes {
		t.Run(tc.name, func(t *testing.T) {
			// The root recheck before the settlement's write is canceled inside
			// its pin, after the pin's own entry check.
			settle := func(live context.Context) context.Context { return cancelAtCheck(live, ".(*Store).PinRootContext", 1) }
			requireCancellationKept(t, newSettlementResult(t, settle, tc.failProof, func(*intentJournal) {}), tc.failProof)
		})
	}
}

// A replaced root is a verdict about the evidence, so over a failed proof it
// is withheld, unlike a native pin fault.
func TestNewSettlementWithholdsRootIdentityOverAFailedProof(t *testing.T) {
	for _, tc := range proofOutcomes {
		t.Run(tc.name, func(t *testing.T) {
			unchanged := func(live context.Context) context.Context { return live }
			err := newSettlementResult(t, unchanged, tc.failProof, replaceJournalRoot(t))
			if tc.failProof {
				if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
					t.Fatalf("root identity over a failed proof = %v; want uncertain durability alone", err)
				}
				return
			}
			if !prooferr.DecisionIs(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("root identity over a proven journal = %v; want the identity mismatch", err)
			}
		})
	}
}

// replaceJournalRoot returns a step that moves the journal's root aside and
// puts a fresh directory at its pathname; cleanup restores the original.
func replaceJournalRoot(t *testing.T) func(*intentJournal) {
	t.Helper()
	return func(journal *intentJournal) {
		root := journal.store.Root
		aside := root + ".replaced"
		if err := os.Rename(root, aside); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(root, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Remove(root); err != nil {
				t.Error(err)
			}
			if err := os.Rename(aside, root); err != nil {
				t.Error(err)
			}
		})
	}
}

// cancelAfterFirstCheck lets the first cancellation check pass and reports
// cancellation to every later one, so a reader is canceled during its read.
type cancelAfterFirstCheck struct {
	context.Context
	checks *int
}

func (c cancelAfterFirstCheck) Err() error {
	*c.checks++
	if *c.checks > 1 {
		return context.Canceled
	}
	return c.Context.Err()
}

// recordReaderCalls names each transaction reader method with one call on
// records the fixture holds.
var recordReaderCalls = []struct {
	name string
	call func(context.Context, transactionread.Reader) error
}{
	{"names", func(ctx context.Context, r transactionread.Reader) error { _, err := r.Names(ctx); return err }},
	{"read", func(ctx context.Context, r transactionread.Reader) error {
		_, err := r.ReadIntent(ctx, recordpath.IntentName(1))
		return err
	}},
	{"assumption", func(ctx context.Context, r transactionread.Reader) error {
		_, err := r.ReadAssumption(ctx, recordpath.AssumptionName(1))
		return err
	}},
	{"publication", func(ctx context.Context, r transactionread.Reader) error {
		_, err := r.ReadPublication(ctx, recordpath.PublicationName(1))
		return err
	}},
}

// publishedOwnerJournal holds one live attempt with its assumption and
// publication, so every reader method has a record to read.
func publishedOwnerJournal(t *testing.T) *intentJournal {
	t.Helper()
	fixture := ownerJournal(t)
	if created, err := fixture.journal.putAssumption(t.Context(), fixture.lease, fixture.assumption); err != nil || !created {
		t.Fatalf("assumption fixture: created=%t err=%v", created, err)
	}
	if created, err := fixture.journal.putPublication(t.Context(), fixture.lease, fixture.publication); err != nil || !created {
		t.Fatalf("publication fixture: created=%t err=%v", created, err)
	}
	return fixture.journal
}

// readerCancellationResult reads the intent, leaving it unproven, then makes
// call with a context canceled before (entry) or during (tail) its read.
func readerCancellationResult(t *testing.T, failProof, tail bool, call func(context.Context, transactionread.Reader) error) error {
	t.Helper()
	j := publishedOwnerJournal(t)
	live := t.Context()
	canceled := canceledContext(t)
	if tail {
		canceled = cancelAfterFirstCheck{Context: live, checks: new(int)}
	}
	return unprovenJournalResult(t, j, failProof, func() error {
		return j.withRecords(live, func(_ *taskdir.ControlTransaction, reader transactionread.Reader) error {
			if _, readErr := reader.ReadIntent(live, recordpath.IntentName(1)); readErr != nil {
				return readErr
			}
			return call(canceled, reader)
		})
	})
}

func TestRecordReaderKeepsCancellationOverAFailedProof(t *testing.T) {
	for _, reader := range recordReaderCalls {
		for _, stage := range []struct {
			name string
			tail bool
		}{{"entry", false}, {"tail", true}} {
			for _, tc := range proofOutcomes {
				t.Run(reader.name+"/"+stage.name+"/"+tc.name, func(t *testing.T) {
					err := readerCancellationResult(t, tc.failProof, stage.tail, reader.call)
					requireCancellationKept(t, err, tc.failProof)
				})
			}
		}
	}
}
