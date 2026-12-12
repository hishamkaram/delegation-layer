package app

import (
	"context"
	"log"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// recordProviderSession stores the macOS session the provider will run in.
// The runner and its provider child share that session. The record is
// advisory: a write fault is logged and leaves the task without a session fact,
// which keeps collection on its generic authentication guidance.
func recordProviderSession(td *taskdir.TaskDir, permit *taskdir.StartPermit) {
	if !macsession.Supported() {
		return
	}
	if err := td.RecordProviderSession(permit, macsession.Current()); err != nil {
		log.Printf("delegate: provider session not recorded: %v", err)
	}
}

// recordedProviderSessionStatus reads the session the provider of outcome ran
// in. Absent, unreadable or mismatched evidence is unknown, never non-GUI.
func recordedProviderSessionStatus(ctx context.Context, td *taskdir.TaskDir, outcome *task.OutcomeRecord) macsession.Status {
	if td == nil || outcome == nil {
		return macsession.StatusUnknown
	}
	record, found, err := td.ReadProviderSessionContext(ctx)
	if err != nil || !found || record.SpecSHA256 != outcome.SpecSHA256 || record.MetaSHA256 != outcome.MetaSHA256 {
		return macsession.StatusUnknown
	}
	return record.Session.Status()
}
