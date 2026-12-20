package taskdir

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/providerref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/controlfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
)

func TestProviderIdentityRequiresLiveRunnerAndPrecedesEOF(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	identity := tasksession.SessionIdentity{Provider: "fixture:test", ConversationID: "late-session"}
	if err := td.RecordProviderIdentity(identity); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal(err)
	}
	permit := executionfixture.Consume(t, td.PrepareStart)
	writer, err := td.OpenRawWriter("stdout")
	testassert.Must(t, err)
	testassert.Must(t, td.RecordProviderIdentity(identity))
	first := testfiles.Read(t, filepath.Join(td.Dir, "provider.ref.json"))
	fresh, err := s.OpenTask(td.TaskID)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, fresh.Close()) }()
	got, err := fresh.ReadProviderIdentity()
	testassert.Must(t, err)
	if got.ConversationID != identity.ConversationID {
		t.Fatal("late identity unavailable while raw open")
	}
	if err = fresh.RecordProviderIdentity(identity); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal(err)
	}
	testassert.Must(t, td.RecordProviderIdentity(identity))
	identity.ConversationID = "different"
	if err = td.RecordProviderIdentity(identity); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatal(err)
	}
	if !bytes.Equal(first, testfiles.Read(t, filepath.Join(td.Dir, "provider.ref.json"))) {
		t.Fatal("identity overwritten")
	}
	testassert.Must(t, writer.Close())
	testassert.Must(t, permit.Release())
	if err = td.RecordProviderIdentity(identity); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatal(err)
	}
}

func TestProviderIdentityControlLimitAndBoundaryRetry(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	permit := executionfixture.Consume(t, td.PrepareStart)
	writer, err := td.OpenRawWriter("stdout")
	testassert.Must(t, err)
	t.Cleanup(func() {
		testassert.Must(t, writer.Close())
		testassert.Must(t, permit.Release())
	})
	tooLarge := tasksession.SessionIdentity{Provider: "fixture:test", ConversationID: strings.Repeat("\"", controlrecord.MaxControlRecordSize)}
	if err = td.RecordProviderIdentity(tooLarge); !errors.Is(err, controlrecord.ErrControlRecordTooBig) {
		t.Fatalf("oversized provider identity accepted: %v", err)
	}
	testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.ref.json"))

	req, _, spec, meta, err := td.loadAndValidatePreparedSet()
	testassert.Must(t, err)
	observedAt := "2026-09-14T00:00:00.123456789Z"
	value := controlfixture.ExactEscapedValue(t, func(conversation string) any {
		return providerref.ProviderRefRecord{SchemaVersion: task.SchemaVersion, RootID: s.RootID, TaskID: td.TaskID, SpecSHA256: spec, MetaSHA256: meta, Provider: req.Provider, ConversationID: conversation, ObservedAt: observedAt}
	})
	identity := tasksession.SessionIdentity{Provider: req.Provider, ConversationID: value}
	record := providerref.ProviderRefRecord{SchemaVersion: task.SchemaVersion, RootID: s.RootID, TaskID: td.TaskID, SpecSHA256: spec, MetaSHA256: meta, Provider: req.Provider, ConversationID: value, ObservedAt: observedAt}
	data, err := controlrecord.MarshalCanonical(record)
	testassert.Must(t, err)
	_, cleanup, err := td.store.stageAndCommit(td.Dir, "provider.ref.json", data, nil)
	testassert.Must(t, errors.Join(err, cleanup))
	original := testfiles.Read(t, filepath.Join(td.Dir, "provider.ref.json"))
	if len(original) != controlrecord.MaxControlRecordSize {
		t.Fatalf("provider identity boundary size changed: %d", len(original))
	}
	testassert.Must(t, td.RecordProviderIdentity(identity))
	if !bytes.Equal(original, testfiles.Read(t, filepath.Join(td.Dir, "provider.ref.json"))) {
		t.Fatal("boundary provider identity retry replaced bytes")
	}
}

// A provider identity that contradicts the prepared request is refused only
// once the prepared records it was compared with are proven.
func TestProviderIdentityMismatchFollowsThePreparedProof(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	executionfixture.Consume(t, td.PrepareStart)
	writer, err := td.OpenRawWriter("stdout")
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, writer.Close()) })
	identity := tasksession.SessionIdentity{Provider: "fixture:other", ConversationID: "session"}
	fault := &remoteUseProofFault{directory: td.Dir, armed: true}
	s.SetFaultInjector(fault)
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	if err = td.RecordProviderIdentity(identity); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("provider mismatch over unproven prepared records = %v; want uncertain durability, not an identity mismatch", err)
	}
	fault.armed = false
	if err = td.RecordProviderIdentity(identity); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("provider mismatch over proven prepared records = %v, want an identity mismatch", err)
	}
}
