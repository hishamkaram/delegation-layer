package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/policy"
)

func TestFirstNPMInvocationRespectsUserIntent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	base, err := activation.Directory()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(base, "npm", "bin")
	args := []string{"--npm-bootstrap", bin, "/example/source", "/example/node", "/missing/archive", strings.Repeat("a", 64), "--"}
	var out, diag bytes.Buffer
	invoke := func(argv ...string) int {
		out.Reset()
		diag.Reset()
		return run(append(args, argv...), &out, &diag)
	}
	if got := invoke("version"); got != 0 || out.Len() == 0 {
		t.Fatalf("version %d %s", got, diag.String())
	}
	if _, err = os.Stat(base); !os.IsNotExist(err) {
		t.Fatalf("passive command touched installation: %v", err)
	}
	if got := invoke("upgrade", "--set-default=wait"); got != 0 {
		t.Fatalf("preference %d %s %s", got, out.String(), diag.String())
	}
	state, err := activation.Read()
	if err != nil || state.Change != nil || state.Preference(bin) != policy.Wait {
		t.Fatalf("preference did not reach npm: %+v %v", state, err)
	}
	if got := invoke("upgrade", "--status", "--json"); got != 0 || !strings.Contains(out.String(), `"tasks":"wait"`) {
		t.Fatalf("status %d %s %s", got, out.String(), diag.String())
	}
	if got := invoke("upgrade", "--tasks=wait", "--ask"); got == 0 {
		t.Fatal("accepted conflicting options")
	}
}

// The archive is missing, so the install stops after it has chosen what happens
// to tasks. Its report names that choice.
func TestFirstNPMInstallFromTheScreenLetsTasksFinish(t *testing.T) {
	for command, want := range map[string]policy.Tasks{"tui": policy.Wait, "schedule": policy.Cancel} {
		t.Run(command, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", home)
			base, err := activation.Directory()
			if err != nil {
				t.Fatal(err)
			}
			launcher := filepath.Join(home, "scripts", "installer", "cli", "launch.mjs")
			archive := filepath.Join(home, "delegation-layer_0.14.2_"+strings.ToUpper(runtime.GOOS[:1])+runtime.GOOS[1:]+"_"+runtime.GOARCH+".tar.gz")
			handoff := npmHandoff([]string{"--npm-bootstrap", filepath.Join(base, "npm", "bin"), launcher, "/example/node", archive, strings.Repeat("a", 64)})
			root := filepath.Join(home, "state")
			handoff = firstInstall(handoff, app.Arguments{Values: commandinput.Values{Command: command, Root: root}})
			if i := slices.Index(handoff, "--root"); i < 0 || handoff[i+1] != root {
				t.Fatalf("lost the root: %q", handoff)
			}
			var out, diag bytes.Buffer
			if code := run(append(handoff, "--json"), &out, &diag); code == 0 {
				t.Fatal("installed a missing archive")
			}
			var report struct {
				Tasks policy.Tasks `json:"tasks"`
				Code  string       `json:"reason_code"`
			}
			if err = json.Unmarshal(out.Bytes(), &report); err != nil || report.Tasks != want || report.Code != "release_verification_failed" {
				t.Fatalf("%+v %v: %s %s", report, err, out.String(), diag.String())
			}
		})
	}
}

func TestExactOfferDiscardCannotStartUpgrade(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	id := "upgrade-v1:" + strings.Repeat("a", 32)
	c := activation.Change{Operation: id, Phase: activation.Offered, Installation: activation.Installation{Channel: "shell", Bin: filepath.Join(home, "bin")}, Roots: []string{filepath.Join(home, "root")}, Target: filepath.Join(home, "missing"), Plan: []byte("{}")}
	if err := activation.WithLease(t.Context(), func(l *activation.Lease) error { return l.Save(activation.State{Schema: 1, Change: &c}) }); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	for _, args := range [][]string{{"--discard-offer="}, {"--discard-offer", id, "--ask"}, {"--discard-offer", "upgrade-v1:" + strings.Repeat("b", 32)}} {
		if run(append([]string{"upgrade"}, args...), &output, &output) == 0 {
			t.Fatalf("accepted invalid discard %q", args)
		}
	}
	if state, err := activation.Read(); err != nil || state.Change == nil || state.Change.Operation != id {
		t.Fatalf("invalid input changed offer: %v %v", state, err)
	}
	output.Reset()
	if code := run([]string{"upgrade", "--discard-offer", id, "--json"}, &output, &output); code == 2 {
		t.Fatalf("missing discard route: %s", output.String())
	}
	if state, err := activation.Read(); err != nil || state.Change == nil || state.Change.Operation != id {
		t.Fatalf("invalid saved plan was discarded: %v %v", state, err)
	}
}
