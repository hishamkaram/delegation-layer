package capturerecord

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/filepaths"
	filereceipt "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/receipt"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

type Start struct {
	Deadline    string                 `json:"deadline,omitempty"`
	CompletedAt string                 `json:"completed_at,omitempty"`
	Provenance  filereceipt.Provenance `json:"provenance"`
	CapturedAt  string                 `json:"captured_at"`
	Count       int                    `json:"count"`
}

func (s Start) Matches(provenance filereceipt.Provenance, count int) bool {
	return s.Provenance == provenance && s.Count == count
}

func (s Start) Receipt() filereceipt.Receipt {
	return filereceipt.Receipt{Provenance: s.Provenance, CapturedAt: s.CapturedAt, CompletedAt: s.CompletedAt, Files: make([]filereceipt.CapturedFile, 0, s.Count)}
}

// ReadCapturePassive reads bounded immutable records without initializing
// missing capture state or accessing the mutable execution workspace.
func ReadCapturePassive(ctx context.Context, root *os.Root, rootID, id string) (filereceipt.Receipt, error) {
	var complete Start
	if err := readRemoteCaptureRecord(root, id, "complete.json", &complete); err != nil {
		return filereceipt.Receipt{}, err
	}
	if complete.Provenance.RootID != rootID || complete.Provenance.TaskID != id || complete.Count < 0 || complete.Count > filepaths.MaxEntries {
		return filereceipt.Receipt{}, task.ErrEvidenceFault
	}
	receipt := complete.Receipt()
	for index := 0; index < complete.Count; index++ {
		if err := ctx.Err(); err != nil {
			return receipt, err
		}
		var file filereceipt.CapturedFile
		if err := readRemoteCaptureRecord(root, id, fmt.Sprintf("file-%05d.json", index), &file); err != nil {
			return receipt, err
		}
		if err := filereceipt.ValidateCapturedFile(file); err != nil {
			return receipt, err
		}
		receipt.Files = append(receipt.Files, file)
	}
	return receipt, nil
}

func readRemoteCaptureRecord(root *os.Root, id, name string, value any) (resultErr error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return err
	}
	file, err := root.Open(filepath.Join("remote-captures", id, name))
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	data, err := boundedio.ReadBounded(file, controlrecord.MaxControlRecordSize)
	if err != nil {
		return err
	}
	return controlrecord.DecodeStrict(data, value)
}
