package invocation

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	fixtureconfig "github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/config"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/artifact"
)

type Receipt struct {
	SchemaVersion int      `json:"schema_version"`
	InvocationID  string   `json:"invocation_id"`
	InvocationDir string   `json:"invocation_dir"`
	Scenario      string   `json:"scenario"`
	ArtifactDir   string   `json:"artifact_dir"`
	TaskID        string   `json:"task_id"`
	SessionID     string   `json:"session_id"`
	Argv          []string `json:"argv"`
	DeclaredArgv  []string `json:"declared_argv"`
	ProcessArgv   []string `json:"process_argv"`
	CWD           string   `json:"cwd"`
	PID           int      `json:"pid"`
	Entry         string   `json:"entry"`
	Completed     string   `json:"completed,omitempty"`
	ExitCode      int      `json:"exit_code"`
	Natural       bool     `json:"natural"`
	ChildPID      int      `json:"child_pid,omitempty"`
}

func Begin(cfg fixtureconfig.ProviderConfig, literalArgs []string, input io.Reader, child bool) ([]byte, Receipt, error) {
	if err := os.MkdirAll(cfg.ArtifactDir, 0o700); err != nil {
		return nil, Receipt{}, fmt.Errorf("creating provider artifact directory: %w", err)
	}
	invocationID, err := randomid.NewRandomID()
	if err != nil {
		return nil, Receipt{}, err
	}
	invocationDir := filepath.Join(cfg.ArtifactDir, "invocations", invocationID)
	if err = os.MkdirAll(invocationDir, 0o700); err != nil {
		return nil, Receipt{}, fmt.Errorf("creating provider invocation directory: %w", err)
	}
	brief, err := boundedio.ReadBounded(input, task.MaxBriefSize)
	if err != nil {
		return nil, Receipt{}, err
	}
	if err = artifact.Write(filepath.Join(cfg.ArtifactDir, artifact.Name(child, "brief.input")), brief); err != nil {
		return nil, Receipt{}, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return nil, Receipt{}, fmt.Errorf("getting provider cwd: %w", err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	entry := Receipt{SchemaVersion: 1, InvocationID: invocationID, InvocationDir: invocationDir, Scenario: cfg.Scenario, ArtifactDir: cfg.ArtifactDir, TaskID: cfg.TaskID, SessionID: cfg.SessionID, Argv: append([]string(nil), literalArgs...), DeclaredArgv: append([]string(nil), cfg.Argv...), ProcessArgv: append([]string(nil), os.Args...), CWD: cwd, PID: os.Getpid(), Entry: now}
	if err = writeReceiptExclusive(filepath.Join(invocationDir, "provider.entry.json"), entry); err != nil {
		return nil, Receipt{}, err
	}
	if err = writeReceiptIfAbsent(filepath.Join(cfg.ArtifactDir, artifact.Name(child, "provider.entry.json")), entry); err != nil {
		return nil, Receipt{}, err
	}
	return brief, entry, nil
}

func writeReceiptExclusive(path string, receipt Receipt) error {
	data, err := controlrecord.MarshalCanonical(receipt)
	if err != nil {
		return err
	}
	return artifact.Exclusive(path, data)
}

func writeReceiptIfAbsent(path string, receipt Receipt) error {
	data, err := controlrecord.MarshalCanonical(receipt)
	if err != nil {
		return err
	}
	return artifact.First(path, data)
}

func (entry Receipt) Complete(child bool, exitCode, childPID int) error {
	completion := entry
	completion.Completed = time.Now().UTC().Format(time.RFC3339Nano)
	completion.ExitCode, completion.Natural, completion.ChildPID = exitCode, true, childPID
	if err := writeReceiptExclusive(filepath.Join(entry.InvocationDir, "provider.complete.json"), completion); err != nil {
		return err
	}
	return writeReceiptIfAbsent(filepath.Join(entry.ArtifactDir, artifact.Name(child, "provider.complete.json")), completion)
}

func (entry Receipt) PublishChild(pid int) error {
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("getting provider cwd: %w", err)
	}
	launch := entry
	launch.Entry = time.Now().UTC().Format(time.RFC3339Nano)
	launch.ProcessArgv = append([]string(nil), os.Args...)
	launch.CWD = cwd
	launch.ChildPID = pid
	data, err := controlrecord.MarshalCanonical(launch)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err = artifact.Exclusive(filepath.Join(entry.InvocationDir, "child.launch.json"), data); err != nil {
		return err
	}
	return artifact.First(filepath.Join(entry.ArtifactDir, "child.launch.json"), data)
}
