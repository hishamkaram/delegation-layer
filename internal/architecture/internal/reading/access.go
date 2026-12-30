package reading

import (
	"github.com/hishamkaram/delegation-layer/internal/architecture/internal/symbol"
)

func ModeReaders() []string {
	return []string{
		symbol.ControlDir + "TryRead", symbol.ControlDir + "ReadWithLock",
		symbol.TaskDir + "publicationRefusal",
		symbol.TaskDir + "inspectContext",
		symbol.TaskDir + "inspectPreparedContext",
		symbol.TaskDir + "inspectUnselectedPayload",
		symbol.TaskDir + "inspectWinnerContext",
		symbol.TaskDir + "applyWinner",
		symbol.TaskDir + "classifyWinner",
		symbol.TaskDir + "classifySeal",
		symbol.TaskDir + "readSealForDecision",
		symbol.TaskDir + "requireOperatorDispositionEligibleContext",
		symbol.TaskDir + "readWinnerContext",
		symbol.TaskDir + "loadRecheckSourceContext",
		symbol.TaskDir + "readCachedRecheckContext",
		symbol.TaskDir + "sessionProofWitnessContext",
		symbol.TaskDir + "unpublishedSessionWitness",
		symbol.TaskDir + "collectContext",
		symbol.TaskDir + "collectOwnedContext",
		symbol.TaskDir + "retirementClosureOwnedContext",
		symbol.Store + "readConnectorExecutionClosureContext",
		symbol.TaskDir + "connectorClosureOwnedContext",
		symbol.TaskDir + "verifyConnectorClosureOwnedCandidateContext",
	}
}

func Writers() []string {
	return []string{
		symbol.Transaction + "Prove",
		symbol.ControlDir + "WithLock",
		symbol.ControlDir + "TryWithLock",
		// Acting readers can issue a durability barrier even without
		// publishing a new record. A report must use their passive twins.
		symbol.Store + "visibleRecordRefusal",
		symbol.Store + "acknowledgeDirectory",
		symbol.Store + "barrierDir",
		symbol.TaskDir + "acknowledgeRecord",
		symbol.TaskDir + "acknowledgeWinner",
		symbol.TaskDir + "readWinner",
		symbol.TaskDir + "readSeal",
		symbol.TaskDir + "proveDispositionSubject",
		symbol.TaskDir + "confirmExistingDisposition",
		symbol.TaskDir + "Collect",
		symbol.TaskDir + "CollectContext",
		symbol.TaskDir + "collectOwned",
		symbol.TaskDir + "Recheck",
		symbol.TaskDir + "recheckOwned",
		symbol.TaskDir + "loadRecheckSource",
		symbol.TaskDir + "readCachedRecheck",
		symbol.TaskDir + "terminalProofContext",
		symbol.TaskDir + "terminalProofOwnedContext",
		symbol.Store + "proveRetirementCandidateOwned",
		symbol.TaskDir + "ProvePreparedRead",
		symbol.TaskDir + "ProvePreparedRecords",
		symbol.TaskDir + "ProvePreparedRefusal",
		symbol.TaskDir + "ProvePreparedConflict",
		symbol.TaskDir + "ProveUserStopRequestedContext",
		symbol.TaskDir + "ProveSupervisorMaintenancePermissionContext",
		symbol.TaskDir + "ProveUnlaunchedTaskContext",
		symbol.TaskDir + "ProveUnlaunchedTaskOwnedContext",
		symbol.TaskDir + "ProveUnlaunchedTaskReferenceContext",
		symbol.TaskDir + "InspectDurableContext",
		symbol.TaskDir + "InspectPublicationContext",
		symbol.TaskDir + "inspectForAction",
		symbol.TaskDir + "ReadDurableStopRecordsContext",
		symbol.TaskDir + "ReadDurableSupervisorReceipt",
		symbol.TaskDir + "LoadDurableLifetimeEvidenceContext",
		"(*internal/taskdir.ControlLifetime).LoadDurableLifetimeEvidenceContext",
		symbol.Store + "ProveTaskExecutionClosureContext",
		symbol.Store + "ProveTaskExecutionClosureWithoutMemoContext",
		symbol.Store + "ProveTaskRetirementContext",
		symbol.Store + "BorrowConnectorTaskMutationContext",
		symbol.ReadOnly + "ProveRemoteCapture",
		symbol.ReadOnly + "ProveRemoteTaskClosed",
		symbol.ReadOnly + "ProveTaskRecordsContext",
		symbol.ReadOnly + "ReadDurableNamespaceRefusalContext",
		"internal/supervisor/infrastructure/rootcontext.ProveHistoricalRootContext",
	}
}

// Inspection reports do not receive permission to use arbitrary passive
// control readers. Their inspections grant no mutation authority.
func InspectionReports() []string {
	return []string{
		symbol.TaskDir + "Inspect",
		symbol.TaskDir + "LogDescriptorsContext",
		symbol.TaskDir + "OutcomeReferenceContext",
		symbol.TaskdirPkg + "readClosureAndPublication",
		"internal/tasklifecycle/observe/logread.ReadLogsContext",
		"internal/tasklifecycle/collection.observeCollectionFallback",
		"internal/tasklifecycle/collection.observeCollectionSettlement",
	}
}

// StateReports show current state without reading the output again. Nothing
// they return may decide an action or serve output bytes.
func StateReports() []string {
	return []string{
		symbol.TaskdirPkg + "readClosureAndPublication",
		"internal/tasklifecycle/taskstatus.observeStoredStatus",
		// Only a maintenance wake hint. The cleanup owner proves the row.
		"internal/app/maintenancewake.publishedTaskSubmission",
		// Offers only. Admission reads the predecessor with proof.
		"internal/tasklifecycle/observe/interruption.closureInterruptionFrom",
		"internal/tasklifecycle/observe/offerread.observeSilenceContinuation",
	}
}

// Observers are report-only functions: they may read passively and may not
// prove or write.
func Observers() []string {
	return []string{
		"(*internal/taskdir.ControlLifetime).Reporting",
		"(*internal/taskdir.TaskDir).CollectReportContext",
		// The offer, inspection and seal report grant no authority. Their
		// acting twins select proving mode at the same evidence readers.
		// Preparing a challenge is advisory. Confirmation checks with proof.
		symbol.TaskDir + "PrepareOperatorDispositionContext",
		symbol.TaskDir + "RecheckAvailableContext",
		symbol.TaskDir + "InspectContext",
		symbol.TaskDir + "ReportContext",
		symbol.TaskDir + "readSealContext",
		symbol.TaskDir + "reportSealContext",
		symbol.TaskDir + "reportWinnerContext",
		// Retirement observes candidate records here. Before committing,
		// proveRetirementCandidateOwned proves publication and any release.
		symbol.TaskDir + "retirementPublicationOwnedContext",
		symbol.TaskDir + "retirementReleaseContext",
		// Advisory diagnostic after failing to acquire the run lock. It
		// cannot acknowledge a witness or grant release.
		symbol.TaskDir + "sessionProofAcquisitionError",
		"(*internal/taskdir.ReadOnlyStore).ReadConnectorExecutionClosureContext",
		"(*internal/taskdir.Store).ReadTaskExecutionClosureContext",
		"internal/workspace/resource.LoadResourceReport",
		"internal/workspace/operation.LoadOperationReport",
		"internal/workspace/internal/inventory.reportRegistry",
		"(*internal/workspace/resource.Resource).Reporting",
		"(*internal/workspace/operation.Operation).Reporting",
		"internal/inspection/operation.LoadOperationReportContext",
		"internal/inspection/group.reportGroupRecords",
		"internal/workspaces/description.Describe",
		"internal/workspaces/description.DescribeTask",
		"internal/workspaces/description.DescribeLatestUse",
		"internal/workspaces/description/checkpoint.DescribeLoadedCheckpoint",
		"(*internal/remote.Reference).ObserveIntent",
		"(*internal/remote.Reference).observation",
		// serves a receipt and bytes to a peer, which verifies the digests;
		// it changes nothing locally.
		"internal/remote/payload/download.openRemoteDownload",
		// continuation offers in status; they write nothing.
		"internal/tasklifecycle/observe/offerread.runnerCannotStart",
		"internal/tasklifecycle/observe/offerread.observeSilenceContinuation",
		// reached only from continuation observation; it proves nothing.
		"internal/tasklifecycle/observe/interruption.closureInterruptionFrom",
		// a passive reader itself: it reads ReadClosureProof for its callers.
		"internal/guardian/closure.ReadAuxiliaryClosureProof",
		// reports work or requests a wake; the elected owner's release proves
		// closure durably. Also a retention custody fact: the retiring caller
		// proves closure durable before calling the
		// guard, and retention refuses unproven closure.

		"internal/app/custody.ObserveReleasePending",
		// projects a closure proof into a workspace description; no durable
		// change is committed on it.
		"internal/workspaces/closure.ReportOperationProof",
		// projects a retained failure diagnostic's path into a status
		// description; advisory, consumers verify length/SHA; no durable
		// change or effect depends on it
		// (workspaces/description/diagnostic_test.go:
		// TestRetainedFailureDiagnosticIssuesNoBarrier).
		"internal/workspaces/description.retainedFailureDiagnostic",
		// only triggers a maintenance wake; capture proves closure durably.
		"internal/app/maintenancewake.remoteTaskCapturePending",
	}
}

// ModeSelectors are mixed-mode functions: one branch reads passively for a
// report and another proves or writes for an action, chosen by an explicit
// mode. They may use a passive read and are not report-only, so the writer
// rule does not apply. Each names the branch that reads passively.
func ModeSelectors() []string {
	return []string{
		// observe: reading == ObserveControlReads selects the passive facts.
		"(*internal/taskdir.TaskDir).retirementFactsOwnedContext",
		// ControlReading: a report-only recording reads passively.
		"(internal/supervisor/scanread.Mode).ControlReading",
		// controlLifetime: a report-only operation reads its lifetime passively.
		"(*internal/inspection/operation.Operation).controlLifetime",
		// scanread.Observe (no barrier, no write) reads ReadClosureProof passively;
		// scanread.Prove and scanread.Record read ReadDurableClosureProof.
		"(internal/supervisor/scanread.Mode).UnpublishedTaskClosure",
		// writes == false reads ReadClosureProof passively for status; every
		// write goes through RecoverTaskLifetime.
		"internal/tasklifecycle/stopupdate.recoverEndedLifetime",
		// evaluates transaction-supplied lifetime records; the enclosing
		// transaction reads with recording.ControlReading(): proving for
		// acting callers, observing only for AssessMaintenance.
		"internal/supervisor/quiescence.inspectRuntimeAuxiliary",
		// keyed on the operation handle: acting callers load
		// LoadOperationContext in supervisor/cleanup. Lifetime reads use
		// ControlValue under ProveControlReads. The report path uses
		// LoadOperationReportContext.

		"internal/admission/inspectionlifetime.ValidateInspectionLifetime",
		// The supervisor cleanup preparation path uses LoadOperationContext.

		"internal/admission/inspectionlifetime.RecoverInspectionLifetime",
		// records from lifetime.TransactionReader(tx), proven by the enclosing
		// TryRead(reading). Acting callers select ProveControlReads.

		"(internal/inspection/operation.inspectionMaintenanceReader).observeFactsTx",
		// prove == false reads the capture receipt passively for a preview;
		// prove == true makes it durable through ProveRemoteCapture for the
		// apply that deletes bytes on it in retirement/eligibility.
		"internal/remote/payload/retirement/eligibility.hasCompleteCapture",
		// ProveControlReads proves the maintenance records.
		// The passive closure read only selects
		// which operator fact refuses settlement.
		"internal/app/inspectionsettlement/eligibility.Require",
	}
}
