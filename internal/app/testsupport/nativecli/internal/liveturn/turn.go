package liveturn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/subprocess"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/turnproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/turnresult"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

// Host provides the current fixture identity without lending the directory pins.
type Host interface {
	Root() string
	RootID() string
	Base() string
	Bin() string
	Client() string
	Daemon() string
	Environment() []string
	RequireIdentity() error
}

type runtimeRestartLiveCodexState uint8

const (
	runtimeRestartLiveCodexUnattempted runtimeRestartLiveCodexState = iota
	runtimeRestartLiveCodexUncertain
	runtimeRestartLiveCodexNotCreated
	runtimeRestartLiveCodexCreated
	runtimeRestartLiveCodexClosed
)

// This handle owns only the opt-in task. The canonical task lifetime remains
// closure authority; its cleanup is a prerequisite of ordinary fixture cleanup.
type Turn struct {
	fixture     Host
	taskID      string
	workspace   string
	evidenceDir string
	state       runtimeRestartLiveCodexState
	// An observation's unresolved cleanup still owns its store/control handles
	// even after the task lifetime closes, so ordinary root deletion must wait.
	observationCleanupErr error
}

func New(t *testing.T, fixture Host) *Turn {
	t.Helper()
	id, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	live := &Turn{fixture: fixture, taskID: id, workspace: filepath.Join(fixture.Base(), "live-codex-workspace"), evidenceDir: filepath.Join(fixture.Base(), "live-codex-evidence")}
	// The state root is a sibling of the provider workspace. Native provider
	// configuration and account data stay at their original user-owned paths.
	for _, path := range []string{live.workspace, live.evidenceDir} {
		if err = os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return live
}

func (l *Turn) Verify(t *testing.T, ctx context.Context) {
	t.Helper()
	brief, err := l.writeRequest()
	if err != nil {
		t.Fatal(err)
	}
	// Admission is invoked once. Unknown creation is never retried or cancelled.
	l.state = runtimeRestartLiveCodexUncertain
	admission, code, err := l.command(ctx, "admission", "dispatch", "--id", l.taskID, "--provider", "codex:exec", "--permission", "read-only", "--budget", "2m", "--interactive=false", "--brief", brief, "--cwd", l.workspace)
	l.recordAdmission(admission)
	if l.state != runtimeRestartLiveCodexCreated {
		t.Fatalf("live Codex task was not created: exit=%d task_record=%s failure=%s", code, admission.TaskRecord, runtimeRestartLiveFailureCode(admission))
	}
	status, statusCode, statusErr := l.command(ctx, "status", "status", l.taskID)
	if statusErr != nil || statusCode != 0 || !l.matchesTask(status) {
		t.Fatalf("live Codex first status failed: exit=%d failure=%s", statusCode, runtimeRestartLiveFailureCode(status))
	}
	if err != nil || code != 0 || admission.Admission != "admitted" {
		t.Fatalf("live Codex admission failed after creation: exit=%d failure=%s", code, runtimeRestartLiveFailureCode(admission))
	}
	outcome, err := l.collect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = l.verifyResult(ctx, outcome); err != nil {
		t.Fatal(err)
	}
	evidence, err := l.awaitClosed(t, ctx)
	if err != nil {
		t.Fatal(err)
	}
	turnproof.Assert(t, evidence)
	t.Logf("live Codex task %s: recovered-receipt admission, fixed result, one capability launch and one provider turn, worker Wait and empty scope verified", l.taskID)
}

func (l *Turn) writeRequest() (string, error) {
	brief := filepath.Join(l.evidenceDir, "brief.md")
	prompt := "Your final response must be exactly the following token, without punctuation or explanation (one terminal newline is allowed):\n\n" + turnresult.Token + "\n\nDo not read files, run tools, change anything, delegate, or recruit another agent. This is a bounded read-only verification task.\n"
	if err := os.WriteFile(brief, []byte(prompt), 0o600); err != nil {
		return "", err
	}
	// Retain the exact selected ID even if admission cannot be decoded. This
	// request identity is not evidence that a task was created.
	identity, err := json.Marshal(struct {
		Root      string `json:"root"`
		RootID    string `json:"root_id"`
		TaskID    string `json:"task_id"`
		Provider  string `json:"provider"`
		Workspace string `json:"workspace"`
	}{Root: l.fixture.Root(), RootID: l.fixture.RootID(), TaskID: l.taskID, Provider: "codex:exec", Workspace: l.workspace})
	if err != nil {
		return "", err
	}
	if err = l.writeEvidence("request", identity); err != nil {
		return "", err
	}
	return brief, nil
}

func (l *Turn) recordAdmission(response controlresponse.Envelope) {
	// This request reserves an explicit ID. DispatchContext carries that ID
	// from validation onward; an omitted or foreign subject is not absence
	// proof for it, even when a response says not_created.
	if response.SchemaVersion != 1 || response.Command != "dispatch" || !l.matchesTask(response) {
		return
	}
	switch response.TaskRecord {
	case "created":
		l.state = runtimeRestartLiveCodexCreated
	case "not_created":
		l.state = runtimeRestartLiveCodexNotCreated
	}
}

func runtimeRestartLiveFailureCode(response controlresponse.Envelope) string {
	if response.Failure != nil {
		return response.Failure.Code
	}
	return response.Status
}

func (l *Turn) matchesTask(response controlresponse.Envelope) bool {
	return response.RootID == l.fixture.RootID() && response.TaskID == l.taskID
}

func (l *Turn) command(ctx context.Context, record string, arguments ...string) (controlresponse.Envelope, int, error) {
	args := append(slices.Clone(arguments), "--root", l.fixture.Root(), "--json")
	command := exec.Command(filepath.Join(l.fixture.Bin(), "delegate"), args...)
	command.Env, command.Dir = l.fixture.Environment(), l.fixture.Base()
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	// The public response's subject check is too late to authorize an effect.
	// Revalidate the original root immediately before the supported command.
	if err := l.requireTaskRoot(ctx); err != nil {
		return controlresponse.Envelope{}, -1, err
	}
	runErr := subprocess.Run(ctx, command)
	code, known := subprocess.ExitCode(runErr)
	if !known {
		return controlresponse.Envelope{}, code, errors.New("live Codex control command completion is unresolved")
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		return response, code, errors.New("live Codex control command returned invalid JSON")
	}
	if record != "" {
		if err := l.writeEvidence(record, stdout.Bytes()); err != nil {
			return response, code, err
		}
	}
	return response, code, nil
}

func (l *Turn) writeEvidence(name string, data []byte) error {
	if l.evidenceDir == "" || !filepath.IsAbs(l.evidenceDir) {
		return errors.New("live Codex evidence directory must be absolute")
	}
	return os.WriteFile(filepath.Join(l.evidenceDir, name+".json"), data, 0o600)
}

func (l *Turn) collect(ctx context.Context) (*taskoutcome.OutcomeRecord, error) {
	for {
		response, code, err := l.command(ctx, "collect", "collect", l.taskID, "--watch", "5s")
		if err != nil || !l.matchesTask(response) {
			return nil, errors.New("live Codex collection failed for the admitted task")
		}
		if runtimeRestartLiveCollectionPending(response, code) {
			continue
		}
		if code != 0 || response.Outcome == nil || response.Outcome.Verdict != task.VerdictCommitted {
			return nil, fmt.Errorf("live Codex did not publish a committed result: exit=%d failure=%s", code, runtimeRestartLiveFailureCode(response))
		}
		return response.Outcome, nil
	}
}

func runtimeRestartLiveCollectionPending(response controlresponse.Envelope, code int) bool {
	return code == 3 && response.Outcome == nil && response.Failure == nil && response.Error == "" &&
		(response.Publication == "unknown" || response.Publication == "pending") && response.Status == ""
}

func (l *Turn) verifyResult(ctx context.Context, outcome *taskoutcome.OutcomeRecord) error {
	if outcome.Predicate.Adapter != "codex:exec" || outcome.Predicate.Mode != "read-only" {
		return errors.New("live result came from a different provider or permission mode")
	}
	descriptor, err := controlrecord.MarshalCanonical(outcome.Payload)
	if err != nil {
		return err
	}
	path := filepath.Join(l.evidenceDir, "expected-payload.json")
	if err = os.WriteFile(path, descriptor, 0o600); err != nil {
		return err
	}
	response, code, err := l.command(ctx, "", "result", "read", l.taskID, "--expected-descriptor", path, "--offset", "0", "--limit", "4096")
	if err != nil || code != 0 || !l.matchesTask(response) || response.ResultRange == nil {
		return errors.New("live Codex verified result read failed")
	}
	result := response.ResultRange
	if err = turnresult.Validate(*result, outcome.Payload); err != nil {
		return err
	}
	data, err := json.Marshal(response)
	if err != nil {
		return err
	}
	return l.writeEvidence("result", data)
}

func (l *Turn) readClosure(ctx context.Context) (taskfacts.TaskEvidence, lifetimeclosure.LifetimeClosure, error) {
	reader, err := l.openTaskRootReader(ctx)
	if err != nil {
		return taskfacts.TaskEvidence{}, lifetimeclosure.LifetimeClosure{}, err
	}
	evidence, readErr := reader.ReadTaskEvidence(ctx, l.taskID)
	if err = errors.Join(readErr, l.closeTaskRootReader(reader), l.fixture.RequireIdentity()); err != nil {
		return evidence, lifetimeclosure.LifetimeClosure{}, err
	}
	if !evidence.Exists {
		return evidence, lifetimeclosure.LifetimeClosure{}, errors.New("admitted live Codex task evidence is absent")
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence.Lifetime)
	return evidence, closure, err
}

func (l *Turn) openTaskRootReader(ctx context.Context) (*taskdir.ReadOnlyStore, error) {
	if err := l.fixture.RequireIdentity(); err != nil {
		return nil, prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, l.fixture.Root(), predicate.Default())
	if err != nil {
		return nil, err
	}
	identityErr := l.fixture.RequireIdentity()
	if reader.RootID() != l.fixture.RootID() {
		identityErr = prooferr.Classify(taskfault.ErrIdentityMismatch, identityErr)
	}
	if identityErr != nil {
		return nil, errors.Join(identityErr, l.closeTaskRootReader(reader))
	}
	return reader, nil
}

func (l *Turn) closeTaskRootReader(reader *taskdir.ReadOnlyStore) error {
	err := reader.Close()
	l.observationCleanupErr = errors.Join(l.observationCleanupErr, err)
	return err
}

func (l *Turn) requireTaskRoot(ctx context.Context) error {
	reader, err := l.openTaskRootReader(ctx)
	if err != nil {
		return err
	}
	return errors.Join(l.closeTaskRootReader(reader), l.fixture.RequireIdentity())
}

func (l *Turn) awaitClosed(t *testing.T, ctx context.Context) (taskfacts.TaskEvidence, error) {
	t.Helper()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		evidence, closure, err := l.readClosure(ctx)
		if err != nil {
			return evidence, err
		}
		if closure.Closed() {
			// These allowlisted facts survive successful fixture cleanup, even
			// if the later scenario assertion fails. Never log raw provider data.
			t.Logf("live Codex closure facts: %s", turnproof.ClosureFacts(evidence, closure))
			data, encodeErr := json.Marshal(struct {
				Evidence taskfacts.TaskEvidence          `json:"evidence"`
				Closure  lifetimeclosure.LifetimeClosure `json:"closure"`
			}{Evidence: evidence, Closure: closure})
			if encodeErr != nil {
				return evidence, encodeErr
			}
			if err = l.writeEvidence("closure", data); err != nil {
				return evidence, err
			}
			l.state = runtimeRestartLiveCodexClosed
			return evidence, nil
		}
		select {
		case <-ctx.Done():
			return evidence, ctx.Err()
		case <-ticker.C:
		}
	}
}

func (l *Turn) Close(t *testing.T, ctx context.Context) error {
	t.Helper()
	if l.observationCleanupErr != nil {
		return l.observationCleanupErr
	}
	switch l.state {
	case runtimeRestartLiveCodexUnattempted, runtimeRestartLiveCodexNotCreated, runtimeRestartLiveCodexClosed:
		return nil
	case runtimeRestartLiveCodexUncertain:
		return errors.New("live Codex task creation is uncertain; retain the fixture without another admission or cancellation")
	case runtimeRestartLiveCodexCreated:
		_, closure, err := l.readClosure(ctx)
		if err != nil {
			return err
		}
		if !closure.Closed() {
			// command rechecks the pinned original root and RootID before
			// invoking cancel; a same-ID response afterward grants no authority.
			response, code, cancelErr := l.command(ctx, "cancel", "cancel", l.taskID)
			if cancelErr != nil || code != 0 || !l.matchesTask(response) {
				return errors.New("owned live Codex task cancellation remains unresolved")
			}
		}
		_, err = l.awaitClosed(t, ctx)
		if err != nil {
			return fmt.Errorf("owned live Codex task closure remains unresolved: %w", err)
		}
		return nil
	}
	return errors.New("live Codex cleanup has an invalid creation state")
}
