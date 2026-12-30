package architecture

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/errorcatalog"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/fixturegrant"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/journal"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/permission"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/reading"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/storescope"
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/symbol"
)

// registry is the explicit, typed inventory the durability rules enforce.
// Keys are module-relative object identities: `internal/task/prooferr.Classify`,
// `(*internal/taskdir.ControlDir).WithLock`. Standard-library keys are
// absolute (`io/fs.ErrNotExist`).
type registry struct {
	// uncertain is the uncertain-durability sentinel (U).
	uncertain string
	// classes are protected verdict sentinels, by declaration; facade
	// re-exports resolve to them.
	classes []string
	// nonProtected are the durability packages' other error sentinels; the
	// two lists together must cover every exported Err* in stores.
	nonProtected []errorcatalog.Group
	// absence are record-absence sentinels decided only through RecordAbsent.
	absence []string
	// classOwners compose and decide classes; their bodies are exempt.
	classOwners []string
	// stores covers durability owners and their nested packages.
	stores storescope.Roots
	// absenceExtras are record sources beyond stores, such as a payload
	// store; the importers of stores and absenceExtras decide record absence
	// only through RecordAbsent.
	absenceExtras storescope.Roots
	// allCauses requires every leaf cause to match; a leaf predicate that
	// cannot match U excludes it.
	allCauses string
	// plainFiles are module helpers that only open or create plain files
	// through os; their errors are not record-store errors.
	plainFiles []string
	// transaction is the control transaction type. Callbacks of a proving
	// transaction may not assign caller-owned outputs.
	transaction string
	// observing run an observing transaction. A reading method can prove
	// records unless its ControlReading argument is observeMode.
	observing   []string
	reading     []string
	observeMode string
	// prove is the transaction's proof; effects act outside the journal and
	// must follow a proof in any function holding a transaction outside
	// effectOwner, the journal itself.
	prove   string
	effects []string
	// refuse returns a record-derived verdict only once the transaction's
	// reads are proven; it is no read of its own.
	refuse string
	// independent are the marks of a fault decided independently of the
	// records read, Independent and IndependentNative, whose runtime filter
	// recognizes task-owned classes only; their argument may not carry a
	// protected class.
	independent []string
	effectOwner string
	// exceptions excuse one function from one rule; an unused one is stale.
	exceptions []exception
	// restrictions confine registered objects to named owners.
	restrictions []permission.Restriction
	// observers are report-only functions; they may not reference writers or
	// read in proving mode, and an acting function may not call them.
	observers []string
	// modeSelectors read passively in one mode and act in another.
	modeSelectors []string
	// writers prove or write control records; proveMode selects a proving
	// read of reading.
	writers   []string
	proveMode string
	// guardClaim is the generic create-once claim, guardNames the guard
	// names only their dedicated guardOwners may claim through it.
	guardClaim  string
	guardNames  []string
	guardOwners []string
	// gated submission entrypoints require a non-nil gate outside gatedOwner.
	gated      []string
	gatedOwner string
}

// exception excuses fn from rule, for the stated reason.
type exception struct {
	rule string
	fn   string
	why  string
	// An acting-reader exception permits only this observer/writer pair.
	observer, writer string
}

// durabilityRegistry is the registry for this module. Changing an owner here
// is an architecture decision. Function exceptions name the exact symbol.
func durabilityRegistry() *registry {
	reg := &registry{
		uncertain:    symbol.ProofPkg + "ErrUncertainDurability",
		classes:      errorcatalog.Classes(),
		nonProtected: errorcatalog.NonProtected(),
		absence:      []string{"io/fs.ErrNotExist", "os.ErrNotExist"},
		classOwners:  []string{symbol.ProofPkg + "Classify", symbol.ProofPkg + "DecisionIs", symbol.TaskPkg + "RecordAbsent", symbol.ProofPkg + "JoinOutcome", symbol.ProofPkg + "projectOutcome"},
		// Store roots include descendants. A trailing /... requires at
		// least one package under a directory with no Go package of its own.
		stores: storescope.Roots{
			"internal/task",
			"internal/controlrecord",
			"internal/boundedio",
			"internal/taskdir",
			"internal/projecttoken",
			"internal/connectorselect",
			"internal/pueue",
			"internal/supervisor/...",
			"internal/inspection/...",
			"internal/workspace/contract",
			"internal/workspace/operation",
			"internal/workspace/resource",
			"internal/workspace/internal/...",
			"internal/remote",
			"internal/admission/...",
			"internal/tasklifecycle",
		},
		absenceExtras: storescope.Roots{
			"internal/remotedata",
			"internal/remotefiles/...",
		},
		allCauses: symbol.ProofPkg + "AllErrorCauses",
		plainFiles: []string{
			// opens or creates a private directory through an os.Root.
			"internal/remotedata/privatedir.Open",
			// plain filesystem walk/read, no durable control record; absence
			// means a changed tree (remotedata/measure/walk.go size walk: os.Root
			// open, ReadDir, Close and a recursive Lstat).
			"(*internal/remotedata/measure.usageWalk).directory",
			// plain filesystem read, no durable control record; absence means
			// a changed tree (cgroupfs reads through an fs.FS).
			"(io/fs.FS).Open",
			"io/fs.Stat",
		},
		transaction: symbol.TaskdirPkg + "ControlTransaction",
		observing:   []string{symbol.ControlDir + "TryObserve"},
		reading:     reading.ModeReaders(),
		observeMode: symbol.TaskdirPkg + "ObserveControlReads",
		prove:       symbol.Transaction + "Prove",
		refuse:      symbol.Transaction + "Refuse",
		independent: []string{symbol.Transaction + "Independent", symbol.Transaction + "IndependentNative"},
		effects: []string{
			"internal/remotedata.Open",
			"(*internal/remote/payload/capture.remoteCaptureSession).capture",
			"internal/remotedata/privatedir.Open",
			"(*os.Root).Mkdir",
			"(*os.Root).Create",
			"(*os.Root).OpenFile",
			"(*os.Root).Remove",
			"(*os.Root).Rename",
			"os.Mkdir",
			"os.MkdirAll",
			"os.Create",
			"os.OpenFile",
			"os.WriteFile",
			"os.Rename",
			"os.Remove",
			"os.RemoveAll",
			"(*os/exec.Cmd).Start",
			"(*os/exec.Cmd).Run",
			// Pueue mutations change the supervisor's queue or daemon.
			symbol.Client + "SubmitStagedWithGate",
			symbol.Client + "SubmitInspectionStagedWithClaim",
			symbol.Client + "SubmitConcurrentInspectionStagedWithClaim",
			symbol.Client + "RecoverStagedWithGate",
			symbol.Client + "RecoverInspectionStagedWithGate",
			symbol.Client + "ReplaceQueuedRunnerCommands",
			symbol.Client + "CreateInspectionGroup",
			symbol.Client + "Stop",
			symbol.Client + "StopInspection",
			symbol.Client + "StopRecovered",
			symbol.Client + "Shutdown",
			symbol.Client + "ShutdownDispatched",
			symbol.Client + "StartPrivate",
			symbol.Client + "StartRuntimeRestartSuccessor",
			symbol.Client + "SetPrivateDefaultParallelTasksWithBootstrapLock",
		},
		effectOwner:   "internal/taskdir",
		exceptions:    exceptions(),
		restrictions:  permission.Restrictions(),
		observers:     slices.Concat(reading.Observers(), reading.InspectionReports(), reading.StateReports()),
		modeSelectors: reading.ModeSelectors(),
		proveMode:     symbol.TaskdirPkg + "ProveControlReads",
		writers:       reading.Writers(),
		guardClaim:    "(*internal/workspace/operation.Operation).Claim",
		guardNames:    []string{"submission.json"},
		guardOwners:   []string{"(*internal/workspace/operation.Operation).SubmissionPermit"},
		gated: []string{
			symbol.Client + "SubmitStagedWithGate",
			symbol.Client + "SubmitInspectionStagedWithClaim",
			symbol.Client + "SubmitConcurrentInspectionStagedWithClaim",
			symbol.Client + "RecoverStagedWithGate",
			symbol.Client + "RecoverInspectionStagedWithGate",
		},
		gatedOwner: "internal/pueue",
	}
	for _, grant := range fixturegrant.Reports() {
		reg.observers = append(reg.observers, grant.Caller)
	}
	for _, grant := range journal.Grants() {
		reg.writers = append(reg.writers, grant.Method)
		reg.restrictions = append(reg.restrictions, permission.Restriction{
			Rule: "ownership/journal", Objects: []string{grant.Method}, Packages: grant.Owners,
			Why: "control writes belong to the journal owner",
		})
	}
	return reg
}

// rootWhy excuses a remote payload callback that hands its caller an owned
// directory handle.
const rootWhy = "the callback returns an owned *os.Root the caller must close when the transaction fails; ControlValue would drop it and leak (TestRemoteCollectFilesClosesTheDirectoryWhenItsOwnerProofFails)"

// exceptions are the owner-specific results and classifications that the
// rules' general forms cannot express.
func exceptions() []exception {
	return []exception{
		{
			rule: "authority/acting-reader", fn: "(internal/supervisor/scanread.Mode).InspectEndedTask",
			observer: symbol.TaskDir + "InspectContext", writer: symbol.TaskDir + "InspectDurableContext",
			why: "recording.proves selects the durable inspection for migration or removal. The report branch returns the passive inspection instead",
		},
		{
			rule: "authority/acting-reader", fn: symbol.TaskDir + "terminalProofContext",
			observer: symbol.TaskDir + "sessionProofAcquisitionError", writer: symbol.TaskDir + "terminalProofOwnedContext",
			why: "run EX acquisition failure returns its diagnostic immediately. Only the lock holder enters the proof path and reads its own witness",
		},
		{
			rule: "authority/acting-reader", fn: "internal/app/connectorread.Resolve",
			observer: symbol.ReadOnly + "ReadConnectorExecutionClosureContext", writer: symbol.ReadOnly + "ReadDurableNamespaceRefusalContext",
			why: "a durable refusal returns immediately; only the alternative resolution path reports passive closure",
		},
		{
			rule: "authority/acting-reader", fn: "(internal/supervisor/scanread.Mode).TaskClosure",
			observer: symbol.Store + "ReadTaskExecutionClosureContext", writer: symbol.Store + "ProveTaskExecutionClosureWithoutMemoContext",
			why: "scanread.Observe selects a report instead of the scanread.Prove barrier",
		},
		{
			rule: "authority/acting-reader", fn: "(internal/supervisor/scanread.Mode).TaskClosure",
			observer: symbol.Store + "ReadTaskExecutionClosureContext", writer: symbol.Store + "ProveTaskExecutionClosureContext",
			why: "scanread.Observe selects a report instead of the scanread.Record barrier and memo",
		},
		{
			rule: "classify/compose", fn: "internal/app/migrationtarget.recordedTransitionPending",
			why: "returns an error carrying U unchanged, else wraps the join in PrivateRecoveryError{transition_pending}; prooferr.Classify cannot express the typed wrapper",
		},
		{
			rule: "proof/callback-output", fn: "(*internal/supervisor/infrastructure.intentJournal).putIntent",
			why: "created is recovery ownership of a written intent: the producer keeps the intent when created and reconciles it, never retrying Start; zeroing it could permit a second native Start",
		},
		{
			rule: "proof/callback-output", fn: symbol.TaskdirPkg + "ControlValue",
			why: "the value owner: it assigns the callback's value and returns it only after the final proof",
		},
		{
			rule: "proof/callback-output", fn: "(*internal/inspection/operation.Operation).confirmMaintenanceOwned",
			why: "the commit callback assigns winner, returned only when the transaction succeeded, and writeErr, the write's independent fault (such as ErrStageCleanup) joined beside a failed transaction's error; the first transaction's existing winner is returned proven beside its challenge conflict",
		},
		{
			rule: "proof/callback-output", fn: "(*internal/inspection/operation.Operation).completePreparedContext",
			why: "resultPublished reports a result record this call published, including one whose Put created it but failed its cleanup, so the caller repairs the paired completion even when a later step failed",
		},
		{
			rule: "proof/callback-output", fn: "(*internal/taskdir.ControlLifetime).RecordLifetimeWorkerWaitContext",
			why: "returns a verified conflicting winner with its typed conflict",
		},
		{
			rule: "proof/callback-output", fn: "(*internal/taskdir.ControlLifetime).RecordLifetimeWorkerAbsenceContext",
			why: "returns a proven winner: controlLifetimeWinnerConflict proves before ErrLifetimeRecordConflict, and the failed-proof latch blocks it after a failure",
		},
		{
			rule: "classify/compose", fn: symbol.TaskdirPkg + "optionalTaskEvidenceRecord",
			why: "report reader: its operand readers (ReadSubmission, ReadSupervisorReceipt, readStartedEvidence) never prove, so no U reaches the fault",
		},
		{
			rule: "proof/callback-output", fn: "internal/remote/payload/collect.CollectFiles",
			why: rootWhy,
		},
		{
			rule: "proof/callback-output", fn: "internal/remote/payload/collect.downloadSelectedFiles",
			why: rootWhy,
		},
		{
			rule: "proof/callback-output", fn: "internal/remote/payload/snapshot.PrepareSnapshot",
			why: rootWhy,
		},
		{
			rule: "proof/callback-output", fn: "internal/remote/payload/snapshot.LoadSnapshot",
			why: rootWhy,
		},
		{
			rule: "proof/callback-output", fn: "(*internal/inspection/operation.Operation).claimGuardContext",
			why: "its runner takes two callbacks (WithLifetimeLaunchPermissionOrReplayContext), which ControlValue cannot wrap; created is returned only when err is nil",
		},
		{
			rule: "proof/callback-output", fn: "(*internal/inspection/operation.Operation).ClaimStop",
			why: "its runner writeOverReceipt passes the receipt; record and created are used only after err is nil",
		},
	}
}
