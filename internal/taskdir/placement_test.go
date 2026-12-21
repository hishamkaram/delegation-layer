package taskdir

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/executionfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/lifetimepath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testfiles"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
)

// custodyRegistrationStore is one production registration writer with its
// reader, digest, and the canonical file it publishes.
type custodyRegistrationStore struct {
	record   func(context.Context, lifetimefacts.LifetimeRegistrationFacts) (*lifetimerecord.LifetimeRegistrationRecord, error)
	read     func(context.Context) (*lifetimerecord.LifetimeRegistrationRecord, error)
	digest   func(context.Context) (string, error)
	path     string
	deadline time.Time
}

const custodyRegistrationBootID = "custody-boot"

func custodyRegistrationStores() map[string]func(*testing.T) custodyRegistrationStore {
	return map[string]func(*testing.T) custodyRegistrationStore{
		"task":    newTaskCustodyRegistrationStore,
		"control": newControlCustodyRegistrationStore,
	}
}

func custodyRegistrationIntent(deadline time.Time) lifetimefacts.LifetimeIntentFacts {
	return lifetimefacts.LifetimeIntentFacts{
		ScopeKind: lifetimerecord.LifetimeScopeProcessGroup,
		Assurance: lifetimerecord.LifetimeAssuranceCooperative,
		ScopePlan: "custody-scope-plan",
		BootID:    custodyRegistrationBootID,
		Deadline:  deadline,
	}
}

func newTaskCustodyRegistrationStore(t *testing.T) custodyRegistrationStore {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Release()) })
	deadline := time.Now().Add(time.Minute).UTC()
	lifetimefixture.Intent(t, td, custodyRegistrationIntent(deadline))
	return custodyRegistrationStore{
		record:   td.RecordLifetimeRegistrationContext,
		read:     td.ReadLifetimeRegistrationContext,
		digest:   td.LifetimeRegistrationDigestContext,
		path:     filepath.Join(td.Dir, lifetimepath.Directory, lifetimepath.RegistrationName),
		deadline: deadline,
	}
}

func newControlCustodyRegistrationStore(t *testing.T) custodyRegistrationStore {
	t.Helper()
	store := storefixture.Open(t, InitStore)
	operationID := strings.Repeat("c", 32)
	control, err := store.OpenInspection(operationID, true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, control.Close()) })
	deadline := time.Now().Add(time.Minute).UTC()
	lifetime, err := NewControlLifetime(control, store.RootID, operationID, lifetimerecord.LifetimeOwnerInspection,
		taskdigest.ComputeSHA256([]byte("custody-control-owner")), deadline)
	testassert.Must(t, err)
	_, err = lifetime.RecordLifetimeIntentContext(t.Context(), custodyRegistrationIntent(deadline))
	testassert.Must(t, err)
	return custodyRegistrationStore{
		record:   lifetime.RecordLifetimeRegistrationContext,
		read:     lifetime.ReadLifetimeRegistrationContext,
		digest:   lifetime.LifetimeRegistrationDigestContext,
		path:     filepath.Join(store.Root, "inspections", operationID, controlpath.RegistrationName),
		deadline: deadline,
	}
}

func (s custodyRegistrationStore) facts(placement *lifetimeplacement.LifetimeCustodyPlacement) lifetimefacts.LifetimeRegistrationFacts {
	return lifetimefacts.LifetimeRegistrationFacts{
		ScopeKind:        lifetimerecord.LifetimeScopeProcessGroup,
		Assurance:        lifetimerecord.LifetimeAssuranceCooperative,
		ScopeID:          "custody-scope",
		BootID:           custodyRegistrationBootID,
		Deadline:         s.deadline,
		CustodyPlacement: placement,
	}
}

func (s custodyRegistrationStore) bytes(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(s.path)
	testassert.Must(t, err)
	return data
}

func custodyTestPlacement(fill string) *lifetimeplacement.LifetimeCustodyPlacement {
	return &lifetimeplacement.LifetimeCustodyPlacement{
		Version:  lifetimeplacement.LifetimeCustodyPlacementVersion,
		PoolRoot: "/var/lib/delegate/pool",
		PoolID:   strings.Repeat(fill, 64),
	}
}

func TestLifetimeRegistrationWritersPersistPlacementSnapshot(t *testing.T) {
	for name, open := range custodyRegistrationStores() {
		t.Run(name, func(t *testing.T) {
			testLifetimeRegistrationWriterPlacementSnapshot(t, open(t))
		})
	}
}

func testLifetimeRegistrationWriterPlacementSnapshot(t *testing.T, store custodyRegistrationStore) {
	t.Helper()
	want := custodyTestPlacement("a")
	callerPlacement := want.Clone()
	record, err := store.record(t.Context(), store.facts(callerPlacement))
	testassert.Must(t, err)
	callerPlacement.PoolID = strings.Repeat("e", 64)
	if record.CustodyPlacement == nil || record.CustodyPlacement == callerPlacement || *record.CustodyPlacement != *want {
		t.Fatalf("returned placement = %+v, want unaliased %+v", record.CustodyPlacement, want)
	}
	record.CustodyPlacement.PoolID = strings.Repeat("f", 64)
	stored, err := store.read(t.Context())
	testassert.Must(t, err)
	if stored.CustodyPlacement == nil || *stored.CustodyPlacement != *want {
		t.Fatalf("stored placement = %+v, want %+v", stored.CustodyPlacement, want)
	}
	published := store.bytes(t)
	if !bytes.Contains(published, []byte(`"custody_placement":{"version":1,"pool_root":"/var/lib/delegate/pool","pool_id":"`+want.PoolID+`"}`)) {
		t.Fatalf("published registration lacks placement: %s", published)
	}
	requireCustodyRegistrationDigest(t, store, published)
	requireCustodyRegistrationReplays(t, store, want, published)
}

// requireCustodyRegistrationReplays accepts only an exact placement replay and
// refuses placement-only conflicts without changing the published bytes.
func requireCustodyRegistrationReplays(t *testing.T, store custodyRegistrationStore, want *lifetimeplacement.LifetimeCustodyPlacement, published []byte) {
	t.Helper()
	replay, err := store.record(t.Context(), store.facts(want.Clone()))
	testassert.Must(t, err)
	if replay.CustodyPlacement == nil || *replay.CustodyPlacement != *want {
		t.Fatalf("replayed placement = %+v, want %+v", replay.CustodyPlacement, want)
	}
	for _, conflict := range []*lifetimeplacement.LifetimeCustodyPlacement{custodyTestPlacement("b"), nil} {
		if _, err = store.record(t.Context(), store.facts(conflict)); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("placement-only replay %+v error = %v, want identity mismatch", conflict, err)
		}
	}
	if after := store.bytes(t); !bytes.Equal(after, published) {
		t.Fatalf("refused replays changed the registration:\n got %s\nwant %s", after, published)
	}
}

func TestLifetimeRegistrationWritersKeepLegacyBytesWithoutPlacement(t *testing.T) {
	for name, open := range custodyRegistrationStores() {
		t.Run(name, func(t *testing.T) {
			store := open(t)
			record, err := store.record(t.Context(), store.facts(nil))
			testassert.Must(t, err)
			if record.CustodyPlacement != nil {
				t.Fatalf("legacy registration placement = %+v, want nil", record.CustodyPlacement)
			}
			published := store.bytes(t)
			if bytes.Contains(published, []byte("custody_placement")) {
				t.Fatalf("legacy registration gained a placement member: %s", published)
			}
			canonical, err := controlrecord.MarshalCanonical(*record)
			testassert.Must(t, err)
			if !bytes.Equal(canonical, published) {
				t.Fatalf("legacy registration bytes are not canonical:\n got %s\nwant %s", published, canonical)
			}
			requireCustodyRegistrationDigest(t, store, published)
			if _, err = store.record(t.Context(), store.facts(custodyTestPlacement("a"))); !errors.Is(err, taskfault.ErrIdentityMismatch) {
				t.Fatalf("placement over a legacy registration error = %v, want identity mismatch", err)
			}
			if after := store.bytes(t); !bytes.Equal(after, published) {
				t.Fatalf("refused placement changed the legacy registration: %s", after)
			}
		})
	}
}

func TestLifetimeRegistrationWritersRefuseInvalidPlacementBeforePublication(t *testing.T) {
	for name, open := range custodyRegistrationStores() {
		t.Run(name, func(t *testing.T) {
			store := open(t)
			invalid := custodyTestPlacement("a")
			invalid.Version = 2
			if _, err := store.record(t.Context(), store.facts(invalid)); !errors.Is(err, taskfault.ErrUnsupportedSchema) {
				t.Fatalf("invalid placement error = %v, want unsupported schema", err)
			}
			if _, err := store.read(t.Context()); !task.RecordAbsent(err) {
				t.Fatalf("invalid placement published a registration: %v", err)
			}
		})
	}
}

func requireCustodyRegistrationDigest(t *testing.T, store custodyRegistrationStore, published []byte) {
	t.Helper()
	digest, err := store.digest(t.Context())
	testassert.Must(t, err)
	if want := taskdigest.ComputeSHA256(published); digest != want {
		t.Fatalf("registration digest = %s, want digest of published bytes %s", digest, want)
	}
}

func TestRecoverySurvivesUnavailableWorkspace(t *testing.T) {
	for _, mode := range []string{"deleted", "renamed"} {
		for _, published := range []bool{false, true} {
			t.Run(mode+map[bool]string{false: "-sealed", true: "-terminal"}[published], func(t *testing.T) {
				s := storefixture.Open(t, InitStore)
				td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
				testassert.Must(t, td.ClaimSession("fixture:test", "historical-cwd"))
				req, _, err := td.PreparedRecords()
				testassert.Must(t, err)
				p := executionfixture.Consume(t, td.PrepareStart)
				testassert.Must(t, td.WriteRawFiles("saved answer", ""))
				seal, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef())
				testassert.Must(t, err)
				testassert.Must(t, p.Release())
				if published {
					executionfixture.Collect(t, td.Collect)
				}
				if mode == "deleted" {
					testassert.Must(t, os.Remove(req.CanonicalCwd))
				} else {
					testassert.Must(t, os.Rename(req.CanonicalCwd, req.CanonicalCwd+"-renamed"))
				}
				out := executionfixture.Collect(t, td.Collect)
				if out.Payload.SHA256 != taskdigest.ComputeSHA256([]byte("saved answer")) {
					t.Fatal("saved result changed")
				}
				insp, err := td.Inspect()
				testassert.Must(t, err)
				if insp.Publication != task.PublicationCommitted {
					t.Fatal("saved result not terminal")
				}
				testassert.Must(t, td.ReleaseSession("fixture:test", "historical-cwd", seal.ManifestSHA256))
			})
		}
	}
}

func TestFreshAuthorityRefusesUnavailableWorkspace(t *testing.T) {
	for _, kind := range []string{"submit", "start"} {
		t.Run(kind, func(t *testing.T) {
			s := storefixture.Open(t, InitStore)
			td := taskfixture.Prepared(t, s.RootID, s.CreateTask)
			req, meta, err := td.PreparedRecords()
			testassert.Must(t, err)
			testassert.Must(t, os.Remove(req.CanonicalCwd))
			if kind == "submit" {
				p, e := td.PrepareSubmission(meta.SupervisorConfig)
				if p != nil || e == nil {
					t.Fatal("new admission with unavailable cwd")
				}
				testfiles.RequireAbsent(t, filepath.Join(td.Dir, "submit.json"))
			} else {
				p, e := td.PrepareStart(0)
				if p != nil || e == nil {
					t.Fatal("new start with unavailable cwd")
				}
				testfiles.RequireAbsent(t, filepath.Join(td.Dir, "provider.start"))
				testfiles.RequireAbsent(t, filepath.Join(td.Dir, "raw"))
			}
		})
	}
}
