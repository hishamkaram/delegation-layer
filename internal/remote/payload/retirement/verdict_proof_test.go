package retirement

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/remote/payload/internal/transferfixture"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remotetombstone "github.com/hishamkaram/delegation-layer/internal/remote/payload/tombstone"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// An existing tombstone for another layout refuses the retirement only once
// its read is proven.
func TestRetirementTombstoneMismatchIsReportedOnlyOnceProven(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, id := transferfixture.SentOrigin(t)
	if report, err := Retire(ctx, store, id, remotedata.Origin, true); err != nil || !report.Applied {
		t.Fatalf("retire = %+v, %v", report, err)
	}
	reader := taskfixture.Reader(t, store)
	published, _, err := remotetombstone.ReadRetirement(ctx, reader, id, remotedata.Origin)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := remotetombstone.OpenJournal(ctx, store, id, remotedata.Origin, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	other := taskremote.RemoteDataLegacy
	if published.StorageLayout == other {
		other = taskremote.RemoteDataOrganized
	}
	session := retirementSession{store: store, reader: reader, journal: journal, id: id, role: remotedata.Origin, layout: other}
	prooffixture.AssertReferenceVerdict(t, store, id, taskfault.ErrIdentityMismatch, func() error {
		var report RetirementReport
		record, tombstoneErr := session.tombstone(ctx, &report)
		if tombstoneErr != nil && !reflect.DeepEqual(record, remotetombstone.RetirementRecord{}) {
			t.Errorf("tombstone returned record %+v beside its refusal %v", record, tombstoneErr)
		}
		return tombstoneErr
	})
}

// A send marker of another intent refuses the origin's tombstone as a
// conflict only once the transaction that read it proves it.
func TestOriginTombstoneConflictIsReportedOnlyOnceProven(t *testing.T) {
	ctx := transferbudget.Context(t)
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	id := strings.Repeat("a", 32)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "input"), []byte("frozen bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest, snapshot, err := remotesnapshot.PrepareSnapshot(ctx, store, id, source, []string{"input"})
	if err != nil {
		t.Fatal(err)
	}
	if err = snapshot.Close(); err != nil {
		t.Fatal(err)
	}
	reference, err := remote.OpenReference(ctx, store, id, false)
	if err != nil {
		t.Fatal(err)
	}
	err = reference.SaveIntent(ctx, transferfixture.Intent(t, store, store, id, manifest), []byte("brief"))
	if err = errors.Join(err, reference.Close()); err != nil {
		t.Fatal(err)
	}
	journal, err := remotetombstone.OpenJournal(ctx, store, id, remotedata.Origin, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := journal.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if _, err = journal.PutContext(ctx, "send-intent.json", remote.SendIntent{IntentSHA256: strings.Repeat("f", 64)}); err != nil {
		t.Fatal(err)
	}
	session := retirementSession{store: store, journal: journal, id: id, role: remotedata.Origin}
	record := remotetombstone.RetirementRecord{Version: 1, RootID: store.RootID, TaskID: id, Role: remotedata.Origin, StorageLayout: taskremote.RemoteDataOrganized, Families: remotedata.Families(remotedata.Origin), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	prooffixture.AssertReferenceVerdict(t, store, id, remoteprotocol.ErrConflict, func() error {
		return session.publishTombstone(ctx, record)
	})
}
