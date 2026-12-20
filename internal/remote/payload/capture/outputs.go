package capture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/filepaths"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/capture/internal/window"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/capturerecord"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	filecapture "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture"
	filedisposition "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/disposition"
	filereceipt "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/receipt"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// CaptureOutputs is called by the post-closure owner, never by collect.
// The existing lifetime reader authorizes closure; the task-keyed ControlDir
// transaction owns capture serialization and receipts for ordinary tasks too.
func CaptureOutputs(parent context.Context, store *taskdir.Store, td *taskdir.TaskDir) (receipt filereceipt.Receipt, resultErr error) {
	// A task with nothing to capture returns from a passive read; a capture
	// acts on the request, so it proves the request before using it.
	request, _, err := td.PreparedRecords()
	if err != nil {
		return receipt, err
	}
	if request.Remote == nil || len(request.Remote.OutputPaths) == 0 {
		return receipt, nil
	}
	if request, _, err = td.ProvePreparedRecords(); err != nil {
		return receipt, err
	}
	if err = filepaths.ValidateSelectors(request.Remote.OutputPaths); err != nil {
		return receipt, err
	}
	if _, err = guardianclosure.ReadDurableClosureProof(parent, td); err != nil {
		return receipt, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), window.Budget)
	defer cancel()
	settlement, settleCancel := context.WithTimeout(context.WithoutCancel(parent), window.Budget+5*time.Second)
	defer settleCancel()
	journal, err := store.OpenRemoteCaptureContext(settlement, request.TaskID, true)
	if err != nil {
		return receipt, err
	}
	defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
	// A receipt whose records could not be written or proven is no receipt.
	transaction := func(fn func(*taskdir.ControlTransaction) error) error { return journal.WithLock(settlement, fn) }
	return taskdir.ControlValue(transaction, func(tx *taskdir.ControlTransaction) (filereceipt.Receipt, error) {
		var captured filereceipt.Receipt
		err := captureRemoteTransaction(ctx, store, request, tx, &captured)
		return captured, err
	})
}

func captureRemoteTransaction(ctx context.Context, store *taskdir.Store, request *taskspec.TaskRecord, tx *taskdir.ControlTransaction, receipt *filereceipt.Receipt) (resultErr error) {
	provenance := filereceipt.Provenance{OriginRootID: request.Remote.OriginRootID, RootID: request.RootID, TaskID: request.TaskID, InputSHA256: request.Remote.InputSHA256}
	began := time.Now().UTC()
	start := capturerecord.Start{Provenance: provenance, CapturedAt: began.Format(time.RFC3339Nano), Count: len(request.Remote.OutputPaths), Deadline: began.Add(window.Budget).Format(time.RFC3339Nano)}
	var complete capturerecord.Start
	if err := tx.Read("complete.json", &complete); err == nil {
		if !complete.Matches(provenance, start.Count) {
			return tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		return loadCompletedRemoteCapture(tx, request, complete, receipt)
	} else if !task.RecordAbsent(err) {
		return err
	}
	var saved capturerecord.Start
	if err := tx.Read("started.json", &saved); err == nil {
		if !saved.Matches(provenance, start.Count) {
			return tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		start = saved
	} else if !task.RecordAbsent(err) {
		return err
	} else if _, err = tx.Put("started.json", start); err != nil {
		return err
	}
	deadline, deadlineErr := window.Deadline(start.CapturedAt, start.Deadline)
	if deadlineErr != nil {
		// The deadline is decided from the saved start record.
		return tx.Refuse(deadlineErr)
	}
	captureCtx, captureCancel := context.WithDeadline(ctx, deadline)
	defer captureCancel()
	session := remoteCaptureSession{ctx: captureCtx, store: store, request: request, tx: tx, remaining: filemanifest.MaxTotalBytes}
	// Closing the capture roots is a native effect, independent of the file
	// records later iterations read, so it survives their proof failing.
	defer func() { resultErr = errors.Join(resultErr, tx.Independent(session.close())) }()
	*receipt = filereceipt.Receipt{Provenance: provenance, CapturedAt: start.CapturedAt, Files: make([]filereceipt.CapturedFile, 0, start.Count)}
	for index, name := range request.Remote.OutputPaths {
		file, err := session.file(index, name, provenance)
		if err != nil {
			return err
		}
		if file.Entry != nil {
			session.remaining -= file.Entry.Size
		}
		receipt.Files = append(receipt.Files, file)
	}
	start.CompletedAt = time.Now().UTC().Format(time.RFC3339Nano)
	receipt.CompletedAt = start.CompletedAt
	_, err := tx.Put("complete.json", start)
	return err
}

func loadCompletedRemoteCapture(tx *taskdir.ControlTransaction, request *taskspec.TaskRecord, complete capturerecord.Start, receipt *filereceipt.Receipt) error {
	*receipt = complete.Receipt()
	for index, name := range request.Remote.OutputPaths {
		var file filereceipt.CapturedFile
		if err := tx.Read(fmt.Sprintf("file-%05d.json", index), &file); err != nil {
			return err
		}
		if err := filereceipt.ValidateCapturedFile(file); err != nil {
			return err
		}
		if file.Path != name {
			return tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		receipt.Files = append(receipt.Files, file)
	}
	return nil
}

type remoteCaptureSession struct {
	ctx         context.Context
	store       *taskdir.Store
	request     *taskspec.TaskRecord
	tx          *taskdir.ControlTransaction
	remaining   int64
	source      *os.Root
	destination *os.Root
}

func (s *remoteCaptureSession) close() error {
	var err error
	if s.source != nil {
		err = s.source.Close()
	}
	if s.destination != nil {
		err = errors.Join(err, s.destination.Close())
	}
	return err
}

func (s *remoteCaptureSession) file(index int, name string, provenance filereceipt.Provenance) (filereceipt.CapturedFile, error) {
	recordName := fmt.Sprintf("file-%05d.json", index)
	var file filereceipt.CapturedFile
	if err := s.tx.Read(recordName, &file); err == nil {
		if err = filereceipt.ValidateCapturedFile(file); err != nil {
			return file, err
		}
		if file.Path != name || (file.Entry != nil && file.Entry.Size > s.remaining) {
			return filereceipt.CapturedFile{}, s.tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		return file, nil
	} else if !task.RecordAbsent(err) {
		return file, err
	}
	// Captured bytes are written outside the journal on the resumed start
	// and the retained files, so those are proven durable first.
	if err := s.tx.Prove(); err != nil {
		return file, err
	}
	file = s.capture(name, provenance)
	_, err := s.tx.Put(recordName, file)
	return file, err
}

func (s *remoteCaptureSession) capture(name string, provenance filereceipt.Provenance) filereceipt.CapturedFile {
	file := filereceipt.CapturedFile{Path: name, CapturedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if s.ctx.Err() != nil {
		return filedisposition.Deadline(file)
	}
	if s.source == nil {
		source, err := os.OpenRoot(s.request.CanonicalCwd)
		if err != nil {
			return filedisposition.IO(file)
		}
		s.source = source
	}
	if s.destination == nil {
		destination, err := remotedata.Open(s.request.Remote.StorageLayout, s.store.Root, s.request.RootID, s.request.TaskID, remotedata.Outputs, true)
		if err != nil {
			return filedisposition.DestinationUnavailable(file)
		}
		s.destination = destination
	}
	captured, captureErr := filecapture.CaptureWithLimit(s.ctx, s.source, s.destination, []string{name}, provenance, s.remaining)
	if captureErr != nil {
		return filedisposition.IO(file)
	}
	return captured.Files[0]
}
