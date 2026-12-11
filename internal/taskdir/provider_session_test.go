package taskdir

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func startedTaskForSession(t *testing.T) (*TaskDir, *StartPermit) {
	t.Helper()
	td := preparedTask(t, testStore(t))
	if _, found, err := td.ReadProviderSessionContext(t.Context()); err != nil || found {
		t.Fatalf("unstarted task found=%t err=%v", found, err)
	}
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	})
	return td, permit
}

func TestProviderSessionRecordBindsExactStart(t *testing.T) {
	td, permit := startedTaskForSession(t)
	ssh := macsession.Observation{Available: true, SessionID: 101257, Attributes: 0x5020}
	if err := td.RecordProviderSession(permit, ssh); err != nil {
		t.Fatal(err)
	}
	record, found, err := td.ReadProviderSessionContext(t.Context())
	if err != nil || !found {
		t.Fatalf("found=%t err=%v", found, err)
	}
	start, err := permit.Record()
	if err != nil {
		t.Fatal(err)
	}
	if record.Session != ssh || record.SpecSHA256 != start.SpecSHA256 || record.MetaSHA256 != start.MetaSHA256 || record.Session.Status() != macsession.StatusNonGUI {
		t.Fatalf("record %+v does not bind start %+v", record, start)
	}
}

// Create-once: a second write cannot replace the provider's session fact.
func TestProviderSessionRecordIsCreateOnce(t *testing.T) {
	td, permit := startedTaskForSession(t)
	ssh := macsession.Observation{Available: true, SessionID: 101257, Attributes: 0x5020}
	if err := td.RecordProviderSession(permit, ssh); err != nil {
		t.Fatal(err)
	}
	if err := td.RecordProviderSession(permit, macsession.Observation{Available: true, Attributes: 0x10}); err == nil {
		t.Fatal("second provider session write replaced the record")
	}
	if again, _, err := td.ReadProviderSessionContext(t.Context()); err != nil || again.Session != ssh {
		t.Fatalf("record changed to %+v: %v", again.Session, err)
	}
}

func TestProviderSessionRecordRefusesInvalidAuthorityAndContent(t *testing.T) {
	s := testStore(t)
	td := preparedTask(t, s)
	if err := td.RecordProviderSession(nil, macsession.Observation{}); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("nil permit err=%v", err)
	}
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = td.RecordProviderSession(permit, macsession.Observation{SessionID: 7}); err == nil {
		t.Fatal("unobserved session data accepted")
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordProviderSession(permit, macsession.Observation{}); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("released permit err=%v", err)
	}
	if err = os.WriteFile(filepath.Join(td.Dir, providerSessionRecordName), []byte(`{"schema_version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, found, err := td.ReadProviderSessionContext(t.Context()); err == nil || found {
		t.Fatalf("invalid record found=%t err=%v", found, err)
	}
}
