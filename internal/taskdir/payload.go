package taskdir

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskquota "github.com/hishamkaram/delegation-layer/internal/task/quota"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/task/rawmanifest"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/interpretationbinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordcodec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stagefile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/stageoutcome"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
)

type payloadStage struct {
	mu          sync.Mutex
	store       *Store
	file        *os.File
	stage, dest string
	digest      hash.Hash
	size        int64
	accepting   bool
	closed      bool
	failure     error
}

func (td *TaskDir) newPayloadStage(name string) (*payloadStage, error) {
	return td.newPayloadStageAt(td.Dir, name)
}

func (td *TaskDir) newPayloadStageAt(dir, name string) (*payloadStage, error) {
	if name == "" || filepath.Base(name) != name || name == "." || name == ".." {
		return nil, task.ErrEvidenceFault
	}
	id, err := randomid.NewRandomID()
	if err != nil {
		return nil, err
	}
	stage := filepath.Join(dir, stagename.Name(id))
	dest := filepath.Join(dir, name)
	if observer, ok := td.store.faultInjector.(StageCreateInjector); ok {
		if err = observer.OnBeforeStageCreate(stage, dest); err != nil {
			return nil, err
		}
	}
	f, err := td.store.createStage(stage, dest, td.store.faultInjector)
	if err != nil {
		return nil, err
	}
	return &payloadStage{store: td.store, file: f, stage: stage, dest: dest, digest: sha256.New(), accepting: true}, nil
}

func (s *payloadStage) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !s.accepting {
		return 0, os.ErrClosed
	}
	if s.failure != nil {
		return 0, s.failure
	}
	if err := stagefile.Write(s.file, p, s.dest, s.store.faultInjector); err != nil {
		s.failure = err
		return 0, err
	}
	n, err := s.digest.Write(p)
	s.size += int64(n)
	s.failure = err
	return n, err
}

func (s *payloadStage) expire() {
	s.mu.Lock()
	s.accepting = false
	s.mu.Unlock()
}

func (s *payloadStage) finish() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.failure
	}
	s.closed = true
	s.accepting = false
	if s.failure == nil {
		s.failure = stagefile.BarrierAndClose(s.file, s.dest, s.store.faultInjector)
		return s.failure
	}
	s.failure = errors.Join(s.failure, s.file.Close())
	return s.failure
}

func (s *payloadStage) discard() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var closeErr error
	if !s.closed {
		s.closed = true
		s.accepting = false
		closeErr = s.file.Close()
	}
	return errors.Join(closeErr, s.store.cleanupStage(s.stage, s.dest, s.store.faultInjector))
}

func (s *payloadStage) descriptor() taskpayload.PayloadDescriptor {
	return taskpayload.PayloadDescriptor{Basename: filepath.Base(s.dest), Length: s.size, SHA256: hex.EncodeToString(s.digest.Sum(nil))}
}

func (td *TaskDir) interpretationInput(seal *exitrecord.ProviderExitRecord) (predicate.Input, error) {
	req, _, _, _, err := td.loadAndValidatePreparedSet()
	if err != nil {
		return predicate.Input{}, err
	}
	input := predicate.Input{Seal: *seal, RequestedConfig: req.RequestedConfig}
	input.Seal.RawManifest = append([]rawmanifest.RawManifestEntry(nil), seal.RawManifest...)
	if target := req.RequestedConfig.ReviewTarget; target != nil {
		copied := *target
		input.RequestedConfig.ReviewTarget = &copied
	}
	if req.PriorSession != nil {
		input.ExpectedSession = tasksession.SessionExpectation{Required: true, ID: req.PriorSession.ConversationID}
	}
	recorded, err := td.ReadProviderIdentity()
	if err == nil {
		input.RecordedSession = &tasksession.SessionIdentity{Provider: recorded.Provider, ConversationID: recorded.ConversationID}
	} else if !task.RecordAbsent(err) {
		return predicate.Input{}, err
	}
	return input, nil
}

func (td *TaskDir) evaluateAndPublishContext(ctx context.Context, interpreter predicate.Interpreter, seal *exitrecord.ProviderExitRecord, spec, meta string) (*taskoutcome.OutcomeRecord, error, error) {
	evidence, err := td.openValidatedEvidence(seal)
	if err != nil {
		return nil, nil, err
	}
	input, err := td.interpretationInput(seal)
	if err != nil {
		return nil, nil, errors.Join(err, evidence.Close())
	}
	stage, err := td.newPayloadStage("result.txt")
	if err != nil {
		return nil, nil, errors.Join(err, evidence.Close())
	}
	interpretation, evalErr := interpreter.Evaluate(input, evidence, stage)
	// The interpreter's capability ends at return. Expire writes before any
	// evidence cleanup or validation so a retained writer cannot append after
	// evaluation has made its decision.
	stage.expire()
	err = errors.Join(evalErr, evidence.Close(), stage.writeFailure(), taskinterpretation.ValidateInterpretation(interpretation), interpretationbinding.Validate(input, interpretation))
	if err != nil {
		return nil, stage.discard(), err
	}
	if interpretation.Verdict == task.VerdictRejected {
		if err = stage.discard(); err != nil {
			return nil, nil, err
		}
		stage, err = td.newPayloadStage("publish.reject")
		if err != nil {
			return nil, nil, err
		}
		if _, err = io.WriteString(stage, interpretation.Refusal); err != nil {
			return nil, stage.discard(), err
		}
	}
	if err = stage.finish(); err != nil {
		return nil, stage.discard(), err
	}
	descriptor := stage.descriptor()
	candidate := taskoutcome.OutcomeRecord{Quota: taskquota.CloneQuotaAdvice(interpretation.Quota), SchemaVersion: task.SchemaVersion, RootID: td.store.RootID, TaskID: td.TaskID, SpecSHA256: spec, MetaSHA256: meta, Predicate: seal.Predicate, EvidenceSHA256: seal.ManifestSHA256, Verdict: interpretation.Verdict, Payload: descriptor, Usage: taskusage.CloneUsageMetadata(interpretation.Usage), Diagnostics: outputdiagnostic.CloneOutputDiagnostics(interpretation.Diagnostics)}
	if err = taskoutcome.ValidateOutcomeRecord(&candidate); err != nil {
		return nil, stage.discard(), err
	}
	data, err := recordcodec.MarshalControl(&candidate)
	if err != nil {
		return nil, stage.discard(), err
	}
	cleanup, err := td.commitPayloadStageContext(ctx, stage)
	if err != nil || cleanup != nil {
		return nil, cleanup, err
	}
	outcome, outCleanup, err := td.commitOutcomeContext(context.WithoutCancel(ctx), &candidate, data)
	return outcome, errors.Join(cleanup, outCleanup), err
}

func (td *TaskDir) commitPayloadStage(stage *payloadStage) (error, error) {
	return td.commitPayloadStageContext(context.Background(), stage)
}

func (td *TaskDir) commitPayloadStageContext(ctx context.Context, stage *payloadStage) (error, error) {
	_, _, cleanup, err := td.store.commitStage(stage.stage, stage.dest, td.store.faultInjector)
	if stageoutcome.Winner(err, cleanup) {
		cleanup = prooferr.JoinOutcome(cleanup, td.store.cleanupPublication(stage.stage, stage.dest, td.store.faultInjector, true))
		if cleanup != nil {
			return cleanup, nil
		}
		err = nil
	}
	if err != nil {
		return cleanup, err
	}
	// The destination directory is already barriered: by commitStage after a
	// fresh link, or by the discarded loser's cleanup after EEXIST. A cleanup
	// failure stops the caller before the outcome is published.
	return cleanup, td.verifyPublishedPayload(ctx, stage.dest, stage.descriptor())
}

func (s *payloadStage) writeFailure() error { s.mu.Lock(); defer s.mu.Unlock(); return s.failure }
