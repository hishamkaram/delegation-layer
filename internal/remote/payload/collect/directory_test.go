package collect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestRemoteDownloadRecoversInterruptedDirectoryReservation(t *testing.T) {
	for _, populated := range []bool{false, true} {
		t.Run(fmt.Sprint(populated), func(t *testing.T) {
			parent, journal, intent := interruptedRemoteDownload(t, populated)
			err := journal.WithLock(transferbudget.Context(t), func(tx *taskdir.ControlTransaction) error {
				directory, openErr := openOwnedDownloadDirectory(parent, parent.Name(), intent, tx)
				if directory != nil {
					openErr = errors.Join(openErr, directory.Close())
				}
				return openErr
			})
			if populated && err == nil {
				t.Fatal("claimed populated uncommitted directory")
			}
			if !populated && err != nil {
				t.Fatalf("empty interrupted reservation unrecoverable: %v", err)
			}
		})
	}
}

func interruptedRemoteDownload(t *testing.T, populated bool) (*os.Root, *taskdir.ControlDir, remoteprotocol.Intent) {
	t.Helper()
	ctx := transferbudget.Context(t)
	store := supervisorfixtureinspection.NewInspectionStore(t)
	intent := remoteprotocol.Intent{TaskID: strings.Repeat("f", 32)}
	journal, err := store.OpenRemoteReferenceContext(ctx, intent.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	parent, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := parent.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	canonical, err := filepath.EvalSymlinks(parent.Name())
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(canonical))
	name := "pending-download-" + hex.EncodeToString(hash[:16]) + ".json"
	if _, err = journal.PutContext(ctx, name, remoteDownloadReservation{Path: canonical, TaskID: intent.TaskID}); err != nil {
		t.Fatal(err)
	}
	if err = parent.Mkdir(intent.TaskID, 0o700); err != nil {
		t.Fatal(err)
	}
	if populated {
		if err = parent.WriteFile(filepath.Join(intent.TaskID, "user-data"), []byte("preserve"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return parent, journal, intent
}

func TestRemoteDownloadDirectoryRefusesUnownedOrReplacedPaths(t *testing.T) {
	ctx := transferbudget.Context(t)
	store := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("d", 32)
	journal, err := store.OpenRemoteReferenceContext(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	parent, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := parent.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	intent := remoteprotocol.Intent{TaskID: id, Destination: remoteprotocol.Identity{RootID: strings.Repeat("e", 32)}}
	var owned *os.Root
	err = journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		var openErr error
		owned, openErr = openOwnedDownloadDirectory(parent, parent.Name(), intent, tx)
		return openErr
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = owned.Close(); err != nil {
		t.Fatal(err)
	}
	if err = parent.Rename(id, "retained-original"); err != nil {
		t.Fatal(err)
	}
	if err = parent.Mkdir(id, 0o700); err != nil {
		t.Fatal(err)
	}
	err = journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		_, openErr := openOwnedDownloadDirectory(parent, parent.Name(), intent, tx)
		return openErr
	})
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("replaced download directory accepted: %v", err)
	}
}

func TestRemoteDownloadNeverClaimsExistingUserDirectory(t *testing.T) {
	ctx := transferbudget.Context(t)
	store := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("e", 32)
	journal, err := store.OpenRemoteReferenceContext(ctx, id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	parent, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := parent.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err = parent.Mkdir(id, 0o700); err != nil {
		t.Fatal(err)
	}
	intent := remoteprotocol.Intent{TaskID: id}
	err = journal.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		_, openErr := openOwnedDownloadDirectory(parent, parent.Name(), intent, tx)
		return openErr
	})
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing user directory accepted: %v", err)
	}
}

type remoteDownloadExchange struct{ journal *taskdir.ControlDir }

func (e remoteDownloadExchange) Call(ctx context.Context, request remoteprotocol.Request) (remoteprotocol.Response, error) {
	if e.journal != nil {
		bounded, cancel := context.WithTimeout(ctx, hanglimit.Duration)
		err := e.journal.WithLock(bounded, func(_ *taskdir.ControlTransaction) error { return nil })
		cancel()
		if err != nil {
			return remoteprotocol.Response{}, fmt.Errorf("network call holds local reference transaction: %w", err)
		}
	}
	response := remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: *request.Expected}
	selector := request.Transfer.Selector
	if selector == "output:absent" {
		response.Transfer = &remoteprotocol.TransferReceipt{Availability: "absent", Descriptor: remoteprotocol.Descriptor{Name: "absent"}}
		return response, nil
	}
	name, content := "result.txt", "answer"
	if selector == "output:present" {
		name, content = "present", "output"
	}
	entry := filemanifest.Entry{Path: name, Size: int64(len(content)), SHA256: taskdigest.ComputeSHA256([]byte(content))}
	response.Transfer = &remoteprotocol.TransferReceipt{Availability: "available", Descriptor: remoteprotocol.Descriptor{Name: name, Length: entry.Size, SHA256: entry.SHA256}, Offset: request.Transfer.Offset}
	if request.Transfer.Length > 0 {
		end := request.Transfer.Offset + request.Transfer.Length
		response.Data = []byte(content)[request.Transfer.Offset:end]
		response.Transfer.Offset = end
		response.Transfer.Length = int64(len(response.Data))
		response.Transfer.Complete = end == entry.Size
	}
	return response, nil
}

func TestRemoteDownloadReportsAbsentAndContinuesPresentFiles(t *testing.T) {
	ctx := transferbudget.Context(t)
	destination, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := destination.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	intent := remoteprotocol.Intent{Version: remoteprotocol.ProtocolVersion, OriginRootID: strings.Repeat("a", 32), TaskID: strings.Repeat("b", 32), Device: "device", Provider: "fixture", RemoteCwd: "/workspace", Destination: remoteprotocol.Identity{Host: "example", Port: 22, User: "user", HostKey: "SHA256:fixture", Root: "/state", RootID: strings.Repeat("c", 32)}, Brief: remoteprotocol.Descriptor{Name: "brief", Length: 1, SHA256: taskdigest.ComputeSHA256([]byte("x"))}, OutputPaths: []string{"absent", "present"}}
	store := supervisorfixtureinspection.NewInspectionStore(t)
	journal, err := store.OpenRemoteReferenceContext(ctx, intent.TaskID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	reports, err := downloadSelectedFiles(ctx, remote.Coordinator{Exchange: remoteDownloadExchange{journal: journal}}, intent, destination, journal)
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != 3 || reports[1].Availability != "absent" || reports[1].Download != "not_requested" || reports[2].Download != "complete" {
		t.Fatalf("reports=%+v", reports)
	}
	data, err := destination.ReadFile("files/present")
	if err != nil || string(data) != "output" {
		t.Fatalf("later file=%q err=%v", data, err)
	}
}
