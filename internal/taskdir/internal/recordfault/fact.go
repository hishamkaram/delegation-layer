package recordfault

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
)

// Fact preserves the OS/decode cause while naming only the bounded
// control record, never its contents or an inherited environment.
func Fact(root, rootID, path string, cause error) error {
	var existing *controlfact.ControlFactError
	if errors.As(cause, &existing) {
		return cause
	}
	kind, id := "root", rootID
	rel, err := filepath.Rel(root, path)
	if err == nil {
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) > 2 && (parts[0] == "tasks" || parts[0] == "inspections") {
			kind, id = "task", parts[1]
			if parts[0] == "inspections" {
				kind = "inspection"
				id = filepath.Base(filepath.Dir(path))
			}
		}
	}
	reason := "evidence_unreadable"
	if task.RecordAbsent(cause) {
		reason = "evidence_missing"
	}
	return &controlfact.ControlFactError{ResourceKind: kind, ResourceID: id, FactKind: "evidence_record", Name: filepath.Base(path), ReasonCode: reason, NextAction: "inspect_evidence", Cause: cause}
}
