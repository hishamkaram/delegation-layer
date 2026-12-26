package interaction_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxprofile "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/profilefixture"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

const nativeSetupLimit = 30 * time.Second

// nativeProbe owns every path one Codex process uses. The paths are removed
// once that process has exited and nothing holds its output. A custom codex
// wrapper that leaves a fully detached helper behind is not detected.
type nativeProbe struct {
	root    string
	running bool
}

// newNativeProbe leaves config.toml absent for a nil configuration.
func newNativeProbe(t *testing.T, configuration []byte) *nativeProbe {
	t.Helper()
	created, err := os.MkdirTemp("", "delegate-native-codex-")
	if err != nil {
		t.Fatal(err)
	}
	probe := &nativeProbe{root: created}
	t.Cleanup(func() {
		if probe.running {
			t.Logf("retained %s because a Codex process may still be using it", probe.root)
			return
		}
		if removeErr := os.RemoveAll(created); removeErr != nil {
			t.Error(removeErr)
		}
	})
	if probe.root, err = filepath.EvalSymlinks(created); err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{probe.home(), filepath.Join(probe.project(), ".git"), probe.temporary()} {
		if err = os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(probe.project(), ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if configuration == nil {
		return probe
	}
	if err = os.WriteFile(probe.configuration(), configuration, 0o600); err != nil {
		t.Fatal(err)
	}
	return probe
}

func (p *nativeProbe) home() string          { return filepath.Join(p.root, "home") }
func (p *nativeProbe) project() string       { return filepath.Join(p.root, "project") }
func (p *nativeProbe) temporary() string     { return filepath.Join(p.root, "temporary") }
func (p *nativeProbe) configuration() string { return filepath.Join(p.home(), "config.toml") }

type nativeThread struct {
	Cwd     string `json:"cwd"`
	Sandbox struct {
		Type string `json:"type"`
	} `json:"sandbox"`
}

// TestNativeThreadSetupLeavesCodexConfigurationUnchanged sends Delegate's own
// setup requests to the installed Codex in a temporary home. It stops at the
// thread response, so it needs no login and starts no model turn.
func TestNativeThreadSetupLeavesCodexConfigurationUnchanged(t *testing.T) {
	if os.Getenv("DELEGATE_TEST_NATIVE_CODEX") != "1" {
		t.Skip("set DELEGATE_TEST_NATIVE_CODEX=1 to run the installed Codex")
	}
	executable, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	searchPath := os.Getenv("PATH")
	configurations := map[string][]byte{
		"absent":  nil,
		"present": []byte("# user comment\nmodel_reasoning_effort = \"low\"\n\n[projects.\"/another/project\"]\ntrust_level = \"trusted\"\n"),
	}
	sandboxes := map[string]string{
		cxcontract.Mode:               "readOnly",
		cxcontract.WorkspaceWriteMode: "workspaceWrite",
		cxcontract.UnrestrictedMode:   "dangerFullAccess",
	}
	for mode, sandbox := range sandboxes {
		for name, configuration := range configurations {
			t.Run(fmt.Sprintf("%s/config=%s", mode, name), func(t *testing.T) {
				probe := newNativeProbe(t, configuration)
				request, now := cxprofile.Reconstruction(t)
				request.CanonicalCwd = probe.project()
				_, _, profile := prepareInteractive(t, request, now, mode)
				protocol, protocolErr := profile.Interaction(tasksession.SessionExpectation{}, nil)
				if protocolErr != nil {
					t.Fatal(protocolErr)
				}
				command := exec.Command(executable, profile.Plan.Arguments...)
				command.Dir = profile.Plan.Directory
				command.Env = []string{"HOME=" + probe.home(), "CODEX_HOME=" + probe.home(), "PATH=" + searchPath, "TMPDIR=" + probe.temporary()}

				thread := probe.setUpThread(t, command, protocol)
				if thread.Cwd != probe.project() || thread.Sandbox.Type != sandbox {
					t.Fatalf("Codex set up %+v, want directory %q and sandbox %q", thread, probe.project(), sandbox)
				}
				requireConfiguration(t, probe.configuration(), configuration)
			})
		}
	}
}

func requireConfiguration(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if want == nil {
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("Codex created config.toml: %q err=%v", got, err)
		}
		return
	}
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("Codex changed config.toml: %q err=%v", got, err)
	}
}

// setUpThread returns Codex's thread response after Codex has exited.
// Closing stdin ends an app-server; a process that outlives nativeSetupLimit
// fails the test, is named so its owner can stop it, and keeps its paths.
func (p *nativeProbe) setUpThread(t *testing.T, command *exec.Cmd, protocol exectransport.InteractionProtocol) nativeThread {
	t.Helper()
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, childOutput, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stdout = childOutput
	startErr := command.Start()
	if err = errors.Join(startErr, childOutput.Close(), output.SetReadDeadline(time.Now().Add(nativeSetupLimit))); startErr != nil {
		t.Fatal(errors.Join(err, output.Close()))
	}
	p.running = true
	thread, setupErr := exchangeThreadSetup(input, bufio.NewReader(output), protocol)
	closeErr := input.Close()
	_, drainErr := io.Copy(io.Discard, output)
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	select {
	case waitErr := <-exited:
		// Unfinished output means another process still holds it.
		p.running = drainErr != nil
		if err = errors.Join(err, setupErr, closeErr, drainErr, waitErr, output.Close()); err != nil {
			t.Fatal(err)
		}
	case <-time.After(nativeSetupLimit):
		t.Fatalf("Codex process %d did not exit after its input closed: %v", command.Process.Pid, errors.Join(err, setupErr, closeErr, drainErr, output.Close()))
	}
	return thread
}

func exchangeThreadSetup(input io.Writer, output *bufio.Reader, protocol exectransport.InteractionProtocol) (nativeThread, error) {
	frames, err := protocol.Start([]byte("brief"))
	if err != nil {
		return nativeThread{}, err
	}
	for {
		for _, frame := range frames {
			if _, err = input.Write(append(frame, '\n')); err != nil {
				return nativeThread{}, err
			}
		}
		line, readErr := output.ReadBytes('\n')
		if readErr != nil {
			return nativeThread{}, readErr
		}
		update, receiveErr := receiveLive(protocol, string(line))
		if receiveErr != nil {
			return nativeThread{}, receiveErr
		}
		var response struct {
			ID     json.RawMessage `json:"id"`
			Result nativeThread    `json:"result"`
		}
		if err = json.Unmarshal(line, &response); err != nil {
			return nativeThread{}, err
		}
		if string(response.ID) == `"delegate-thread"` {
			return response.Result, nil
		}
		frames = update.Outbound
	}
}
