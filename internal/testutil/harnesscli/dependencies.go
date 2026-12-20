// Package harnesscli composes the acceptance-only command wrappers. It is not
// imported by the production command binaries.
package harnesscli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/catalog"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/environment"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/profile"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/recording"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/reference"
	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/settings"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

const (
	publisherVersion      = "fixture-v2"
	invalidSupervisorPath = "/__supervisor_fixture_invalid__/supervisor"
	delegateRunnerName    = "delegate-run"
)

var acceptanceRegistry = catalog.Registry()

// Main owns one wrapper process's event recorder and its compiled
// application dependencies.
type Main struct {
	source   profile.Source
	deps     app.Dependencies
	recorder *recording.Recorder
}

// NewMain resolves the canonical wrapper executable and its sibling config.
// Config errors remain lazy so collect/status/logs can recover saved evidence
// without requiring current fixture files.
func NewMain(executable string) *Main {
	canonical, err := reference.Executable(executable)
	if err != nil {
		canonical = invalidSupervisorPath
	}
	configPath := filepath.Join(filepath.Dir(canonical), settings.FileName)
	m := &Main{source: profile.Source(configPath)}
	m.deps = app.Dependencies{
		Catalog:                     catalog.Build(m.source.Prepare),
		PrepareProfile:              m.source.Prepare,
		PredicateRegistry:           func() predicate.Registry { return acceptanceRegistry },
		InitialSupervisorExecutable: invalidSupervisorPath,
		RunnerExecutable:            filepath.Join(filepath.Dir(canonical), delegateRunnerName),
		PublisherVersion:            publisherVersion,
		// Acceptance fixtures measure supervisor behavior, not host load.
		ResourceChecker: resourcecheck.Clear(),
	}
	if loaded, loadErr := settings.Load(configPath); loadErr == nil {
		m.deps.InitialSupervisorExecutable = loaded.Config.SupervisorExecutable
		m.recorder = recording.New(loaded.Config)
		m.deps.SupervisorOptions = pueue.Options{
			Environment: environment.Clone(loaded.Config.Environment),
			Observer:    m.recorder.SupervisorEvent,
		}
		m.deps.ExecutionHooks = m.recorder.ExecutionHooks(loaded.Config.Hooks)
	}
	return m
}

// NewDependencies returns acceptance dependencies for the current executable.
// The profile constructor still reads the sibling config when authority is
// requested, so this function does not make fixture files part of recovery.
func NewDependencies() app.Dependencies { return NewMain("").Dependencies() }

// NewDependenciesForExecutable is useful to scoped tests and installed wrappers.
func NewDependenciesForExecutable(executable string) app.Dependencies {
	return NewMain(executable).Dependencies()
}

// Dependencies returns the immutable composition passed to app.Run or
// app.RunRunner.
func (m *Main) Dependencies() app.Dependencies { return m.deps }

// ConfigPath returns the canonical sibling config path used by this wrapper.
func (m *Main) ConfigPath() string { return string(m.source) }

// RunDelegate executes app.Run and closes this wrapper's process receipt.
func (m *Main) RunDelegate(args []string, stdout, stderr io.Writer) int {
	return m.run(func() int { return app.Run(args, stdout, stderr, m.deps) }, stderr)
}

// RunRunner executes app.RunRunner and closes this wrapper's process receipt.
func (m *Main) RunRunner(args []string, stdout, stderr io.Writer) int {
	return m.run(func() int { return app.RunRunner(args, stdout, stderr, m.deps) }, stderr)
}

// Run is the convenience entry point for an installed delegate wrapper.
func Run(args []string, stdout, stderr io.Writer) int {
	return NewMain("").RunDelegate(args, stdout, stderr)
}

// RunRunner is the convenience entry point for an installed delegate-run wrapper.
func RunRunner(args []string, stdout, stderr io.Writer) int {
	return NewMain("").RunRunner(args, stdout, stderr)
}

func (m *Main) run(call func() int, stderr io.Writer) int {
	if m.recorder == nil {
		return call()
	}
	if err := m.recorder.Begin(os.Args); err != nil {
		writeWrapperError(stderr, err)
		return 1
	}
	code := call()
	if err := m.recorder.Finish(code, ""); err != nil {
		writeWrapperError(stderr, err)
		return 1
	}
	return code
}

func writeWrapperError(stderr io.Writer, err error) {
	if stderr != nil {
		if _, writeErr := fmt.Fprintln(stderr, err); writeErr != nil {
			return
		}
	}
}

var _ app.PrepareProfile = profile.Source("").Prepare
