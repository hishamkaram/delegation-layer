package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/generationfixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/identityrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
)

func TestMarkedDaemonPublicationPreservesCompleteIdentity(t *testing.T) {
	root, refs := generationfixture.New(t)
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	identity := migration.ForBinding(refs["A"])
	if err := publishDaemonOnlyIdentity(base, identity); err != nil {
		t.Fatal(err)
	}
	got, found, err := identityrecord.ReadDaemon(base)
	if err != nil || !found || got != identity {
		t.Fatalf("daemon publication lost marker or config identity: found=%t got=%+v err=%v", found, got, err)
	}
	truncated := migration.DaemonIdentity{ExecutableIdentity: execidentity.ExecutableIdentityInstalledPathV1, Executable: identity.Executable}
	if publicationErr := publishDaemonOnlyIdentity(base, truncated); publicationErr == nil {
		t.Fatal("marked generation published without canonical config identity")
	}
	after, _, err := identityrecord.ReadDaemon(base)
	if err != nil || after != identity {
		t.Fatalf("invalid publication replaced canonical identity: %+v %v", after, err)
	}
}

func TestHistoricalCanonicalIdentityAcceptsInstalledRuntimeWithoutByteGate(t *testing.T) {
	_, saved := testsupport.LegacyRef(t)
	canonical := migration.ForBinding(saved)
	runtime := saved
	runtime.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	runtime.ClientExecutable, runtime.DaemonExecutable = "/installed/pueue", "/installed/pueued"
	runtime.ClientSHA256, runtime.DaemonSHA256 = "", ""
	if !migration.MatchesCurrent(canonical, migration.ForBinding(runtime), canonical) {
		t.Fatal("installed runtime invented historical generation drift")
	}
	runtime.ConfigDigest = strings.Repeat("f", 64)
	if migration.MatchesCurrent(canonical, migration.ForBinding(runtime), canonical) {
		t.Fatal("changed runtime config relabeled as historical generation")
	}
}

func TestHistoricalGenerationLaunchRefusesBeforeFilesystemOrNativeWork(t *testing.T) {
	root, saved := testsupport.LegacyRef(t)
	client := &Client{binding: saved, runtimeBinding: saved}
	if err := client.validatePrivateGenerationLaunch(root); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) || !errors.Is(err, ErrHistoricalTargetNotReady) || privateRecoveryReason(err) != "historical_target_not_ready" {
		t.Fatalf("historical restart lost its non-retryable refusal: %v", err)
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("historical restart created state: %v", err)
	}
	if err := client.startPrivate(context.Background(), root); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("historical restart passed through native launch: %v", err)
	}
}

func TestAcceptedMigrationTargetCannotBeReplacedByInstalledSelection(t *testing.T) {
	root, refs := generationfixture.New(t)
	base := filepath.Join(root, privatepath.SupervisorDirectory)
	record := migration.Record{SchemaVersion: task.SchemaVersion, Legacy: migration.ForBinding(refs["A"]), Successor: migration.ForBinding(refs["B"])}
	if err := publishPrivateMigrationState(base, record); err != nil {
		t.Fatal(err)
	}
	before := fixturefiles.Read(t, migrationjournal.Path(base))
	replacement := record
	replacement.Successor = migration.ForBinding(refs["C"])
	if err := replacePrivateMigrationRecord(base, record, replacement); !errors.Is(err, protocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("accepted migration target was replaceable: %v", err)
	}
	after := fixturefiles.Read(t, migrationjournal.Path(base))
	if string(after) != string(before) {
		t.Fatal("accepted migration target bytes changed")
	}
}
