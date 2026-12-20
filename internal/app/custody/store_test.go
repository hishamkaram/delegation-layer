package custody_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimeplan "github.com/hishamkaram/delegation-layer/internal/lifetime/plan"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeplacement "github.com/hishamkaram/delegation-layer/internal/task/lifetime/placement"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/workerfixture"

	"github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// custodyContractRecords is the production record store surface these
// composed tests drive through the guardian and then read back.
type custodyContractRecords interface {
	guardiansetup.Records
	LifetimeRegistrationDigestContext(context.Context) (string, error)
	ReadLifetimeWorkerContext(context.Context) (*lifetimerecord.LifetimeWorkerRecord, error)
}

// custodyContractStore is one production store family: task directories or
// inspection control records.
type custodyContractStore struct {
	store            *taskdir.Store
	records          custodyContractRecords
	acquire          func(context.Context) (guardiansetup.Owner, error)
	rootID, taskID   string
	ownerKind        string
	deadline         time.Time
	registrationPath string
	// observedRecords is the store handed to a probe's guardian; only its
	// registration writer is observed for fixture teardown.
	observedRecords func(*custodyFixtureCleanup) guardiansetup.Records
}

func custodyContractStores() map[string]func(*testing.T) custodyContractStore {
	return map[string]func(*testing.T) custodyContractStore{
		"task":       newTaskCustodyContractStore,
		"inspection": newInspectionCustodyContractStore,
	}
}

func newTaskCustodyContractStore(t *testing.T) custodyContractStore {
	t.Helper()
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, request := lifecyclefixture.NewAppTaskInStore(t, store, testsupport.TaskID, false, nil)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	return custodyContractStore{
		store:   store,
		records: td,
		acquire: func(ctx context.Context) (guardiansetup.Owner, error) {
			return td.AcquireLifetimeOwner(ctx)
		},
		rootID: request.RootID, taskID: request.TaskID, ownerKind: lifetimerecord.LifetimeOwnerTask,
		deadline:         time.Now().Add(time.Minute).UTC(),
		registrationPath: filepath.Join(td.Dir, "lifetime", "registration.json"),
		observedRecords: func(cleanup *custodyFixtureCleanup) guardiansetup.Records {
			return taskCustodyRecords{TaskDir: td, cleanup: cleanup}
		},
	}
}

func newInspectionCustodyContractStore(t *testing.T) custodyContractStore {
	t.Helper()
	created := time.Now().UTC()
	store, operation := workerfixture.NewInspectionWorkerOperationWithExitProof(t, created, metarecord.RunnerOwnershipManaged,
		inspectioncontract.WorkerExitProofGuardianWaitV1)
	start, err := operation.ClaimStart(created.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
	request := operation.Request()
	return custodyContractStore{
		store:   store,
		records: operation,
		acquire: func(ctx context.Context) (guardiansetup.Owner, error) {
			return operation.AcquireLifetimeOwner(ctx)
		},
		rootID: request.RootID, taskID: request.TaskID, ownerKind: lifetimerecord.LifetimeOwnerInspection,
		deadline:         operation.Deadline(),
		registrationPath: filepath.Join(store.Root, "inspections", request.TaskID, "lifetime-registration.json"),
		observedRecords: func(cleanup *custodyFixtureCleanup) guardiansetup.Records {
			return inspectionCustodyRecords{Operation: operation, cleanup: cleanup}
		},
	}
}

// custodyContractProbe observes the guardian's scope and worker
// boundaries against the production store at each boundary.
type custodyContractProbe struct {
	store   custodyContractStore
	onScope func()
	// cleanup is set by run before its guardian starts.
	cleanup *custodyFixtureCleanup

	mu                  sync.Mutex
	events              []string
	registrationAtStart *lifetimerecord.LifetimeRegistrationRecord
}

func (p *custodyContractProbe) add(event string) {
	p.mu.Lock()
	p.events = append(p.events, event)
	p.mu.Unlock()
}

func (p *custodyContractProbe) snapshot() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.events)
}

type custodyContractScope struct {
	guardiansetup.Scope
	probe *custodyContractProbe
}

func (s custodyContractScope) DestroyEmpty() error {
	s.probe.add("scope-destroy")
	return s.Scope.DestroyEmpty()
}

func (p *custodyContractProbe) configure(options *guardiansetup.Options) {
	create := options.ScopeFactory
	options.ScopeFactory = func(plan lifetimeplan.Plan) (guardiansetup.Scope, error) {
		p.add("scope")
		if p.onScope != nil {
			p.onScope()
		}
		scope, err := create(plan)
		if err != nil {
			return nil, err
		}
		return custodyContractScope{Scope: scope, probe: p}, nil
	}
	start := options.StartWorker
	options.StartWorker = func(cmd *exec.Cmd) error {
		registration, err := p.store.records.ReadLifetimeRegistrationContext(context.Background())
		p.mu.Lock()
		if err == nil {
			p.registrationAtStart = registration
		}
		p.mu.Unlock()
		p.add("worker-start")
		return start(cmd)
	}
}

func (p *custodyContractProbe) run(t *testing.T, configure func(*guardiansetup.Options)) *testsupport.RecordFixture {
	t.Helper()
	s := p.store
	p.cleanup = newCustodyFixtureCleanup(t, p)
	return testsupport.NewRecordFixture(t, s.rootID, s.taskID, s.ownerKind, s.deadline,
		s.observedRecords(p.cleanup), p.cleanup.acquireOwner(s.acquire),
		func(options *guardiansetup.Options) {
			p.configure(options)
			if configure != nil {
				configure(options)
			}
			// Installed last so it wraps the scenario's retry barrier.
			p.cleanup.wrapFinalizationBackoff(t, options)
		})
}

func completeCustodyContractRun(t *testing.T, fixture *testsupport.RecordFixture) {
	t.Helper()
	fixture.Hello(t)
	fixture.CloseTask(t)
	fixture.ReleaseWorker()
	if err := fixture.WaitRun(t); err != nil {
		t.Fatalf("guardian with production store: %v", err)
	}
}

func readCustodyContractRegistration(t *testing.T, s custodyContractStore) (*lifetimerecord.LifetimeRegistrationRecord, []byte) {
	t.Helper()
	registration, err := s.records.ReadLifetimeRegistrationContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	published, err := os.ReadFile(s.registrationPath)
	if err != nil {
		t.Fatal(err)
	}
	return registration, published
}

// requireCustodyWorkerBinding proves the worker record binds the digest of
// the exact published registration bytes.
func requireCustodyWorkerBinding(t *testing.T, s custodyContractStore, published []byte) {
	t.Helper()
	digest, err := s.records.LifetimeRegistrationDigestContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	worker, err := s.records.ReadLifetimeWorkerContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := taskdigest.ComputeSHA256(published); digest != want || worker.RegistrationSHA256 != want {
		t.Fatalf("registration digest %s, worker binding %s, want published digest %s", digest, worker.RegistrationSHA256, want)
	}
}

func requireCustodyPlacement(t *testing.T, label string, got, want *lifetimeplacement.LifetimeCustodyPlacement) {
	t.Helper()
	if !sameCustodyPlacement(got, want) {
		t.Fatalf("%s placement = %+v, want %+v", label, got, want)
	}
}

func sameCustodyPlacement(first, second *lifetimeplacement.LifetimeCustodyPlacement) bool {
	if first == nil || second == nil {
		return first == nil && second == nil
	}
	return *first == *second
}

func requireCustodyEventOrder(t *testing.T, events []string, ordered ...string) {
	t.Helper()
	previous := -1
	for _, event := range ordered {
		index := slices.Index(events, event)
		if index <= previous {
			t.Fatalf("events %v do not contain %v in order", events, ordered)
		}
		previous = index
	}
}
