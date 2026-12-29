package permission

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/reading"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/symbol"
	"github.com/hishamkaram/delegation-layer/internal/architecture/layer"
)

// Restriction confines references to its objects to their owners. A caller
// must reference an object, and a mark owner must call its registered mark.
type Restriction struct {
	Rule     string
	Objects  []string
	Why      string
	Packages []string
	Tests    bool
	Callers  []Caller
}

// Caller is one function allowed to reference a restricted object. With
// callback set it may not invoke the object itself: the reference must sit
// inside a function literal or be a method value handed on, so only the
// owner that runs the callback decides when it runs (a final-consume step).
type Caller struct {
	Fn       string
	Callback bool
}

func callers(fns ...string) []Caller {
	result := make([]Caller, len(fns))
	for i, fn := range fns {
		result[i] = Caller{Fn: fn}
	}
	return result
}

// Allows reports whether a reference from fn in pkg is permitted, and the
// registered caller that permits it ("" for a package or test permission).
func (r Restriction) Allows(pkg, fn string, deferred bool) (string, bool) {
	if slices.Contains(r.Packages, pkg) || r.Tests && layer.Fixture(pkg) {
		return "", true
	}
	for _, c := range r.Callers {
		if c.Fn == fn && (!c.Callback || deferred) {
			return c.Fn, true
		}
	}
	return "", false
}

func Restrictions() []Restriction {
	return append(append(proofRestrictions(), authorityRestrictions()...), admissionRestrictions()...)
}

// proofRestrictions: proof fake proofs and independent-fault marks.
func proofRestrictions() []Restriction {
	return []Restriction{
		{
			Rule: "proof/durable-for-test", Objects: []string{symbol.TaskdirPkg + "DurableForTest"},
			Why: "a fake proof is for test record stores only", Tests: true,
		},
		{
			Rule: "proof/independent-mark", Objects: []string{symbol.Transaction + "Independent"},
			Why: "a fault survives a failed proof only where its owner marks it independent of the records read",
			// The record store's one raw mark is IndependentNative's own body,
			// reached only when every cause is native; every other store mark
			// goes through IndependentNative.
			//
			// readAdmissionRecords: an unreadable or unproven send marker
			// leaves an earlier send unknown rather than absent, whatever the
			// marker says, so ErrAcceptanceUnknown survives a failed proof and
			// the caller reconciles instead of admitting again; marked at
			// those two branches only (remote/acceptance_unknown_marker_test.go).
			//
			// The payload owners mark a native filesystem fault of an effect
			// outside the journal, raised while a journal read is unproven;
			// absence decided against the records stays unmarked
			// (see external_fault_proof_test.go in collect and snapshot):
			//   - openOwnedDownloadDirectory: opening and observing the
			//     recorded download directory, and its close
			//     (TestDownloadDirectoryFaultSurvivesAFailedOwnerProof);
			//   - snapshotManifest: source I/O and cancellation during
			//     manifest construction, never a validation refusal
			//     (TestSnapshotSourceFaultSurvivesAFailedLayoutProof,
			//     TestSnapshotSizeRefusalRequiresLayoutProof);
			//   - nativeSnapshotFault and LoadSnapshot: opening frozen
			//     snapshot bytes other than their absence, and the root's
			//     close (TestSnapshotOpenFaultSurvivesAFailedManifestProof);
			//   - captureRemoteTransaction: the deferred close of the capture
			//     source and destination roots, after file-record reads that
			//     follow its last proof. A failed proof would discard an
			//     unmarked native close error. The open-fault tests above
			//     do not inject os.Root.Close failures here or at the close
			//     marks in openOwnedDownloadDirectory and LoadSnapshot.
			//
			// The supervisor infrastructure owners mark a native observation or
			// a cancellation raised while a journal read is unproven; neither
			// rests on the records read, and decisions read from the journal
			// stay unmarked:
			//   - nativeproof.Observations.ContextFault records only cancellation
			//     in transaction readers, settlement and custodian traversal.
			//     See TestHistoricalCustodiansKeepLateCancellationOverAFailedProof,
			//     TestAbsentHistoricalCustodianKeepsCancellationOverAFailedProof,
			//     TestSettlementReobservationKeepsCancellationOverAFailedProof and
			//     TestRecordReaderKeepsCancellationOverAFailedProof.
			//   - CurrentBoot and ProcessPresent retain failures of the kernel
			//     observations without marking validation or pending decisions.
			//     Native boot and process queries have no fault-injection seam.
			//
			// The inspection journal owners mark a cancellation or deadline met
			// after a positive read that is still unproven
			// (inspection/operation/independent_fault_test.go):
			//   - readOperationRequestTx: cancellation after reading the request
			//     (TestLoadCancellationSurvivesAFailedRequestProof);
			//   - claimGuardContext: the claim's deadline or cancellation after
			//     reading the existing claim
			//     (TestClaimDeadlineSurvivesAFailedClaimProof).
			Callers: callers(
				"(*internal/taskdir.ControlTransaction).IndependentNative",
				"internal/remote.readAdmissionRecords",
				"internal/remote/payload/collect.openOwnedDownloadDirectory",
				"internal/remote/payload/snapshot.snapshotManifest",
				"internal/remote/payload/snapshot.nativeSnapshotFault",
				"internal/remote/payload/snapshot.LoadSnapshot",
				"internal/remote/payload/capture.captureRemoteTransaction",
				"(internal/supervisor/infrastructure/internal/nativeproof.Observations).ContextFault",
				"(internal/supervisor/infrastructure/internal/nativeproof.Observations).CurrentBoot",
				"(internal/supervisor/infrastructure/internal/nativeproof.Observations).ProcessPresent",
				"internal/inspection/operation.readOperationRequestTx",
				"(*internal/inspection/operation.Operation).claimGuardContext",
			),
		},
		{
			Rule: "proof/independent-mark", Objects: []string{symbol.Transaction + "IndependentNative"},
			Why:      "only a store primitive's native fault survives a failed proof here; its findings stay withheld",
			Packages: []string{"internal/taskdir"},
			// These owners mark a store primitive's own fault with
			// IndependentNative, which leaves the primitive's findings
			// (absence, a refused symlink, ErrIdentityMismatch,
			// ErrEvidenceFault) unmarked. They are absent from the Independent
			// owners above, so a raw Independent in them is a finding:
			// over-marking would let a finding survive a failed proof.
			//   - putIntent: the root recheck after the intent's reads
			//     (TestIntentPublicationKeepsRootPinCancellationOverAFailedProof);
			//   - settleStartupRecord: the cancellation check and the root
			//     recheck before it puts the settlement
			//     (TestNewSettlementKeepsLateCancellationOverAFailedProof,
			//     TestNewSettlementKeepsRootPinCancellationOverAFailedProof,
			//     TestNewSettlementWithholdsRootIdentityOverAFailedProof);
			//   - transactionread.Reader.LaunchContext: the launch-context read fault
			//     (TestLaunchContextReadKeepsCancellationOverAFailedProof,
			//     TestIntentPublicationKeepsContextCancellationOverAFailedProof,
			//     TestLaunchContextReadWithholdsEvidenceFaultOverAFailedProof);
			//   - validateMaintenanceSubjectRootTx: the root pin runs inside the
			//     settlement transaction after positive reads (the saved
			//     disposition in readDispositionTx; the request in
			//     observeFactsTx). Its native fault (cancellation or deadline,
			//     the rooted open/Fstat/close failure, or a non-absent Lstat
			//     failure) decides nothing about those records and survives a
			//     failed proof. IndependentNative leaves the pin's findings
			//     unmarked, so they are withheld beside a failed proof:
			//     ErrIdentityMismatch (a replaced or missing root) and
			//     ErrEvidenceFault (unsafe root metadata)
			//     (TestRootPinCancellationSurvivesAFailedDispositionProof,
			//     TestRootObservationFaultSurvivesAFailedDispositionProof,
			//     TestRootIdentityVerdictIsWithheldBesideAFailedDispositionProof,
			//     TestUnsafeRootVerdictIsWithheldBesideAFailedDispositionProof).
			Callers: callers(
				"(*internal/supervisor/infrastructure.intentJournal).putIntent",
				"(*internal/supervisor/infrastructure.intentJournal).settleStartupRecord",
				"(internal/supervisor/infrastructure/internal/transactionread.Reader).LaunchContext",
				"(*internal/inspection/operation.Operation).validateMaintenanceSubjectRootTx",
			),
		},
	}
}

// authorityRestrictions: authority acknowledgment callers and passive readers.
func authorityRestrictions() []Restriction {
	result := []Restriction{
		{
			Rule: "authority/rooted-lease", Objects: []string{"internal/taskdir/filelease.OpenRooted", "internal/taskdir/filelease.OpenExistingRooted"},
			Why:     "only the Store binds a rooted lock to its verified path and fault hooks",
			Callers: callers(symbol.Store + "openRootedLock"),
		},
		{
			Rule: "authority/probe-lease", Objects: []string{"internal/taskdir/filelease.OpenExclusiveProbe"},
			Why:     "only the filesystem probe may omit lock initialization",
			Callers: callers(symbol.Store + "openProbeLock"),
		},
		{
			Rule: "authority/inspection-reader", Objects: []string{symbol.TaskDir + "Inspect"}, Tests: true,
			Why: "the context-free raw inspection is fixture-only",
		},
		{
			Rule: "authority/inspection-reader", Objects: []string{symbol.TaskDir + "InspectContext"}, Tests: true,
			Why: "raw inspection grants no authority. Use an acting inspection outside named reports",
			Callers: callers(append(reading.InspectionReports(),
				// Challenge preparation observes publication and closure only.
				symbol.TaskDir+"PrepareOperatorDispositionContext",
				// Preview only. Apply supplies InspectDurableContext to the same reader.
				symbol.ReadOnly+"RemoteTaskClosed",
				// Migration and removal select InspectDurableContext instead.
				"(internal/supervisor/scanread.Mode).InspectEndedTask",
			)...),
		},
		{
			Rule: "authority/inspection-reader", Objects: []string{symbol.TaskDir + "ReportContext"},
			Why:     "a state report does not read the output. Use another inspection to act on a task or serve its bytes",
			Callers: callers(reading.StateReports()...),
		},
		{
			Rule: "authority/submission-ack", Objects: []string{"internal/pueue.AcknowledgePrivateSubmissionAuthority"},
			Why:     "private submission authority is acknowledged once per accepted gate",
			Callers: callers("internal/supervisor/scheduling/submission.SubmissionGate", "internal/workspaces/submission.withExpiredWorkspaceCreation"),
		},
	}
	result = append(result, Restriction{
		Rule: "authority/run-lock-wait", Objects: []string{"(*internal/taskdir.TaskDir).withRecheckLockContext"},
		Why: "a waiting run-lock acquisition may collide with the runner's single nonblocking start (docs/architecture.md, passive observation)",
		// Recheck runs on a rejected outcome and RecheckAvailableContext only
		// decorates one: an outcome exists, so the runner has acquired the lock.
		Callers: callers("(*internal/taskdir.TaskDir).withRecheckLock", "(*internal/taskdir.TaskDir).RecheckAvailableContext"),
	})
	return append(result, Restriction{
		Rule: "authority/passive-reader",
		Objects: []string{
			symbol.TaskdirPkg + "ObserveControlReads",
			symbol.ControlDir + "TryObserve",
			symbol.ControlDir + "ObserveImmutableRecord",
			"(*internal/taskdir.ControlLifetime).Reporting",
			"(*internal/workspace/resource.Resource).Reporting",
			"(*internal/workspace/operation.Operation).Reporting",
			"internal/remote/payload/capturerecord.ReadCapturePassive",
			"internal/guardian/closure.ReadClosureProof",
			"internal/guardian/closure.ReadAuxiliaryClosureProof",
		},
		Why:     "a passive read proves nothing; only a named observer may use it",
		Callers: callers(append(reading.Observers(), reading.ModeSelectors()...)...),
	})
}

// admissionRestrictions: admission eager submission, staged add and marker claims.
func admissionRestrictions() []Restriction {
	return []Restriction{
		{
			Rule: "admission/eager-publish", Objects: []string{"(*internal/taskdir.TaskDir).PrepareSubmissionContext"},
			Why: "eager submission publication is fixture-only", Tests: true,
			Callers: callers("(*internal/taskdir.TaskDir).PrepareSubmission"),
		},
		{
			Rule: "admission/eager-publish", Objects: []string{"(*internal/taskdir.TaskDir).PrepareSubmission"},
			Why: "eager submission publication is fixture-only", Tests: true,
		},
		{
			Rule: "admission/staged-add-owner", Objects: []string{symbol.Client + "stagedAdd"},
			Why:     "only the shared staged-add owner sequences gate, lease, consume and add",
			Callers: callers(symbol.Client + "addStagedAfterGate"),
		},
		{
			Rule: "admission/marker-owner", Objects: []string{"(*internal/taskdir.SubmissionReservation).PublishAndConsumeContext"},
			Why:     "the submission marker is published only by the final-consume callback",
			Callers: []Caller{{Fn: symbol.Client + "submitStagedLocked", Callback: true}},
		},
		{
			Rule: "admission/marker-owner", Objects: []string{"(*internal/inspection/operation.Operation).ClaimSubmissionContext"},
			Why: "the inspection submission guard is claimed only by the final-consume callback",
			Callers: []Caller{
				{Fn: "internal/admission/inspectionqueue.submitInspectionWithClaim", Callback: true},
				{Fn: "(*internal/inspection/operation.Operation).ClaimSubmission"},
			},
		},
		{
			Rule: "admission/marker-owner", Objects: []string{"(*internal/inspection/operation.Operation).ClaimSubmission"},
			Why: "the eager inspection submission claim is fixture-only", Tests: true,
		},
		{
			Rule: "admission/marker-owner", Objects: []string{"(*internal/workspace/operation.Operation).SubmissionPermit"},
			Why:     "the workspace submission guard is claimed only by the final-consume callback",
			Callers: []Caller{{Fn: "internal/workspaces/submission.SubmitOperation", Callback: true}},
		},
	}
}
