package taskcreation_test

import (
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	admissionpreparation "github.com/hishamkaram/delegation-layer/internal/admission/preparation"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	supervisorconfiguration "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/remoteuse"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/arrivalfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/dispatchfixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/internal/remotefixture"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskcreation"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func TestRemoteDataUseCreationProtectsProviderPreparationAndRefusalLeavesNoUse(t *testing.T) {
	owner, req := remotefixture.Create(t)
	consumer, _, consumerRequest := testsupport.NewAppTestTask(t, false)
	child := *consumerRequest
	child.TaskID, child.CanonicalCwd = strings.Repeat("b", 32), req.CanonicalCwd
	refused := errors.New("provider preparation refused")
	inspected := false
	candidates := profilefixture.Candidates{Prepare: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		inspected = true
		lease, e := owner.AcquireRemoteByteUse(t.Context(), req.TaskID, false, true)
		if lease != nil {
			if closeErr := lease.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
		if !errors.Is(e, task.ErrLockBusy) {
			t.Errorf("provider preparation was not protected: %v", e)
		}
		return providercandidate.ProfileCandidate{}, refused
	}}
	result := taskcreation.CreateTaskContext(t.Context(), supervisorconfiguration.AdmissionSelection{}, taskcreation.CreationOptions{Admission: admissionpreparation.PreparationOptions{Profiles: admissionprofile.NewProfiles(candidates, nil, []string{})}}, consumer, child, []byte("brief"), "")
	if !inspected || !errors.Is(result.Err(), refused) || result.TaskRecord != taskcreation.CreationRecordUnobserved {
		t.Fatalf("preparation result=%+v inspected=%v", result, inspected)
	}
	journal, err := owner.OpenRemoteInputJournalContext(t.Context(), req.TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := journal.Close(); e != nil {
			t.Error(e)
		}
	}()
	names, err := controlRecordNames(t.Context(), journal)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasPrefix(name, "use-") {
			t.Fatalf("refused provider persisted consumer: %s", name)
		}
	}
	lease, err := owner.AcquireRemoteByteUse(t.Context(), req.TaskID, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = lease.Close(); err != nil {
		t.Fatal(err)
	}
}

type remoteUseCreationInterruption struct {
	faultfixture.BaseFaultInjector
	target  string
	failure error
	fired   bool
}

func (f *remoteUseCreationInterruption) OnAfterLinkDirBarrier(destination string) error {
	if destination == f.target && !f.fired {
		f.fired = true
		return f.failure
	}
	return nil
}

func TestRemoteDataUseAmbiguousCreationRetainsDependency(t *testing.T) {
	owner, request := remotefixture.Create(t)
	consumer, _, original := testsupport.NewAppTestTask(t, false)
	req := *original
	req.TaskID, req.CanonicalCwd = strings.Repeat("d", 32), request.CanonicalCwd
	base := supervisorfixturepaths.CanonicalTempDir(t)
	supervisor, configPath := probefixture.Supervisor(t, base)
	dispatch := dispatchfixture.Request(t, consumer.Root, configPath, 0)
	dispatch.TaskID = req.TaskID
	preparation := arrivalfixture.NewGate(t.Context(), 1)
	var adds atomic.Int32
	options := dispatchfixture.Options(dispatch, supervisor, preparation, nil, errors.New("submission must not begin"), &adds)
	injected := errors.New("interrupted after durable task record")
	fault := &remoteUseCreationInterruption{target: filepath.Join(consumer.Root, "tasks", req.TaskID, "task.json"), failure: injected}
	consumer.SetFaultInjector(fault)
	result := taskcreation.CreateTaskContext(t.Context(), dispatch.Selection, options.Creation, consumer, req, []byte("brief"), "")
	consumer.SetFaultInjector(nil)
	if !fault.fired || !errors.Is(result.Err(), injected) || result.TaskRecord != taskcreation.CreationRecordUnknown || result.Submission != nil {
		t.Fatalf("ambiguous creation=%+v fired=%v error=%v", result, fault.fired, result.Err())
	}
	if adds.Load() != 0 {
		t.Fatal("ambiguous creation submitted queue work")
	}
	journal, err := owner.OpenRemoteInputJournalContext(t.Context(), request.TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := journal.Close(); e != nil {
			t.Error(e)
		}
	}()
	use := remoteuse.Record{Root: consumer.Root, RootID: consumer.RootID, TaskID: req.TaskID, Cwd: req.CanonicalCwd}
	name, err := remoteuse.Name(use)
	if err != nil {
		t.Fatal(err)
	}
	var recorded remoteuse.Record
	if err = readControlRecord(journal, name, &recorded); err != nil || recorded != use {
		t.Fatalf("ambiguous use lost: %+v %v", recorded, err)
	}
	lease, err := owner.AcquireRemoteByteUse(t.Context(), request.TaskID, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = lease.Close(); err != nil {
		t.Fatal(err)
	}
}
