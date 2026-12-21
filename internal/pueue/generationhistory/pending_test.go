package generationhistory_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	migrationrecord "github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/rootfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestPrivateSupervisorMigrationPendingClassifiesPersistedFaults(t *testing.T) {
	for _, fixture := range []struct {
		name    string
		payload string
		cause   error
	}{
		{name: "malformed JSON", payload: "}", cause: protocol.ErrBinding},
		{name: "incomplete record", payload: `{"schema_version":1}`, cause: protocol.ErrBinding},
		{name: "unsupported schema", cause: taskfault.ErrUnsupportedSchema},
		{name: "invalid identity", cause: protocol.ErrBinding},
		{name: "unreadable journal", cause: protocol.ErrConfiguration},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			root := materializePrivateMigrationReaderFault(t, fixture.name, fixture.payload)
			pending, err := generationhistory.Pending(root)
			var recovery *recoveryfault.PrivateRecoveryError
			if pending || !errors.As(err, &recovery) || recovery.ReasonCode != "state_unreadable" {
				t.Fatalf("persisted fault lost its public reason: pending=%t err=%v", pending, err)
			}
			if !errors.Is(err, fixture.cause) || !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
				t.Fatalf("persisted fault lost its original cause: %v", err)
			}
			if fixture.name == "malformed JSON" {
				var syntax *json.SyntaxError
				if !errors.As(err, &syntax) {
					t.Fatalf("malformed journal lost its JSON decode cause: %v", err)
				}
			}
		})
	}
}

func materializePrivateMigrationReaderFault(t *testing.T, name, data string) string {
	t.Helper()
	root, bindings := generationfixture.New(t)
	path := migrationjournal.Path(filepath.Join(root, privatepath.SupervisorDirectory))
	if name == "unreadable journal" {
		rootfixture.Directory(t, path)
		return root
	}
	payload := []byte(data)
	if name == "unsupported schema" || name == "invalid identity" {
		record := migrationrecord.Record{SchemaVersion: task.SchemaVersion, Legacy: migrationrecord.ForBinding(bindings["A"]), Successor: migrationrecord.ForBinding(bindings["B"])}
		if name == "unsupported schema" {
			record.SchemaVersion++
		} else {
			record.Legacy.Executable = "relative-daemon"
		}
		var err error
		payload, err = json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
	}
	fixturefiles.WriteBytes(t, path, payload)
	return root
}

func TestPrivateSupervisorMigrationPendingPreservesAbsenceAndInvalidRoot(t *testing.T) {
	root, _ := generationfixture.New(t)
	if pending, err := generationhistory.Pending(root); err != nil || pending {
		t.Fatalf("missing journal became a recovery fault: pending=%t err=%v", pending, err)
	}
	pending, err := generationhistory.Pending("relative-root")
	var recovery *recoveryfault.PrivateRecoveryError
	if pending || !errors.Is(err, protocol.ErrConfiguration) || errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || errors.As(err, &recovery) {
		t.Fatalf("invalid root changed its configuration contract: pending=%t err=%v", pending, err)
	}
}
