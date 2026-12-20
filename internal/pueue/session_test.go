//go:build linux || darwin

package pueue

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/macsession"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/daemonsession"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
)

func runtimeSessionOptions() Options {
	return Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}}
}

func writeRuntimeSessionRecordForTest(t *testing.T, stateRoot string, record daemonsession.Record) {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(daemonsession.Path(stateRoot), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The live daemon is the test process; the record matches it only through the
// exact PID, native start token and boot identity.
func TestObservePrivateRuntimeSessionTrustsOnlyRecordOfLiveDaemon(t *testing.T) {
	ssh := macsession.Observation{Available: true, SessionID: 101257, Attributes: 0x5020}
	bootID, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	token := nativeTestProcessToken(t, os.Getpid())
	cases := []struct {
		name   string
		record *daemonsession.Record
		want   RuntimeSessionState
	}{
		{"matching record", &daemonsession.Record{Version: 1, BootID: bootID, PID: os.Getpid(), StartToken: token, Session: ssh}, RuntimeSessionRecorded},
		{"no record from older release", nil, RuntimeSessionUnrecorded},
		{"record of another process", &daemonsession.Record{Version: 1, BootID: bootID, PID: os.Getppid(), StartToken: token, Session: ssh}, RuntimeSessionUnrecorded},
		{"record of earlier incarnation", &daemonsession.Record{Version: 1, BootID: bootID, PID: os.Getpid(), StartToken: token + "-earlier", Session: ssh}, RuntimeSessionUnrecorded},
		{"record from another boot", &daemonsession.Record{Version: 1, BootID: bootID + "0", PID: os.Getpid(), StartToken: token, Session: ssh}, RuntimeSessionUnrecorded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newExecutionTargetFixture(t)
			fixture.recordPID(t, os.Getpid())
			fixture.listen(t)
			if tc.record != nil {
				writeRuntimeSessionRecordForTest(t, fixture.stateRoot, *tc.record)
			}
			got, err := ObservePrivateRuntimeSession(context.Background(), fixture.stateRoot, runtimeSessionOptions())
			if err != nil {
				t.Fatal(err)
			}
			if got.State != tc.want {
				t.Fatalf("state = %d, want %d", got.State, tc.want)
			}
			if tc.want == RuntimeSessionRecorded && got.Session.Status() != macsession.StatusNonGUI {
				t.Fatalf("recorded session = %+v", got.Session)
			}
		})
	}
}

func TestObservePrivateRuntimeSessionRefusesInvalidRecord(t *testing.T) {
	for name, data := range map[string]string{
		"malformed":             "{",
		"unknown field":         `{"version":1,"boot_id":"b","pid":1,"start_token":"t","session":{"available":true,"session_id":1,"attributes":16},"extra":1}`,
		"unavailable with data": `{"version":1,"boot_id":"b","pid":1,"start_token":"t","session":{"available":false,"session_id":1,"attributes":16}}`,
		"unsupported version":   `{"version":2,"boot_id":"b","pid":1,"start_token":"t","session":{"available":true,"session_id":1,"attributes":16}}`,
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newExecutionTargetFixture(t)
			fixture.recordPID(t, os.Getpid())
			fixture.listen(t)
			if err := os.WriteFile(daemonsession.Path(fixture.stateRoot), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := ObservePrivateRuntimeSession(context.Background(), fixture.stateRoot, runtimeSessionOptions())
			if !errors.Is(err, protocol.ErrBinding) || got.State != RuntimeSessionUnknown {
				t.Fatalf("got %+v err %v, want unknown binding error", got, err)
			}
		})
	}
}

func TestObservePrivateRuntimeSessionColdRootIsAbsent(t *testing.T) {
	got, err := ObservePrivateRuntimeSession(context.Background(), filepath.Join(testsupport.CanonicalTemp(t), "state"), runtimeSessionOptions())
	if err != nil || got.State != RuntimeSessionAbsent {
		t.Fatalf("got %+v err %v, want absent", got, err)
	}
}

func TestRecordPrivateRuntimeSessionSkipsRootWithoutSupervisorDirectory(t *testing.T) {
	root := filepath.Join(testsupport.CanonicalTemp(t), "state")
	if err := daemonsession.Publish(root, os.Getpid(), macsession.Observation{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, privatepath.SupervisorDirectory)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("record created supervisor directory: %v", err)
	}
}

// A real child started through the canonical Wait owner gets a record bound to
// its own PID and native start token, and a later Start replaces it.
func TestPublishStartedRuntimeSessionRecordsExactChild(t *testing.T) {
	fixture := newExecutionTargetFixture(t)
	gui := macsession.Observation{Available: true, SessionID: 100002, Attributes: 0x2030}
	var tokens []string
	for range 2 {
		cmd := exec.Command("/bin/sleep", "2")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		started := startDaemonWait(cmd, func(error) {}, processwatch.ObserveStartedProcess)
		var reported []error
		publishStartedRuntimeSession(context.Background(), fixture.stateRoot, started, gui, func(err error) { reported = append(reported, err) })
		if len(reported) != 0 {
			t.Fatalf("publication reported %v", reported)
		}
		data, err := os.ReadFile(daemonsession.Path(fixture.stateRoot))
		if err != nil {
			t.Fatal(err)
		}
		var record daemonsession.Record
		if err = controlrecord.DecodeStrict(data, &record); err != nil {
			t.Fatal(err)
		}
		if record.PID != cmd.Process.Pid || record.StartToken != nativeTestProcessToken(t, cmd.Process.Pid) || record.Session != gui {
			t.Fatalf("record %+v does not describe child %d", record, cmd.Process.Pid)
		}
		tokens = append(tokens, record.StartToken)
		<-started.done
	}
	if tokens[0] == tokens[1] {
		t.Fatal("second Start did not replace the record")
	}
}
