package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/resultread"
	"github.com/hishamkaram/delegation-layer/internal/supervisor"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	supervisorfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The overlay adds only fixture code to the candidate runner. Its original
// managed main package, app host, journal, authorizers and routing stay real.
// A native component fault model alone cannot satisfy this regression.
func TestSupervisorRuntimeRestartOrphanPublicCLINative(t *testing.T) {
	ctx, cancel := runtimeRestartOrphanWorkContext(t)
	defer cancel()
	originalEnvironment := os.Environ()
	liveRequested := os.Getenv("DELEGATE_TEST_LIVE_CODEX") == "1"
	if liveRequested {
		requireRuntimeRestartLiveCodexContext(t, ctx)
	}
	client, daemon := requireRuntimeRestartCLINativeContextWithin(t, ctx)
	if err := ctx.Err(); err != nil {
		t.Fatal(err) // Refuse resource creation after prerequisite observation expired.
	}
	fixture := newRuntimeRestartOrphanCLIFixture(t, client, daemon, originalEnvironment, liveRequested)
	var liveCodex *runtimeRestartLiveCodex
	if liveRequested {
		liveCodex = newRuntimeRestartLiveCodex(t, fixture, originalEnvironment)
	}
	fixture.buildWithin(t, ctx)
	fixture.buildOrphanRunner(t, ctx)
	fixture.ensureOwner(t, ctx)
	original := fixture.preflight(t, ctx)
	originalIncarnation := runtimeRestartCLIIncarnation{startup: original, daemon: fixture.executionTarget(t, ctx)}
	token, err := infrastructure.FormatRuntimeRestartReference(original)
	if err != nil {
		t.Fatal(err)
	}
	fault := &runtimeRestartCLIOrphanFault{fixture: fixture}
	t.Cleanup(func() { fault.cleanup(t) })
	if err = os.WriteFile(filepath.Join(fixture.root, ".fixture-restart-crash"), []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	_, initialCode, initialErr := fixture.command(ctx, "restart", "--from-startup", token)
	fault.observe(t, ctx, token)
	t.Logf("managed successor died after its real daemon birth; initial exit=%d cause=%s", initialCode, runtimeRestartCLIErrorClass(initialErr))
	// The public workflow explicitly permits bounded same-token pending replies.
	// Its existing helper still requires ready and refuses every hard failure.
	completed := fixture.restart(t, ctx, original)
	if completed.FromStartup != token {
		t.Fatal("orphan recovery changed the original restart token")
	}
	successor := fixture.verifyRestart(t, ctx, originalIncarnation, completed)
	orphan, err := lifetime.NewProcessRef(fault.witness.DaemonPID, fault.witness.DaemonStart)
	if err != nil {
		t.Fatal(err)
	}
	if err = lifetime.WaitProcessAbsent(ctx, orphan); err != nil {
		t.Fatalf("recovery retained the orphan daemon: %v", err)
	}
	same, err := lifetime.SameProcess(orphan, successor.daemon)
	if err != nil || same {
		t.Fatalf("recovery reused the orphan without real Wait custody: same=%t err=%v", same, err)
	}
	fixture.verifyReplay(t, ctx, originalIncarnation, successor)
	fault.assertRetirementReceipt(t, ctx, token, successor)
	if liveCodex != nil {
		// Admit while the recovered receipt still retains retired_successors;
		// the next ordinary restart legitimately supersedes that receipt.
		liveCodex.verify(t, ctx)
		liveCodex.awaitRuntimeQuiescence(t, ctx)
	}
	// The recovered resident must own a real Wait, including the next shutdown.
	next := fixture.restart(t, ctx, successor.startup)
	fixture.verifyRestart(t, ctx, successor, next)
}

const runtimeRestartLiveCodexToken = "DELEGATE_RUNTIME_RESTART_CODEX_OK"

// Reserve the existing fault cleanup (60s), generic cleanup (90s), isolated
// compiler/protocol drain (40s), and 50s margin before the suite watchdog.
const runtimeRestartOrphanCleanupReserve = 4 * time.Minute

func runtimeRestartOrphanWorkContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	suiteDeadline, _ := t.Deadline()
	deadline, err := runtimeRestartOrphanWorkDeadline(time.Now(), suiteDeadline)
	if err != nil {
		t.Fatal(err) // No fixture directory, build or native process exists yet.
	}
	return context.WithDeadline(t.Context(), deadline)
}

func runtimeRestartOrphanWorkDeadline(now, suiteDeadline time.Time) (time.Time, error) {
	deadline := now.Add(4 * time.Minute)
	if !suiteDeadline.IsZero() {
		latestWork := suiteDeadline.Add(-runtimeRestartOrphanCleanupReserve)
		if !latestWork.After(now) {
			return time.Time{}, errors.New("runtime restart orphan verification has no work allowance after reserving fixture cleanup and compiler drain")
		}
		if latestWork.Before(deadline) {
			deadline = latestWork
		}
	}
	return deadline, nil
}

func TestRuntimeRestartOrphanWorkDeadlineReservesCleanup(t *testing.T) {
	now := time.Date(2026, time.December, 2, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name          string
		suiteDeadline time.Time
		wantWork      time.Duration
	}{
		{name: "no suite watchdog", wantWork: 4 * time.Minute},
		{name: "ample suite time", suiteDeadline: now.Add(30 * time.Minute), wantWork: 4 * time.Minute},
		{name: "clipped work", suiteDeadline: now.Add(6 * time.Minute), wantWork: 2 * time.Minute},
		{name: "only cleanup remains", suiteDeadline: now.Add(4 * time.Minute)},
		{name: "insufficient cleanup", suiteDeadline: now.Add(3 * time.Minute)},
		{name: "expired suite", suiteDeadline: now.Add(-time.Second)},
	} {
		t.Run(test.name, func(t *testing.T) {
			deadline, err := runtimeRestartOrphanWorkDeadline(now, test.suiteDeadline)
			if test.wantWork == 0 {
				if err == nil || !deadline.IsZero() {
					t.Fatal("an exhausted work allowance authorized fixture creation")
				}
				return
			}
			if err != nil || !deadline.Equal(now.Add(test.wantWork)) {
				t.Fatalf("work deadline=%s want=%s err=%v", deadline, now.Add(test.wantWork), err)
			}
		})
	}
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
type runtimeRestartLiveCodex struct {
	fixture     *runtimeRestartCLINative
	taskID      string
	workspace   string
	evidenceDir string
	state       runtimeRestartLiveCodexState
	// An observation's unresolved cleanup still owns its store/control handles
	// even after the task lifetime closes, so ordinary root deletion must wait.
	observationCleanupErr error
}

func newRuntimeRestartOrphanCLIFixture(t *testing.T, client, daemon string, original []string, live bool) *runtimeRestartCLINative {
	t.Helper()
	if !live {
		return newRuntimeRestartCLINative(t, client, daemon)
	}
	home, present := runtimeRestartLiveEnvironmentValue(original, "HOME")
	if !present || !filepath.IsAbs(home) {
		t.Fatal("explicit live Codex verification requires the original absolute native HOME")
	}
	parent, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatalf("explicit live Codex fixture cannot resolve the native HOME: %v", err)
	}
	// Codex owns native temporary/runtime roots, including /tmp. Keep Delegate
	// state in this short owned sibling of native settings and the workspace.
	// The native HOME spelling and all provider settings remain unchanged.
	return newRuntimeRestartCLINativeAtParent(t, client, daemon, parent, ".d-")
}

func requireRuntimeRestartLiveCodexContext(t *testing.T, parent context.Context) {
	t.Helper()
	if os.Getenv("DELEGATE_TEST_PUEUE") == "" || os.Getenv("DELEGATE_TEST_PUEUED") == "" || runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Fatal("explicit live Codex verification requires the supported native Pueue testkit")
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	source, err := infrastructure.CaptureInvocationSource(ctx)
	if err != nil {
		t.Fatalf("explicit live Codex verification requires an outside invocation: %s", runtimeRestartCLIErrorClass(err))
	}
	if _, nested := source.Origin(); nested {
		t.Fatal("explicit live Codex verification cannot run inside a supervised task")
	}
}

func newRuntimeRestartLiveCodex(t *testing.T, fixture *runtimeRestartCLINative, original []string) *runtimeRestartLiveCodex {
	t.Helper()
	if _, err := exec.LookPath("codex"); err != nil {
		t.Fatal("explicit live Codex verification requires the user's installed Codex CLI on the original PATH")
	}
	home, present := runtimeRestartLiveEnvironmentValue(original, "HOME")
	if !present || !filepath.IsAbs(home) {
		t.Fatal("explicit live Codex verification requires the original absolute native HOME")
	}
	fixture.environment = runtimeRestartLiveCodexEnvironment(original, fixture)
	id, err := randomid.NewTaskID()
	if err != nil {
		t.Fatal(err)
	}
	live := &runtimeRestartLiveCodex{fixture: fixture, taskID: id, workspace: filepath.Join(fixture.base, "live-codex-workspace"), evidenceDir: filepath.Join(fixture.base, "live-codex-evidence")}
	// The state root is a sibling of the provider workspace. Native provider
	// configuration and account data stay at their original user-owned paths.
	for _, path := range []string{live.workspace, live.evidenceDir} {
		if err = os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	fixture.closeTasks = func(ctx context.Context) error { return live.close(t, ctx) }
	return live
}

func runtimeRestartLiveCodexEnvironment(original []string, fixture *runtimeRestartCLINative) []string {
	path, _ := runtimeRestartLiveEnvironmentValue(original, "PATH")
	return runtimeRestartCLIEnvironment(original, map[string]string{
		"PATH": fixture.bin + string(os.PathListSeparator) + filepath.Dir(fixture.originalClient) + string(os.PathListSeparator) + path,
	})
}

func runtimeRestartLiveEnvironmentValue(environment []string, name string) (string, bool) {
	for _, entry := range environment {
		key, value, found := strings.Cut(entry, "=")
		if found && key == name {
			return value, true
		}
	}
	return "", false
}

func (l *runtimeRestartLiveCodex) verify(t *testing.T, ctx context.Context) {
	t.Helper()
	brief, err := l.writeRequest()
	if err != nil {
		t.Fatal(err)
	}
	// Admission is invoked once. Unknown creation is never retried or cancelled.
	l.state = runtimeRestartLiveCodexUncertain
	admission, code, err := l.command(ctx, "admission", "dispatch", "--id", l.taskID, "--provider", "codex:exec", "--permission", "read-only", "--budget", "2m", "--brief", brief, "--cwd", l.workspace)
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
	assertRuntimeRestartLiveCodexEvidence(t, evidence)
	t.Logf("live Codex task %s: recovered-receipt admission, fixed result, one capability launch and one provider turn, worker Wait and empty scope verified", l.taskID)
}

func (l *runtimeRestartLiveCodex) writeRequest() (string, error) {
	brief := filepath.Join(l.evidenceDir, "brief.md")
	prompt := "Your final response must be exactly the following token, without punctuation or explanation (one terminal newline is allowed):\n\n" + runtimeRestartLiveCodexToken + "\n\nDo not read files, run tools, change anything, delegate, or recruit another agent. This is a bounded read-only verification task.\n"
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
	}{Root: l.fixture.root, RootID: l.fixture.rootID, TaskID: l.taskID, Provider: "codex:exec", Workspace: l.workspace})
	if err != nil {
		return "", err
	}
	if err = l.writeEvidence("request", identity); err != nil {
		return "", err
	}
	return brief, nil
}

func (l *runtimeRestartLiveCodex) recordAdmission(response Response) {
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

func runtimeRestartLiveFailureCode(response Response) string {
	if response.Failure != nil {
		return response.Failure.Code
	}
	return response.Status
}

func (l *runtimeRestartLiveCodex) matchesTask(response Response) bool {
	return response.RootID == l.fixture.rootID && response.TaskID == l.taskID
}

func (l *runtimeRestartLiveCodex) command(ctx context.Context, record string, arguments ...string) (Response, int, error) {
	args := append(slices.Clone(arguments), "--root", l.fixture.root, "--json")
	command := exec.Command(filepath.Join(l.fixture.bin, "delegate"), args...)
	command.Env, command.Dir = slices.Clone(l.fixture.environment), l.fixture.base
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	// The public response's subject check is too late to authorize an effect.
	// Revalidate the original root immediately before the supported command.
	if err := l.requireTaskRoot(ctx); err != nil {
		return Response{}, -1, err
	}
	runErr := execution.RunScopedCommand(runtimeRestartCLICommandScope{ctx: ctx}, command, execution.CommandHooks{})
	code, known := runtimeRestartCLIExitCode(runErr)
	if !known {
		return Response{}, code, errors.New("live Codex control command completion is unresolved")
	}
	var response Response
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

func (l *runtimeRestartLiveCodex) writeEvidence(name string, data []byte) error {
	if l.evidenceDir == "" || !filepath.IsAbs(l.evidenceDir) {
		return errors.New("live Codex evidence directory must be absolute")
	}
	return os.WriteFile(filepath.Join(l.evidenceDir, name+".json"), data, 0o600)
}

func (l *runtimeRestartLiveCodex) collect(ctx context.Context) (*task.OutcomeRecord, error) {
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

func runtimeRestartLiveCollectionPending(response Response, code int) bool {
	return code == 3 && response.Outcome == nil && response.Failure == nil && response.Error == "" &&
		(response.Publication == "unknown" || response.Publication == "pending") && response.Status == ""
}

func (l *runtimeRestartLiveCodex) verifyResult(ctx context.Context, outcome *task.OutcomeRecord) error {
	if outcome.Predicate.Adapter != "codex:exec" || outcome.Predicate.Mode != "read-only" {
		return errors.New("live result came from a different provider or permission mode")
	}
	descriptor, err := task.MarshalCanonical(outcome.Payload)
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
	if err = validateRuntimeRestartLiveCodexResult(*result, outcome.Payload); err != nil {
		return err
	}
	data, err := json.Marshal(response)
	if err != nil {
		return err
	}
	return l.writeEvidence("result", data)
}

func validateRuntimeRestartLiveCodexResult(result resultread.Range, expected task.PayloadDescriptor) error {
	if result.Descriptor != expected || result.Offset != 0 || !result.EOF || result.NextOffset != expected.Length || int64(len(result.Data)) != expected.Length || task.ComputeSHA256(result.Data) != expected.SHA256 {
		return errors.New("live Codex result descriptor or complete bytes did not validate")
	}
	if strings.TrimSuffix(string(result.Data), "\n") != runtimeRestartLiveCodexToken {
		return errors.New("live Codex did not return the requested harmless token")
	}
	return nil
}

func (l *runtimeRestartLiveCodex) readClosure(ctx context.Context) (taskdir.TaskEvidence, task.LifetimeClosure, error) {
	reader, err := l.openTaskRootReader(ctx)
	if err != nil {
		return taskdir.TaskEvidence{}, task.LifetimeClosure{}, err
	}
	evidence, readErr := reader.ReadTaskEvidence(ctx, l.taskID)
	if err = errors.Join(readErr, l.closeTaskRootReader(reader), l.fixture.requireDeletionIdentity()); err != nil {
		return evidence, task.LifetimeClosure{}, err
	}
	if !evidence.Exists {
		return evidence, task.LifetimeClosure{}, errors.New("admitted live Codex task evidence is absent")
	}
	closure, err := task.ResolveLifetimeClosure(evidence.Lifetime)
	return evidence, closure, err
}

func (l *runtimeRestartLiveCodex) openTaskRootReader(ctx context.Context) (*taskdir.ReadOnlyStore, error) {
	if err := l.fixture.requireDeletionIdentity(); err != nil {
		return nil, errors.Join(task.ErrIdentityMismatch, err)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, l.fixture.root, predicate.Default())
	if err != nil {
		return nil, err
	}
	identityErr := l.fixture.requireDeletionIdentity()
	if reader.RootID() != l.fixture.rootID {
		identityErr = errors.Join(task.ErrIdentityMismatch, identityErr)
	}
	if identityErr != nil {
		return nil, errors.Join(identityErr, l.closeTaskRootReader(reader))
	}
	return reader, nil
}

func (l *runtimeRestartLiveCodex) closeTaskRootReader(reader *taskdir.ReadOnlyStore) error {
	err := reader.Close()
	l.observationCleanupErr = errors.Join(l.observationCleanupErr, err)
	return err
}

func (l *runtimeRestartLiveCodex) requireTaskRoot(ctx context.Context) error {
	reader, err := l.openTaskRootReader(ctx)
	if err != nil {
		return err
	}
	return errors.Join(l.closeTaskRootReader(reader), l.fixture.requireDeletionIdentity())
}

func (l *runtimeRestartLiveCodex) awaitClosed(t *testing.T, ctx context.Context) (taskdir.TaskEvidence, error) {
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
			t.Logf("live Codex closure facts: %s", runtimeRestartLiveCodexClosureFacts(evidence, closure))
			data, encodeErr := json.Marshal(struct {
				Evidence taskdir.TaskEvidence `json:"evidence"`
				Closure  task.LifetimeClosure `json:"closure"`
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

func (l *runtimeRestartLiveCodex) close(t *testing.T, ctx context.Context) error {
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

// Native lifetime closure is necessary, but runtime maintenance also requires
// released canonical owners and no active queue or auxiliary work. Observe that
// existing root-wide contract before starting the next normal restart.
func (l *runtimeRestartLiveCodex) awaitRuntimeQuiescence(t *testing.T, ctx context.Context) {
	t.Helper()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for observations := 1; ; observations++ {
		err := l.observeRuntimeQuiescence(ctx)
		if err == nil {
			t.Logf("live Codex task %s: root-wide canonical runtime quiescence verified after %d observations", l.taskID, observations)
			return
		}
		if !supervisor.MaintenanceBusy(err) {
			t.Fatalf("post-Codex runtime quiescence failed: observations=%d class=%s cleanup_fault=%t", observations, runtimeRestartCLIErrorClass(err), taskdir.CleanupFault(err))
		}
		// Reobserve actual readiness; no elapsed interval establishes closure.
		select {
		case <-ctx.Done():
			t.Fatalf("post-Codex runtime remained canonically busy: observations=%d class=%s", observations, runtimeRestartCLIErrorClass(ctx.Err()))
		case <-ticker.C:
		}
	}
}

func (l *runtimeRestartLiveCodex) observeRuntimeQuiescence(ctx context.Context) (resultErr error) {
	if l.state != runtimeRestartLiveCodexClosed {
		return task.ErrInvalidPermit
	}
	defer func() {
		if taskdir.CleanupFault(resultErr) {
			l.observationCleanupErr = errors.Join(l.observationCleanupErr, resultErr)
		}
	}()
	if err := l.fixture.requireDeletionIdentity(); err != nil {
		return err
	}
	err := pueue.WithExistingBootstrapLockContext(ctx, l.fixture.root, l.observeRuntimeQuiescenceWithLock)
	return errors.Join(err, l.fixture.requireDeletionIdentity())
}

func (l *runtimeRestartLiveCodex) observeRuntimeQuiescenceWithLock(ctx context.Context) (resultErr error) {
	if err := pueue.RequireRuntimeRestartBootstrap(ctx, l.fixture.root); err != nil {
		return err
	}
	if err := l.fixture.requireDeletionIdentity(); err != nil {
		return err
	}
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, l.fixture.root, predicate.Default())
	if err != nil {
		return err
	}
	defer func() {
		if cleanupRetainsStore(resultErr, store) {
			l.observationCleanupErr = errors.Join(l.observationCleanupErr, resultErr)
			return // The existing cleanup handle still borrows this exact store.
		}
		closeErr := store.Close()
		l.observationCleanupErr = errors.Join(l.observationCleanupErr, closeErr)
		resultErr = errors.Join(resultErr, closeErr)
	}()
	if store.RootID != l.fixture.rootID {
		return task.ErrIdentityMismatch
	}
	binding, found, err := pueue.ReadPrivateSupervisorBinding(l.fixture.root)
	if err != nil || !found || binding.ClientExecutable != l.fixture.originalClient || binding.DaemonExecutable != l.fixture.originalDaemon {
		return errors.Join(task.ErrIdentityMismatch, err)
	}
	client, bindErr := pueue.BindSaved(ctx, binding, pueue.Options{Environment: l.fixture.environment, ControlOwnerExecutable: filepath.Join(l.fixture.bin, "delegate-run"), WaitForPendingClose: true})
	if client != nil {
		defer func() {
			closeErr := client.CloseAfterPending(resultErr)
			l.observationCleanupErr = errors.Join(l.observationCleanupErr, closeErr)
			resultErr = errors.Join(resultErr, closeErr)
		}()
	}
	if bindErr != nil {
		return bindErr
	}
	snapshot, err := client.Snapshot(ctx)
	if err != nil {
		return err
	}
	return supervisor.CheckRuntimeQuiescence(ctx, store, binding, snapshot.Jobs)
}

func assertRuntimeRestartLiveCodexEvidence(t *testing.T, evidence taskdir.TaskEvidence) {
	t.Helper()
	life := evidence.Lifetime
	closure, err := task.ResolveLifetimeClosure(life)
	if err != nil || closure.Kind != task.LifetimeClosureRegisteredNative || closure.Reference != task.LifetimeClosureReferenceWorkerWait {
		t.Fatalf("live Codex lacks canonical native worker closure: kind=%s", closure.Kind)
	}
	if err = validateRuntimeRestartLiveCodexLaunches(evidence); err != nil {
		t.Fatal(err)
	}
	assertRuntimeRestartLiveCodexWorkerWait(t, life)
}

// For this noninteractive, unmanaged Codex task, Fresh runs one exec --help
// capability command in the same guardian scope before Run starts one provider
// turn. Both native Starts belong to the canonical launch set. There is no
// version probe (probe.inspectRuntimeWithHelp) or workspace baseline command.
func validateRuntimeRestartLiveCodexLaunches(evidence taskdir.TaskEvidence) error {
	const expectedScopeLaunches = 2 // One required capability command + one turn.
	life := evidence.Lifetime
	if evidence.Started == nil || len(life.Launches) != expectedScopeLaunches {
		return errors.New("live Codex requires its provider started receipt and exactly one capability launch plus one provider turn")
	}
	if life.Termination == nil || !life.Termination.ScopeEmpty || life.Termination.LaunchCount != expectedScopeLaunches {
		return errors.New("live Codex requires empty-scope termination covering both capability and provider launches")
	}
	return nil
}

func runtimeRestartLiveCodexClosureFacts(evidence taskdir.TaskEvidence, closure task.LifetimeClosure) string {
	life := evidence.Lifetime
	var terminated uint64
	empty := false
	if life.Termination != nil {
		terminated, empty = life.Termination.LaunchCount, life.Termination.ScopeEmpty
	}
	wait, exit := "missing", "missing"
	if life.WorkerWait != nil {
		wait = string(life.WorkerWait.Result)
		if life.WorkerWait.ExitCode != nil {
			exit = fmt.Sprint(*life.WorkerWait.ExitCode)
		}
	}
	return fmt.Sprintf("task=%s started=%t scope_launches=%d termination=%t terminated_launches=%d scope_empty=%t worker_wait=%s worker_wait_exit=%s closure=%s reference=%s", evidence.TaskID, evidence.Started != nil, len(life.Launches), life.Termination != nil, terminated, empty, wait, exit, closure.Kind, closure.Reference)
}

func assertRuntimeRestartLiveCodexWorkerWait(t *testing.T, life task.LifetimeEvidence) {
	t.Helper()
	if life.Worker == nil || life.WorkerWait == nil || life.WorkerWait.Result != task.LifetimeWorkerWaitSuccess || life.WorkerWait.ExitCode == nil || *life.WorkerWait.ExitCode != 0 || life.WorkerWait.ChildPID != life.Worker.PID {
		t.Fatal("live Codex managed worker did not report its actual successful Wait")
	}
}

func TestRuntimeRestartLiveCodexEnvironmentPreservesNativeConfiguration(t *testing.T) {
	original := []string{"HOME=/native-home", "PATH=/native-bin", "XDG_CONFIG_HOME=/native-config", "CODEX_HOME=/native-codex", "OPENAI_API_KEY=synthetic-test-value"}
	fixture := &runtimeRestartCLINative{bin: "/candidate-bin", originalClient: "/selected-pueue/pueue"}
	environment := runtimeRestartLiveCodexEnvironment(original, fixture)
	for _, entry := range original {
		key, expected, _ := strings.Cut(entry, "=")
		if key == "PATH" {
			continue
		}
		if got, present := runtimeRestartLiveEnvironmentValue(environment, key); !present || got != expected {
			t.Fatalf("live environment changed native %s", key)
		}
	}
	if _, present := runtimeRestartLiveEnvironmentValue(environment, "XDG_DATA_HOME"); present {
		t.Fatal("live environment invented an absent native configuration variable")
	}
	if !slices.Equal(original, []string{"HOME=/native-home", "PATH=/native-bin", "XDG_CONFIG_HOME=/native-config", "CODEX_HOME=/native-codex", "OPENAI_API_KEY=synthetic-test-value"}) {
		t.Fatal("live environment construction mutated the caller's native environment")
	}
}

func TestRuntimeRestartLiveCodexFixtureUsesNativeHomeOnlyWhenRequested(t *testing.T) {
	home := t.TempDir()
	alias := filepath.Join(t.TempDir(), "native-home")
	if err := os.Symlink(home, alias); err != nil {
		t.Fatal(err)
	}
	canonicalHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(home, "native-settings")
	settings := []byte("owned by the native user")
	if err = os.WriteFile(marker, settings, 0o600); err != nil {
		t.Fatal(err)
	}
	original := []string{"HOME=" + alias, "CODEX_HOME=" + filepath.Join(home, ".codex"), "TMPDIR=" + filepath.Join(home, "runtime")}
	snapshot := slices.Clone(original)
	for _, live := range []bool{false, true} {
		var base string
		t.Run(map[bool]string{false: "default", true: "explicit live"}[live], func(t *testing.T) {
			fixture := newRuntimeRestartOrphanCLIFixture(t, "/selected/pueue", "/selected/pueued", original, live)
			base = fixture.base
			parent, prefix := canonicalHome, ".d-"
			if !live {
				parent, err = filepath.EvalSymlinks("/tmp")
				if err != nil {
					t.Fatal(err)
				}
				prefix = "dlr-"
			}
			assertRuntimeRestartCLIFixturePlacement(t, fixture, parent, prefix)
		})
		if _, statErr := os.Lstat(base); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("constructor cleanup did not remove only its owned base: %v", statErr)
		}
	}
	if !slices.Equal(original, snapshot) {
		t.Fatal("fixture selection changed the original native provider environment")
	}
	if got, readErr := os.ReadFile(marker); readErr != nil || !bytes.Equal(got, settings) {
		t.Fatalf("fixture cleanup changed native user settings: %v", readErr)
	}
}

func assertRuntimeRestartCLIFixturePlacement(t *testing.T, fixture *runtimeRestartCLINative, parent, prefix string) {
	t.Helper()
	if filepath.Dir(fixture.base) != parent || !strings.HasPrefix(filepath.Base(fixture.base), prefix) || fixture.root != filepath.Join(fixture.base, "state") || fixture.bin != filepath.Join(fixture.base, "bin") {
		t.Fatal("fixture changed its selected canonical parent or owned state/install layout")
	}
	parentInfo, err := os.Stat(parent)
	if err != nil || fixture.parentInfo == nil || !os.SameFile(parentInfo, fixture.parentInfo) {
		t.Fatalf("constructor did not retain the selected native parent identity: %v", err)
	}
	if err = fixture.requireDeletionIdentity(); err != nil {
		t.Fatalf("constructor did not pin its owned base for cleanup: %v", err)
	}
}

func TestRuntimeRestartLiveCodexResultRequiresCompleteBoundToken(t *testing.T) {
	for _, variant := range []string{"token", "newline", "changed bytes", "partial range", "different authenticated answer"} {
		t.Run(variant, func(t *testing.T) {
			data := []byte(runtimeRestartLiveCodexToken)
			if variant == "newline" {
				data = append(data, '\n')
			}
			expected := task.PayloadDescriptor{Basename: "result.txt", Length: int64(len(data)), SHA256: task.ComputeSHA256(data)}
			result := resultread.Range{Descriptor: expected, Data: slices.Clone(data), NextOffset: expected.Length, EOF: true}
			switch variant {
			case "token", "newline":
			case "changed bytes":
				result.Data[0] = 'X'
			case "partial range":
				result.EOF = false
			case "different authenticated answer":
				result.Data = []byte("OTHER_HARMLESS_TOKEN")
				expected.Length, expected.SHA256 = int64(len(result.Data)), task.ComputeSHA256(result.Data)
				result.Descriptor, result.NextOffset = expected, expected.Length
			default:
				t.Fatal("unknown result fixture")
			}
			err := validateRuntimeRestartLiveCodexResult(result, expected)
			wantValid := variant == "token" || variant == "newline"
			if (err == nil) != wantValid {
				t.Fatalf("result acceptance=%t want=%t", err == nil, wantValid)
			}
		})
	}
}

func TestRuntimeRestartLiveCodexAdmissionRequiresBoundSubject(t *testing.T) {
	id := strings.Repeat("a", 32)
	if err := task.ValidateTaskID(id); err != nil {
		t.Fatal(err)
	}
	rootID, err := randomid.NewRootID()
	if err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{"created", "not created", "foreign root", "foreign task", "omitted task", "wrong command", "wrong schema"} {
		t.Run(variant, func(t *testing.T) {
			live := runtimeRestartLiveCodex{fixture: &runtimeRestartCLINative{rootID: rootID}, taskID: id, state: runtimeRestartLiveCodexUncertain}
			response := Response{SchemaVersion: 1, Command: "dispatch", RootID: rootID, TaskID: id, TaskRecord: "not_created"}
			want := runtimeRestartLiveCodexUncertain
			switch variant {
			case "created":
				response.TaskRecord, want = "created", runtimeRestartLiveCodexCreated
			case "not created":
				want = runtimeRestartLiveCodexNotCreated
			case "foreign root":
				response.RootID = "other-root"
			case "foreign task":
				response.TaskID = strings.Repeat("b", 32)
			case "omitted task":
				response.TaskID = ""
			case "wrong command":
				response.Command = "status"
			case "wrong schema":
				response.SchemaVersion = 2
			default:
				t.Fatal("unknown admission fixture")
			}
			live.recordAdmission(response)
			if live.state != want {
				t.Fatalf("admission state=%d want=%d", live.state, want)
			}
		})
	}
}

func TestRuntimeRestartLiveCodexCountsCapabilityAndSingleTurn(t *testing.T) {
	for _, variant := range []string{"capability and one turn", "missing capability", "extra turn", "missing provider receipt", "incomplete termination", "nonempty scope"} {
		t.Run(variant, func(t *testing.T) {
			// Independently pin this scenario's two required native commands;
			// canonical identity/digest validation is owned by readClosure.
			evidence := taskdir.TaskEvidence{Started: &task.ProviderStartedRecord{}, Lifetime: task.LifetimeEvidence{
				Launches:    make([]task.LifetimeLaunchRecord, 2),
				Termination: &task.LifetimeTerminationRecord{LaunchCount: 2, ScopeEmpty: true},
			}}
			switch variant {
			case "capability and one turn":
			case "missing capability":
				evidence.Lifetime.Launches = evidence.Lifetime.Launches[:1]
				evidence.Lifetime.Termination.LaunchCount = 1
			case "extra turn":
				evidence.Lifetime.Launches = append(evidence.Lifetime.Launches, task.LifetimeLaunchRecord{})
				evidence.Lifetime.Termination.LaunchCount = 3
			case "missing provider receipt":
				evidence.Started = nil
			case "incomplete termination":
				evidence.Lifetime.Termination.LaunchCount = 1
			case "nonempty scope":
				evidence.Lifetime.Termination.ScopeEmpty = false
			default:
				t.Fatal("unknown launch fixture")
			}
			err := validateRuntimeRestartLiveCodexLaunches(evidence)
			if (err == nil) != (variant == "capability and one turn") {
				t.Fatalf("scenario launch acceptance=%t: %v", err == nil, err)
			}
		})
	}
}

func TestRuntimeRestartLiveCodexQuiescenceRequiresClosedTask(t *testing.T) {
	for _, state := range []runtimeRestartLiveCodexState{runtimeRestartLiveCodexUnattempted, runtimeRestartLiveCodexUncertain, runtimeRestartLiveCodexNotCreated, runtimeRestartLiveCodexCreated} {
		live := runtimeRestartLiveCodex{state: state}
		if err := live.observeRuntimeQuiescence(t.Context()); !errors.Is(err, task.ErrInvalidPermit) {
			t.Fatalf("unclosed/unknown task gained runtime observation authority: state=%d err=%v", state, err)
		}
	}
}

func TestRuntimeRestartLiveCodexQuiescenceCleanupBlocksRootDeletion(t *testing.T) {
	unresolved := errors.New("fixture runtime observation cleanup is unresolved")
	live := runtimeRestartLiveCodex{state: runtimeRestartLiveCodexClosed, observationCleanupErr: unresolved}
	if err := live.close(t, t.Context()); !errors.Is(err, unresolved) {
		t.Fatalf("closed task hid an owned runtime observation cleanup failure: %v", err)
	}
}

func TestRuntimeRestartLiveCodexTaskControlRequiresOriginalRoot(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("finite control marker fixture requires a supported Unix host")
	}
	for _, variant := range []string{"replaced valid root", "different original RootID"} {
		t.Run(variant, func(t *testing.T) {
			live, foreign, marker := runtimeRestartLiveCodexRootGuardFixture(t)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			assertRuntimeRestartLiveCodexOriginalRoot(t, ctx, live, marker)
			if variant == "replaced valid root" {
				replaceRuntimeRestartLiveCodexRoot(t, live.fixture.root, foreign.Root)
			} else {
				// Independently exercise the RootID boundary even when the pinned
				// directory itself is unchanged and contains a valid open task.
				live.fixture.rootID = foreign.RootID
			}
			if _, _, err := live.readClosure(ctx); err == nil {
				t.Error("same open task ID in a foreign root supplied closure evidence")
			}
			if err := live.close(t, ctx); err == nil {
				t.Error("foreign task root supplied cancellation authority")
			}
			if _, _, err := live.command(ctx, "", "cancel", live.taskID); err == nil {
				t.Error("live control command accepted a foreign root before its effect")
			}
			if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("foreign-root refusal occurred after cancellation/control was invoked: %v", err)
			}
		})
	}
}

func runtimeRestartLiveCodexRootGuardFixture(t *testing.T) (*runtimeRestartLiveCodex, *taskdir.Store, string) {
	t.Helper()
	original, td, _ := newAppTestTask(t, false)
	foreign, foreignTask, _ := newAppTestTask(t, false)
	if original.RootID == foreign.RootID || td.TaskID != foreignTask.TaskID {
		t.Fatal("root guard fixture requires distinct legitimate roots with the same open task ID")
	}
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "control-started")
	program := "#!/bin/sh\nset -eu\nprintf '%s\\n' \"$1\" >> \"$DELEGATE_TEST_TASK_CONTROL_MARKER\"\nprintf '{\"schema_version\":1,\"command\":\"%s\",\"root_id\":\"" + original.RootID + "\",\"task_id\":\"" + td.TaskID + "\"}\\n' \"$1\"\nif [ \"$1\" = cancel ]; then exit 1; fi\n"
	if err := os.WriteFile(filepath.Join(bin, "delegate"), []byte(program), 0o700); err != nil {
		t.Fatal(err)
	}
	fixture := &runtimeRestartCLINative{
		root: original.Root, rootID: original.RootID, bin: bin,
		environment: runtimeRestartCLIEnvironment(os.Environ(), map[string]string{"DELEGATE_TEST_TASK_CONTROL_MARKER": marker}),
	}
	fixture.pinRoot(t)
	t.Cleanup(func() {
		if err := fixture.closePins(); err != nil {
			t.Error(err)
		}
	})
	return &runtimeRestartLiveCodex{fixture: fixture, taskID: td.TaskID, evidenceDir: t.TempDir(), state: runtimeRestartLiveCodexCreated}, foreign, marker
}

func TestRuntimeRestartLiveCodexEvidenceRequiresAbsoluteDirectory(t *testing.T) {
	scratch := t.TempDir()
	// Even a counterexample without the directory guard can write only inside
	// this owned scratch tree; no failed test can leave diagnostics in the repo.
	t.Chdir(scratch)
	relative := filepath.Join("relative", "evidence")
	if err := os.MkdirAll(relative, 0o700); err != nil {
		t.Fatal(err)
	}
	expired := filepath.Join(scratch, "expired")
	if err := os.Mkdir(expired, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(expired); err != nil {
		t.Fatal(err)
	}
	data := []byte("{\"fixture\":true}\n")
	for _, directory := range []string{"", relative, expired} {
		live := runtimeRestartLiveCodex{evidenceDir: directory}
		if err := live.writeEvidence("probe", data); err == nil {
			t.Errorf("unavailable evidence directory %q accepted a diagnostic write", directory)
		}
		if _, err := os.Lstat(filepath.Join(directory, "probe.json")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("refused evidence location %q retained an unexpected file: %v", directory, err)
		}
	}
	owned := filepath.Join(scratch, "owned")
	if err := os.Mkdir(owned, 0o700); err != nil {
		t.Fatal(err)
	}
	live := runtimeRestartLiveCodex{evidenceDir: owned}
	if err := live.writeEvidence("probe", data); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(owned, "probe.json")); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("owned evidence directory did not retain the exact diagnostic: %v", err)
	}
}

func assertRuntimeRestartLiveCodexOriginalRoot(t *testing.T, ctx context.Context, live *runtimeRestartLiveCodex, marker string) {
	t.Helper()
	evidence, closure, err := live.readClosure(ctx)
	if err != nil || !evidence.Exists || evidence.TaskID != live.taskID || closure.Closed() {
		t.Fatalf("original open-task owner could not read its canonical evidence: %v", err)
	}
	response, code, err := live.command(ctx, "", "status", live.taskID)
	if err != nil || code != 0 || !live.matchesTask(response) {
		t.Fatalf("original task root could not invoke bounded control: exit=%d err=%v", code, err)
	}
	if data, readErr := os.ReadFile(marker); readErr != nil || string(data) != "status\n" {
		t.Fatalf("positive control did not prove its finite command invocation: %v", readErr)
	}
	if err = os.Remove(marker); err != nil {
		t.Fatal(err)
	}
}

func replaceRuntimeRestartLiveCodexRoot(t *testing.T, original, foreign string) {
	t.Helper()
	backup := original + ".original"
	originalMoved, foreignMoved := false, false
	t.Cleanup(func() {
		if foreignMoved {
			if err := os.Rename(original, foreign); err != nil {
				t.Error(err)
				return
			}
		}
		if originalMoved {
			if err := os.Rename(backup, original); err != nil {
				t.Error(err)
			}
		}
	})
	if err := os.Rename(original, backup); err != nil {
		t.Fatal(err)
	}
	originalMoved = true
	if err := os.Rename(foreign, original); err != nil {
		t.Fatal(err)
	}
	foreignMoved = true
}

type runtimeRestartCLIOrphanWitness struct {
	From, Successor         string
	OwnerPID, DaemonPID     int
	OwnerStart, DaemonStart string
}
type runtimeRestartCLIOrphanFault struct {
	fixture *runtimeRestartCLINative
	witness runtimeRestartCLIOrphanWitness
}

type runtimeRestartOrphanRetirementReceipt struct {
	From              pueue.RuntimeRestartReference        `json:"from"`
	Successor         pueue.RuntimeRestartReference        `json:"successor"`
	Phase             pueue.RuntimeRestartPhase            `json:"phase"`
	NewPID            int                                  `json:"new_pid"`
	NewProcessStart   string                               `json:"new_process_start"`
	RetiredSuccessors []runtimeRestartOrphanRetiredWitness `json:"retired_successors"`
}

type runtimeRestartOrphanRetiredWitness struct {
	Successor       pueue.RuntimeRestartReference `json:"successor"`
	NewPID          int                           `json:"new_pid"`
	NewProcessStart string                        `json:"new_process_start"`
}

func (f *runtimeRestartCLIOrphanFault) assertRetirementReceipt(t *testing.T, ctx context.Context, from string, current runtimeRestartCLIIncarnation) {
	t.Helper()
	currentToken, err := infrastructure.FormatRuntimeRestartReference(current.startup)
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := f.readRetirementReceipt(ctx, pueue.RuntimeRestartReference(from))
	if err != nil {
		t.Fatalf("retained retirement receipt unavailable: %s", runtimeRestartCLIErrorClass(err))
	}
	if receipt.From != pueue.RuntimeRestartReference(from) || receipt.Phase != pueue.RuntimeRestartReady || receipt.Successor != pueue.RuntimeRestartReference(currentToken) || len(receipt.RetiredSuccessors) != 1 {
		t.Fatal("recovery lost its original operation, current ready owner or single retirement witness")
	}
	retired := receipt.RetiredSuccessors[0]
	if retired.Successor != pueue.RuntimeRestartReference(f.witness.Successor) {
		t.Fatal("retirement witness names a different failed successor")
	}
	assertRuntimeRestartOrphanBirth(t, retired.NewPID, retired.NewProcessStart, f.witness.DaemonPID, f.witness.DaemonStart)
	assertRuntimeRestartOrphanBirth(t, receipt.NewPID, receipt.NewProcessStart, current.daemon.PID(), current.daemon.StartToken())
	t.Log("ready receipt retains the original From, exact S1/D1 retirement witness and current S2/D2")
}

func (f *runtimeRestartCLIOrphanFault) readRetirementReceipt(ctx context.Context, from pueue.RuntimeRestartReference) (runtimeRestartOrphanRetirementReceipt, error) {
	var receipt runtimeRestartOrphanRetirementReceipt
	if err := f.fixture.requireDeletionIdentity(); err != nil {
		return receipt, err
	}
	err := pueue.WithExistingBootstrapLockContext(ctx, f.fixture.root, func(locked context.Context) error {
		// Control validates the complete record under this same actual EX. The
		// fixture projection only checks the retained private witness payload;
		// it is neither another validator nor lifecycle/recovery authority.
		if _, err := pueue.ObservePrivateRuntimeRestart(locked, f.fixture.root, from); err != nil {
			return err
		}
		data, err := os.ReadFile(filepath.Join(f.fixture.root, ".supervisor", "bootstrap.pending"))
		if err != nil {
			return err
		}
		var envelope struct {
			RuntimeRestart runtimeRestartOrphanRetirementReceipt `json:"runtime_restart"`
		}
		if err = json.Unmarshal(data, &envelope); err != nil {
			return err
		}
		receipt = envelope.RuntimeRestart
		return nil
	})
	return receipt, errors.Join(err, f.fixture.requireDeletionIdentity())
}

func assertRuntimeRestartOrphanBirth(t *testing.T, gotPID int, gotStart string, wantPID int, wantStart string) {
	t.Helper()
	got, err := lifetime.NewProcessRef(gotPID, gotStart)
	if err != nil {
		t.Fatal(err)
	}
	want, err := lifetime.NewProcessRef(wantPID, wantStart)
	if err != nil {
		t.Fatal(err)
	}
	if same, compareErr := lifetime.SameProcess(got, want); compareErr != nil || !same {
		t.Fatalf("retirement receipt changed its independently observed daemon birth: same=%t", same)
	}
}

func (f *runtimeRestartCLIOrphanFault) observe(t *testing.T, ctx context.Context, token string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.fixture.root, ".fixture-restart-orphan"))
	if err != nil {
		t.Fatalf("managed successor never reached its post-birth self-exit gate: %v", err)
	}
	if err = json.Unmarshal(data, &f.witness); err != nil {
		t.Fatal(err)
	}
	if f.witness.From != token {
		t.Fatal("fixture self-exit observed a different original token")
	}
	owner, err := lifetime.NewProcessRef(f.witness.OwnerPID, f.witness.OwnerStart)
	if err != nil {
		t.Fatal(err)
	}
	if err = lifetime.WaitProcessAbsent(ctx, owner); err != nil {
		t.Fatalf("managed successor did not become exactly absent: %v", err)
	}
	daemon, err := lifetime.NewProcessRef(f.witness.DaemonPID, f.witness.DaemonStart)
	if err != nil {
		t.Fatal(err)
	}
	if live, observeErr := lifetime.ProcessPresent(daemon); observeErr != nil || !live {
		t.Fatalf("managed successor's exact daemon did not survive reparenting: live=%t err=%v", live, observeErr)
	}
	from := pueue.RuntimeRestartReference(token)
	observed, err := pueue.ObservePrivateRuntimeRestart(ctx, f.fixture.root, from)
	if err != nil || observed.Phase != pueue.RuntimeRestartSuccessorAccepted || string(observed.Successor) != f.witness.Successor {
		t.Fatalf("managed fault missed canonical successor_accepted birth: phase=%s err=%v", observed.Phase, err)
	}
	if err = f.fixture.rememberStartup(f.witness.Successor); err != nil {
		t.Fatal(err)
	}
	f.observeOrphanQueue(t, ctx, from)
}

func (f *runtimeRestartCLIOrphanFault) observeOrphanQueue(t *testing.T, ctx context.Context, from pueue.RuntimeRestartReference) {
	t.Helper()
	binding, found, err := pueue.ReadPrivateSupervisorBinding(f.fixture.root)
	if err != nil || !found {
		t.Fatalf("managed orphan binding unavailable: found=%t err=%v", found, err)
	}
	snapshot, err := supervisorfixture.WaitForEmptySnapshot(ctx, func(attempt context.Context) (pueue.QueueSnapshot, error, error) {
		return f.readOrphanSnapshot(attempt, binding, from)
	})
	if err != nil || len(snapshot.Jobs) != 0 {
		t.Fatalf("managed orphan did not answer complete empty status: jobs=%d err=%v", len(snapshot.Jobs), err)
	}
}

func (f *runtimeRestartCLIOrphanFault) readOrphanSnapshot(ctx context.Context, binding task.SupervisorRef, from pueue.RuntimeRestartReference) (pueue.QueueSnapshot, error, error) {
	if err := f.validateOrphanSnapshot(ctx, binding, from); err != nil {
		return pueue.QueueSnapshot{}, err, nil
	}
	client, err := pueue.NewClient(binding, pueue.Options{Environment: f.fixture.environment, WaitForPendingClose: true})
	if err != nil {
		return pueue.QueueSnapshot{}, err, nil
	}
	snapshot, readErr := client.Snapshot(ctx)
	if readErr == nil {
		readErr = f.validateOrphanSnapshot(ctx, binding, from)
	}
	return snapshot, readErr, client.CloseAfterPending(readErr)
}

func (f *runtimeRestartCLIOrphanFault) validateOrphanSnapshot(ctx context.Context, binding task.SupervisorRef, from pueue.RuntimeRestartReference) error {
	if err := f.fixture.requireDeletionIdentity(); err != nil {
		return err
	}
	for _, process := range []struct {
		pid     int
		start   string
		present bool
	}{{f.witness.OwnerPID, f.witness.OwnerStart, false}, {f.witness.DaemonPID, f.witness.DaemonStart, true}} {
		reference, err := lifetime.NewProcessRef(process.pid, process.start)
		if err != nil {
			return err
		}
		present, err := lifetime.ProcessPresent(reference)
		if err != nil || present != process.present {
			return errors.Join(task.ErrIdentityMismatch, err)
		}
	}
	observed, err := pueue.ObservePrivateRuntimeRestart(ctx, f.fixture.root, from)
	if err != nil || observed.From != from || observed.Binding != binding || observed.Phase != pueue.RuntimeRestartSuccessorAccepted || string(observed.Successor) != f.witness.Successor || !observed.SuccessorBirthRecorded {
		return errors.Join(task.ErrIdentityMismatch, err)
	}
	pending, err := pueue.PrivateRuntimeRestartPending(ctx, f.fixture.root)
	if err != nil || !pending {
		return errors.Join(task.ErrIdentityMismatch, err)
	}
	return ctx.Err()
}

func (f *runtimeRestartCLIOrphanFault) cleanup(t *testing.T) {
	t.Helper()
	if f.witness.From == "" {
		return
	}
	if err := f.fixture.requireDeletionIdentity(); err != nil {
		t.Errorf("retained fault fixture after directory identity changed: %v", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	orphan, err := lifetime.NewProcessRef(f.witness.DaemonPID, f.witness.DaemonStart)
	if err != nil {
		t.Errorf("retained fault fixture after invalid orphan identity: %v", err)
		return
	}
	present, observeErr := lifetime.ProcessPresent(orphan)
	if observeErr != nil {
		t.Errorf("retained fault fixture after orphan presence became uncertain: %v", observeErr)
		return
	}
	if !present {
		// A later successful restart may have superseded the old receipt. The
		// exact orphan is gone; ordinary cleanup still owns the current resident.
		return
	}
	observed, err := pueue.ObservePrivateRuntimeRestart(ctx, f.fixture.root, pueue.RuntimeRestartReference(f.witness.From))
	if err == nil && observed.Phase == pueue.RuntimeRestartReady {
		return
	}
	if err != nil || string(observed.Successor) != f.witness.Successor {
		t.Errorf("retained fault fixture after uncertain successor: %v", err)
		return
	}
	if err = f.closeOrphanDaemon(ctx); err != nil {
		t.Errorf("retained fault fixture after orphan cleanup: %v", err)
		return
	}
	f.rememberCleanupOwner(t, ctx)
	// Keep started=true: the normal cleanup must stop the selected current owner,
	// prove every recorded owner closed, and retain paths on a subject mismatch.
}

func (f *runtimeRestartCLIOrphanFault) rememberCleanupOwner(t *testing.T, ctx context.Context) {
	t.Helper()
	if err := f.fixture.requireDeletionIdentity(); err != nil {
		t.Errorf("retained fault fixture after directory identity changed: %v", err)
		return
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, f.fixture.root, predicate.Default())
	if err != nil {
		t.Errorf("retained orphan fixture closure reader: %v", err)
		return
	}
	// An empty pending wire report can hide a newly elected recovery resident.
	// Record its authenticated identity so ordinary creator cleanup closes it too.
	current, probeErr := infrastructure.ProbeOwner(ctx, reader)
	if probeErr == nil {
		probeErr = f.rememberRecoveryOwner(ctx, reader, current)
	}
	if closeErr := reader.Close(); closeErr != nil {
		t.Errorf("retained orphan fixture reader cleanup: %v", closeErr)
	}
	if probeErr != nil {
		t.Logf("current-owner bookkeeping remains unresolved: %s", runtimeRestartCLIErrorClass(probeErr))
	}
}

func (f *runtimeRestartCLIOrphanFault) rememberRecoveryOwner(ctx context.Context, reader *taskdir.ReadOnlyStore, current infrastructure.StartupReference) error {
	from, err := infrastructure.ParseRuntimeRestartReference(f.witness.From)
	if err != nil {
		return err
	}
	reference := infrastructure.RuntimeRestartReference{RootID: from.RootID, Startup: current}
	if _, err = infrastructure.ReadRuntimeRestartSuccessorContext(ctx, reader, from, reference); err != nil {
		return err
	}
	token, err := infrastructure.FormatRuntimeRestartReference(reference)
	if err != nil {
		return err
	}
	return f.fixture.rememberStartup(token)
}

func (f *runtimeRestartCLIOrphanFault) closeOrphanDaemon(ctx context.Context) error {
	if err := f.fixture.requireDeletionIdentity(); err != nil {
		return err
	}
	daemon, err := lifetime.NewProcessRef(f.witness.DaemonPID, f.witness.DaemonStart)
	if err != nil {
		return err
	}
	binding, found, err := pueue.ReadPrivateSupervisorBinding(f.fixture.root)
	if err != nil || !found {
		return errors.Join(infrastructure.ErrIdentity, err)
	}
	err = pueue.WithExistingBootstrapLockContext(ctx, f.fixture.root, func(locked context.Context) error {
		if identityErr := f.fixture.requireDeletionIdentity(); identityErr != nil {
			return identityErr
		}
		client, bindErr := pueue.BindSaved(locked, binding, pueue.Options{Environment: f.fixture.environment, ControlOwnerExecutable: filepath.Join(f.fixture.bin, "delegate-run"), WaitForPendingClose: true})
		if bindErr != nil {
			if client != nil {
				bindErr = errors.Join(bindErr, client.CloseAfterPending(bindErr))
			}
			return bindErr
		}
		closeErr := f.shutdownOrphanDaemon(locked, binding, daemon, client)
		return errors.Join(closeErr, client.CloseAfterPending(closeErr))
	})
	if err != nil {
		return err
	}
	return lifetime.WaitProcessAbsent(ctx, daemon)
}

func (f *runtimeRestartCLIOrphanFault) shutdownOrphanDaemon(ctx context.Context, binding task.SupervisorRef, daemon lifetime.ProcessRef, client *pueue.Client) error {
	snapshot, err := client.Snapshot(ctx)
	if err != nil {
		return err
	}
	if len(snapshot.Jobs) != 0 {
		return infrastructure.ErrIdentity
	}
	if err = f.fixture.requirePendingCleanupPID(binding, daemon); err != nil {
		return err
	}
	if err = client.Shutdown(ctx); err != nil {
		return err
	}
	return client.WaitUnavailable(ctx)
}

func TestRuntimeRestartOrphanCleanupRejectsChangedRoot(t *testing.T) {
	fixture := newRuntimeRestartCLINative(t, "/selected/pueue", "/selected/pueued")
	if err := os.Mkdir(fixture.root, 0o700); err != nil {
		t.Fatal(err)
	}
	fixture.pinRoot(t)
	original := fixture.root + ".original"
	moved := false
	t.Cleanup(func() {
		if !moved {
			return
		}
		if err := os.Remove(fixture.root); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Error(err)
			return
		}
		if err := os.Rename(original, fixture.root); err != nil {
			t.Error(err)
		}
	})
	if err := os.Rename(fixture.root, original); err != nil {
		t.Fatal(err)
	}
	moved = true
	if err := os.Mkdir(fixture.root, 0o700); err != nil {
		t.Fatal(err)
	}
	fault := runtimeRestartCLIOrphanFault{fixture: fixture, witness: runtimeRestartCLIOrphanWitness{DaemonPID: 17, DaemonStart: "fixture-orphan"}}
	err := fault.closeOrphanDaemon(t.Context())
	if err == nil || !strings.Contains(err.Error(), "owned CLI directory identity changed") {
		t.Fatalf("orphan cleanup reached binding/native work after its pinned root was replaced: %v", err)
	}
}

func (f *runtimeRestartCLINative) buildOrphanRunner(t *testing.T, ctx context.Context) {
	t.Helper()
	// These maintained Go fixtures compile inside the real managed packages.
	appSource := filepath.Join(f.sourceRoot, "internal/app/testdata/runtime_restart_orphan/app_overlay.go")
	entrySource := filepath.Join(f.sourceRoot, "internal/app/testdata/runtime_restart_orphan/entry_overlay.go")
	overlay := struct{ Replace map[string]string }{Replace: map[string]string{
		filepath.Join(f.sourceRoot, "internal/app/runtime_restart_fault_fixture.go"):     appSource,
		filepath.Join(f.sourceRoot, "cmd/delegate-run/runtime_restart_fault_fixture.go"): entrySource,
	}}
	data, err := json.Marshal(overlay)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.base, "orphan-overlay.json")
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	compiler, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(compiler, "build", "-overlay", path, "-buildvcs=false", "-ldflags", "-X main.version=dev", "-o", filepath.Join(f.bin, "delegate-run"), "./cmd/delegate-run")
	command.Dir = f.sourceRoot
	command.Env = runtimeRestartCLIEnvironment(os.Environ(), map[string]string{"GOTOOLCHAIN": "local", "CGO_ENABLED": "0", "GOPROXY": "off", "GOSUMDB": "off"})
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err = execution.RunIsolatedCommand(ctx, owner, command); err != nil {
		t.Fatalf("owned abrupt-exit runner build: %v: %.4096s", err, output.String())
	}
}
