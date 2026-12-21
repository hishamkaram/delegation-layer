package collect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/collect/internal/pull"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remotedata/privatedir"
	filereceipt "github.com/hishamkaram/delegation-layer/internal/remotefiles/capture/receipt"
	filedirectory "github.com/hishamkaram/delegation-layer/internal/remotefiles/directory"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	filestage "github.com/hishamkaram/delegation-layer/internal/remotefiles/stage"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type DownloadReport struct {
	Capture      *filereceipt.CapturedFile `json:"capture,omitempty"`
	Provenance   *filereceipt.Provenance   `json:"provenance,omitempty"`
	Descriptor   remoteprotocol.Descriptor `json:"descriptor"`
	Availability string                    `json:"availability"`
	Download     string                    `json:"download"`
	LocalPath    string                    `json:"local_path,omitempty"`
	Error        string                    `json:"error,omitempty"`
}

type remoteDownloadOwner struct {
	Path        string                          `json:"path"`
	Destination remoteprotocol.Identity         `json:"destination"`
	TaskID      string                          `json:"task_id"`
	Native      filedirectory.DirectoryIdentity `json:"native"`
}

// CollectFiles downloads sealed bytes only and never changes task outcomes.
// It serializes origin downloads through the reference journal.
// Each task owns only out/taskID, pinned to its journal-recorded native identity.
func CollectFiles(ctx context.Context, store *taskdir.Store, coordinator remote.Coordinator, intent remoteprotocol.Intent, out string) (descriptors []DownloadReport, resultErr error) {
	if !filepath.IsAbs(out) {
		return nil, fmt.Errorf("download destination must be absolute")
	}
	if err := os.Mkdir(out, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := os.Lstat(out)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("download destination must be a directory without symlinks")
	}
	parent, err := os.OpenRoot(out)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, parent.Close()) }()
	journal, err := store.OpenRemoteReferenceContext(ctx, intent.TaskID, false)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, journal.Close()) }()
	var destination *os.Root
	if err = journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		var openErr error
		destination, openErr = openOwnedDownloadDirectory(parent, out, intent, tx)
		return openErr
	}); err != nil {
		// The callback can open the directory before the final proof fails.
		if destination != nil {
			err = errors.Join(err, destination.Close())
		}
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, destination.Close()) }()
	return downloadSelectedFiles(ctx, coordinator, intent, destination, journal)
}

func openOwnedDownloadDirectory(parent *os.Root, out string, intent remoteprotocol.Intent, tx *taskdir.ControlTransaction) (result *os.Root, resultErr error) {
	canonical, err := filepath.EvalSymlinks(out)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256([]byte(canonical))
	record := "download-" + hex.EncodeToString(hash[:16]) + ".json"
	var owner remoteDownloadOwner
	readErr := tx.Read(record, &owner)
	if readErr != nil && !task.RecordAbsent(readErr) {
		return nil, readErr
	}
	if readErr != nil {
		if err = reserveDownloadDirectory(parent, canonical, intent, record, tx); err != nil {
			return nil, err
		}
	}
	// Opening, observing and closing the directory are native effects
	// outside the journal. A recorded owner read may still be unproven here,
	// so each such fault is marked independent to survive that proof failing.
	// The directory's absence is decided against the owner record and stays
	// a verdict.
	directory, err := privatedir.Open(parent, intent.TaskID, false)
	if err != nil {
		if !task.RecordAbsent(err) {
			return nil, tx.Independent(err)
		}
		if readErr == nil {
			return nil, fmt.Errorf("recorded download directory was removed; choose a new --out: %w", err)
		}
		return nil, err
	}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, tx.Independent(directory.Close()))
		}
	}()
	native, err := filedirectory.ObserveDirectory(directory)
	if err != nil {
		return nil, tx.Independent(err)
	}
	expected := remoteDownloadOwner{Path: canonical, Destination: intent.Destination, TaskID: intent.TaskID, Native: native}
	if readErr == nil {
		if owner != expected {
			// The recorded owner refuses this directory only once proven.
			return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
		}
	} else if _, err = tx.Put(record, expected); err != nil {
		return nil, err
	}
	return directory, nil
}

func downloadSelectedFiles(ctx context.Context, coordinator remote.Coordinator, intent remoteprotocol.Intent, destination *os.Root, journal *taskdir.ControlDir) (descriptors []DownloadReport, resultErr error) {
	var stageRoot *os.Root
	err := journal.WithLock(ctx, func(_ *taskdir.ControlTransaction) error {
		var openErr error
		stageRoot, openErr = privatedir.Open(destination, ".delegate-download", true)
		return openErr
	})
	if err != nil {
		// The callback can open the directory before transaction cleanup fails.
		if stageRoot != nil {
			err = errors.Join(err, stageRoot.Close())
		}
		return nil, err
	}
	native, err := filedirectory.ObserveDirectory(destination)
	if err != nil {
		return nil, errors.Join(err, stageRoot.Close())
	}
	local := remoteDownloadLocal{destination: destination, stageRoot: stageRoot, journal: journal, native: native}
	defer func() { resultErr = errors.Join(resultErr, stageRoot.Close()) }()
	selectors := append([]string{"payload"}, intent.OutputPaths...)
	for index, selector := range selectors {
		prefix := "result/"
		if index > 0 {
			selector = "output:" + selector
			prefix = "files/"
		}
		descriptor, downloadErr := downloadRemoteFile(ctx, coordinator, intent, selector, prefix, local)
		if downloadErr != nil {
			resultErr = errors.Join(resultErr, downloadErr)
		}
		descriptors = append(descriptors, descriptor)
	}
	return descriptors, resultErr
}

func downloadRemoteFile(ctx context.Context, coordinator remote.Coordinator, intent remoteprotocol.Intent, selector, prefix string, local remoteDownloadLocal) (report DownloadReport, resultErr error) {
	report.Availability = "unknown"
	report.Download = "not_started"
	defer func() {
		if resultErr != nil {
			report.Download = "failed"
			report.Error = resultErr.Error()
		}
	}()
	file, receipt, err := pull.Describe(ctx, coordinator, intent, selector)
	if err != nil {
		return report, err
	}
	descriptor := receipt.Descriptor
	report.Descriptor = descriptor
	if receipt.Capture != nil {
		if err = filereceipt.ValidateCapturedFile(*receipt.Capture); err != nil {
			return report, err
		}
		report.Capture = receipt.Capture
		report.Provenance = receipt.Provenance
	}
	if receipt.Availability != "available" {
		return remoteUnavailableDownload(report, *receipt)
	}
	report.Availability = "available"
	report.Download = "partial"
	entry := filemanifest.Entry{Path: prefix + descriptor.Name, Size: descriptor.Length, SHA256: descriptor.SHA256, Executable: descriptor.Executable}
	stage, err := filestage.OpenStage(local.stageRoot, filemanifest.Manifest{Entries: []filemanifest.Entry{entry}})
	if err != nil {
		return report, err
	}
	if err = fetchRemoteArtifact(ctx, file, stage, entry, local); err != nil {
		return report, err
	}
	if err = local.run(ctx, func() error {
		if commitErr := stage.Commit(ctx); commitErr != nil {
			return commitErr
		}
		return stage.Materialize(ctx, local.destination)
	}); err != nil {
		return report, err
	}
	report.Download = "complete"
	report.LocalPath = filepath.Join(local.destination.Name(), entry.Path)
	return report, nil
}

func fetchRemoteArtifact(ctx context.Context, file *pull.File, stage *filestage.Stage, entry filemanifest.Entry, local remoteDownloadLocal) error {
	var offset int64
	err := local.run(ctx, func() error { var offsetErr error; offset, offsetErr = stage.Offset(ctx, entry.Path); return offsetErr })
	if err != nil {
		return err
	}
	for offset < entry.Size {
		data, err := file.Chunk(ctx, offset)
		if err != nil {
			return err
		}
		if err = local.run(ctx, func() error { return stage.WriteChunk(ctx, entry.Path, offset, data) }); err != nil {
			return err
		}
		offset += int64(len(data))
	}
	return nil
}

// remoteDownloadLocal owns only rooted local byte operations. Network calls
// occur outside its short reference transactions, so maintenance is never held
// while waiting for an SSH operation.
type remoteDownloadLocal struct {
	destination *os.Root
	stageRoot   *os.Root
	journal     *taskdir.ControlDir
	native      filedirectory.DirectoryIdentity
}

func (d remoteDownloadLocal) run(ctx context.Context, operation func() error) error {
	return d.journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := d.checkVisible(tx); err != nil {
			return err
		}
		if err := operation(); err != nil {
			return err
		}
		return d.checkVisible(tx)
	})
}

// checkVisible refuses a destination directory replaced since the download
// began; the refusal goes through tx like every verdict of its transaction.
func (d remoteDownloadLocal) checkVisible(tx *taskdir.ControlTransaction) error {
	visible, err := os.OpenRoot(d.destination.Name())
	if err != nil {
		return err
	}
	native, observeErr := filedirectory.ObserveDirectory(visible)
	if err = errors.Join(observeErr, visible.Close()); err != nil {
		return err
	}
	if native != d.native {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return nil
}

func remoteUnavailableDownload(report DownloadReport, receipt remoteprotocol.TransferReceipt) (DownloadReport, error) {
	report.Availability = receipt.Availability
	report.Download = "not_requested"
	switch receipt.Availability {
	case "absent", "retired":
		return report, nil
	case "rejected", "over_budget", "incomplete":
		if receipt.Capture == nil {
			return report, remoteprotocol.ErrProtocol
		}
		report.Error = receipt.Capture.Reason
		return report, fmt.Errorf("selected output %q unavailable: %s", receipt.Descriptor.Name, receipt.Capture.Reason)
	default:
		return report, remoteprotocol.ErrProtocol
	}
}

type remoteDownloadReservation struct {
	Path        string                  `json:"path"`
	Destination remoteprotocol.Identity `json:"destination"`
	TaskID      string                  `json:"task_id"`
}

func reserveDownloadDirectory(parent *os.Root, canonical string, intent remoteprotocol.Intent, record string, tx *taskdir.ControlTransaction) error {
	expected := remoteDownloadReservation{Path: canonical, Destination: intent.Destination, TaskID: intent.TaskID}
	name := "pending-" + record
	var saved remoteDownloadReservation
	err := tx.Read(name, &saved)
	if task.RecordAbsent(err) {
		if _, statErr := parent.Lstat(intent.TaskID); !errors.Is(statErr, os.ErrNotExist) {
			if statErr != nil {
				return statErr
			}
			return fmt.Errorf("download directory must be absent before ownership reservation: %w", os.ErrExist)
		}
		if _, err = tx.Put(name, expected); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if saved != expected {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	// The directory is created on the reservation, so an existing one left
	// visible by a failed publication is proven first.
	if err = tx.Prove(); err != nil {
		return err
	}
	if err = parent.Mkdir(intent.TaskID, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	directory, err := privatedir.Open(parent, intent.TaskID, false)
	if err != nil {
		return err
	}
	return errors.Join(validateEmptyDownloadDirectory(directory), directory.Close())
}

func validateEmptyDownloadDirectory(directory *os.Root) (resultErr error) {
	if err := filedirectory.RequirePrivateDirectory(directory); err != nil {
		return err
	}
	handle, err := directory.Open(".")
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, handle.Close()) }()
	entries, err := handle.ReadDir(1)
	if len(entries) != 0 {
		return fmt.Errorf("uncommitted download directory contains unowned data")
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
