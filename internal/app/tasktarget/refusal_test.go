package tasktarget_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

type unusableRoot struct{ path, reason, message string }

// unusableRoots returns one state root for each way in which it can be refused.
func unusableRoots(t *testing.T) map[string]unusableRoot {
	t.Helper()
	base := t.TempDir()
	path := func(name string) string { return filepath.Join(base, name) }
	for name, mode := range map[string]os.FileMode{"plain": 0o700, "loose": 0o755, "damaged": 0o700, "nested": 0o700, "closed": 0o700, "sealed": 0o700} {
		if err := os.Mkdir(path(name), mode); err != nil {
			t.Fatal(err)
		}
	}
	for name, data := range map[string]string{"file": "text", "damaged/root.json": "{", "sealed/root.json": "{"} {
		if err := os.WriteFile(path(name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(path("nested/root.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	closeFolder(t, path("closed"))
	closeFolder(t, path("sealed/root.json"))
	return map[string]unusableRoot{
		"missing":       {path("missing"), "state_root_not_initialized", "The state root directory does not exist. Check --root"},
		"uninitialized": {path("plain"), "state_root_not_initialized", "The state root is not initialized: it has no root.json. Check --root"},
		"open to all":   {path("loose"), "state_root_unsafe", "its directory must belong to you with mode 0700. Check its owner, then run chmod 700 on it."},
		"not a folder":  {path("file"), "state_root_invalid", "The state root, or a folder above it, is not a directory. Check --root."},
		"below a file":  {path("file/sub"), "state_root_invalid", "The state root, or a folder above it, is not a directory. Check --root."},
		"out of reach":  {path("closed/sub"), "state_root_access_denied", "The operating system denied access to the state root. Check --root"},
		"closed record": {path("sealed"), "state_root_access_denied", "denied access to the state root's root.json. It must be a file that belongs to you with mode 0600"},
		"nested record": {path("nested"), "state_root_invalid", "The state root's root.json is not a regular file. Check --root"},
		"damaged":       {path("damaged"), "state_root_invalid", "The state root's root.json is damaged. Check --root"},
	}
}

// closeFolder denies every access to a folder or file until the test ends.
func closeFolder(t *testing.T, path string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind the root user")
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(path, 0o700); err != nil {
			t.Error(err)
		}
	})
}

func TestEveryCommandNamesAnUnusableStateRoot(t *testing.T) {
	id := strings.Repeat("e", 32)
	commands := map[string]struct {
		argv []string
		// plain commands write their own document, without a control fact.
		plain bool
		// empty commands accept a root that holds no state yet.
		empty bool
	}{
		"status":                {argv: []string{"status", id}},
		"collect":               {argv: []string{"collect", id}},
		"cancel":                {argv: []string{"cancel", id}},
		"logs":                  {argv: []string{"logs", id}},
		"events":                {argv: []string{"events", id}},
		"wait":                  {argv: []string{"wait", id, "--watch", "0s"}},
		"remote status":         {argv: []string{"status", "remote:" + id}},
		"remote logs":           {argv: []string{"logs", "remote:" + id}},
		"remote usage":          {argv: []string{"remote", "usage", "remote:" + id}},
		"supervisor status":     {argv: []string{"supervisor", "status"}, empty: true},
		"workspace status":      {argv: []string{"workspace", "status", id}},
		"attach":                {argv: []string{"attach", id}, plain: true},
		"task-read":             {argv: []string{"task-read", "status", id, "--expected-root", strings.Repeat("a", 64)}, plain: true},
		"schedule history":      {argv: []string{"schedule", "history", id}, plain: true},
		"supervisor restart":    {argv: []string{"supervisor", "restart", "--from-startup", "v1:" + id + ":1:" + id + ":" + strings.Repeat("c", 64)}, plain: true},
		"supervisor stop-owner": {argv: []string{"supervisor", "stop-owner"}, plain: true, empty: true},
	}
	for state, root := range unusableRoots(t) {
		for name, command := range commands {
			if command.empty && root.reason == "state_root_not_initialized" {
				continue
			}
			t.Run(name+"/"+state, func(t *testing.T) {
				requireRootRefusal(t, append(command.argv, "--root", root.path, "--json"), root, command.plain)
			})
		}
	}
}

func requireRootRefusal(t *testing.T, argv []string, root unusableRoot, plain bool) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := app.Run(argv, &stdout, &stderr, app.Dependencies{})
	answer := stdout.String() + stderr.String()
	if code == 0 || !strings.Contains(answer, root.message) || strings.Contains(answer, root.path) {
		t.Fatalf("exit %d: %s", code, answer)
	}
	if plain {
		return
	}
	_, response := runRetirementJSON(t, argv)
	if fact := response.ControlFact; fact == nil || fact.ResourceKind != "root" || fact.ReasonCode != root.reason || fact.NextAction != "check_root" {
		t.Fatalf("control fact %+v", fact)
	}
}

func TestAWrongIDIsNotDamagedEvidence(t *testing.T) {
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	id := strings.Repeat("e", 32)
	for name, test := range map[string]struct {
		argv               []string
		exit               int
		kind, reason, next string
	}{
		"status":                 {[]string{"status", id}, 1, "task", "task_not_found", "check_task_id"},
		"collect":                {[]string{"collect", id}, 1, "task", "task_not_found", "check_task_id"},
		"cancel":                 {[]string{"cancel", id}, 1, "task", "task_not_found", "check_task_id"},
		"logs":                   {[]string{"logs", id}, 1, "task", "task_not_found", "check_task_id"},
		"events":                 {[]string{"events", id}, 1, "task", "task_not_found", "check_task_id"},
		"recheck":                {[]string{"recheck", id}, 2, "task", "task_not_found", "check_task_id"},
		"wait":                   {[]string{"wait", id, "--watch", "0s"}, 1, "task", "task_not_found", "check_task_id"},
		"remote status":          {[]string{"status", "remote:" + id}, 1, "remote_task", "remote_task_not_found", "check_task_id"},
		"remote collect":         {[]string{"collect", "remote:" + id}, 1, "remote_task", "remote_task_not_found", "check_task_id"},
		"remote cancel":          {[]string{"cancel", "remote:" + id}, 1, "remote_task", "remote_task_not_found", "check_task_id"},
		"remote logs":            {[]string{"logs", "remote:" + id}, 1, "remote_task", "remote_task_not_found", "check_task_id"},
		"remote usage":           {[]string{"remote", "usage", "remote:" + id}, 1, "remote_task", "remote_task_not_found", "check_task_id"},
		"remote retire":          {[]string{"remote", "retire", "remote:" + id, "--apply"}, 1, "remote_task", "remote_task_not_found", "check_task_id"},
		"workspace status":       {[]string{"workspace", "status", id}, 1, "workspace", "workspace_not_found", "check_workspace_id"},
		"workspace release":      {[]string{"workspace", "release", id}, 1, "workspace", "workspace_not_found", "check_workspace_id"},
		"checkpoint status":      {[]string{"checkpoint", "status", id}, 1, "checkpoint", "checkpoint_not_found", "check_checkpoint_id"},
		"checkpoint remove":      {[]string{"checkpoint", "remove", id}, 1, "checkpoint", "checkpoint_not_found", "check_checkpoint_id"},
		"dispatch to it":         {[]string{"dispatch", "--provider", "codex:exec", "--brief", writeBrief(t), "--budget", "1m", "--workspace", id}, 2, "workspace", "workspace_not_found", "check_workspace_id"},
		"continue from the task": {[]string{"continue", "--task", id, "--brief", writeBrief(t), "--budget", "1m"}, 1, "task", "task_not_found", "check_task_id"},
	} {
		t.Run(name, func(t *testing.T) {
			code, response := runRetirementJSON(t, append(test.argv, "--root", store.Root, "--json"))
			fact := response.ControlFact
			if code != test.exit || fact == nil || fact.ResourceKind != test.kind || fact.ResourceID != id || fact.ReasonCode != test.reason || fact.NextAction != test.next {
				t.Fatalf("exit %d, fact %+v, error %q", code, fact, response.Error)
			}
			if !strings.Contains(response.Error, id) || !strings.Contains(response.Error, "--root") {
				t.Fatalf("error %q does not name the ID and what to check", response.Error)
			}
		})
	}
}

// Damage inside an existing task is not a wrong ID.
func TestADamagedTaskKeepsItsOwnFault(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	if err := os.Remove(filepath.Join(td.Dir, "task.json")); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"collect", "logs", "events", "cancel"} {
		code, response := runRetirementJSON(t, []string{command, td.TaskID, "--root", store.Root, "--json"})
		if code == 0 || response.ControlFact != nil && response.ControlFact.ReasonCode == "task_not_found" {
			t.Fatalf("%s: exit %d, %+v", command, code, response.ControlFact)
		}
	}
}

// A saved remote task that lost a record is not a wrong ID.
func TestADamagedRemoteTaskKeepsItsOwnFault(t *testing.T) {
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	id := strings.Repeat("e", 32)
	if err := os.MkdirAll(filepath.Join(store.Root, "remote-refs", id), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"status", "collect", "cancel", "logs"} {
		code, response := runRetirementJSON(t, []string{command, "remote:" + id, "--root", store.Root, "--json"})
		if code == 0 || response.Error == "" || response.ControlFact != nil && response.ControlFact.ReasonCode == "remote_task_not_found" {
			t.Fatalf("%s: exit %d, %+v, %q", command, code, response.ControlFact, response.Error)
		}
	}
}

// A provider that Delegate does not know is the caller's to correct, unlike one
// that cannot start here.
func TestAnUnknownProviderIsAnOperandToCorrect(t *testing.T) {
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	for _, argv := range [][]string{
		{"dispatch", "--provider", "nope:x", "--brief", writeBrief(t), "--cwd", t.TempDir(), "--budget", "1m"},
		{"models", "--provider", "nope:x", "--cwd", t.TempDir()},
	} {
		code, response := runRetirementJSON(t, append(argv, "--root", store.Root, "--json"))
		if failure := response.Failure; code != 2 || failure == nil || failure.Code != "invalid_request" || failure.ReasonCode != "provider_unknown" || failure.NextAction != "correct_request" || !strings.Contains(response.Error, "delegate providers") {
			t.Errorf("%s: exit %d, %+v, %q", argv[0], code, failure, response.Error)
		}
	}
}

// A reply whose answers cannot be read says what is wrong with the file,
// wherever the task runs.
func TestAReplyNamesAnswersThatItCannotRead(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	absent, broken := filepath.Join(t.TempDir(), "none"), writeBrief(t)
	large := writeBrief(t)
	if err := os.WriteFile(large, bytes.Repeat([]byte(" "), 1<<20+1), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, command := range [][]string{{"result", "read", td.TaskID}, {"result", "save", td.TaskID, "--output", filepath.Join(t.TempDir(), "out")}} {
		code, response := runRetirementJSON(t, append(command, "--expected-descriptor", absent, "--root", store.Root, "--json"))
		if failure := response.Failure; code != 1 || failure == nil || failure.ReasonCode != "input_file_not_found" || failure.NextAction != "correct_request" {
			t.Errorf("result %s: exit %d, %+v, %q", command[1], code, failure, response.Error)
		}
	}
	for path, reason := range map[string]string{absent: "input_file_not_found", broken: "input_json_invalid", large: "input_too_large", t.TempDir(): "input_unreadable"} {
		code, response := runRetirementJSON(t, []string{"reply", td.TaskID, "--request", "q1", "--id", strings.Repeat("b", 32), "--answers", path, "--root", store.Root, "--json"})
		if failure := response.Failure; code != 2 || failure == nil || failure.Code != "invalid_request" || failure.ReasonCode != reason || failure.NextAction != "correct_request" || strings.Contains(response.Error, path) {
			t.Errorf("%s: exit %d, %+v, %q", reason, code, failure, response.Error)
		}
	}
}

// An operand that a dispatch cannot use is named, and a program gets a reason.
func TestDispatchNamesTheOperandToCorrect(t *testing.T) {
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	work, brief, absent := t.TempDir(), writeBrief(t), filepath.Join(t.TempDir(), "none")
	locked, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	lockDirectory := locked.Root
	if err := errors.Join(os.Remove(filepath.Join(lockDirectory, ".maintenance.lock")), os.Mkdir(filepath.Join(lockDirectory, ".maintenance.lock"), 0o700)); err != nil {
		t.Fatal(err)
	}
	closed, private := filepath.Join(t.TempDir(), "closed"), writeBrief(t)
	if err := errors.Join(os.Mkdir(closed, 0o700), os.Chmod(private, 0)); err != nil {
		t.Fatal(err)
	}
	closeFolder(t, closed)
	roots := unusableRoots(t)
	for name, test := range map[string]struct {
		root, brief, cwd string
		code, reason     string
		want             string
	}{
		"missing brief":       {store.Root, absent, work, "invalid_request", "brief_not_found", "--brief"},
		"brief below a file":  {store.Root, brief + "/none", work, "invalid_request", "brief_unavailable", "--brief"},
		"closed brief":        {store.Root, private, work, "invalid_request", "brief_unavailable", "denied access to the brief file"},
		"brief out of reach":  {store.Root, closed + "/none", work, "invalid_request", "brief_unavailable", "denied access to the brief file"},
		"directory as brief":  {store.Root, work, work, "invalid_request", "brief_not_regular", "--brief"},
		"missing cwd":         {store.Root, brief, absent, "invalid_request", "cwd_unavailable", "--cwd"},
		"cwd below a file":    {store.Root, brief, brief + "/none", "invalid_request", "cwd_unavailable", "--cwd"},
		"cwd out of reach":    {store.Root, brief, closed + "/none", "invalid_request", "cwd_unavailable", "denied access to the working directory"},
		"closed cwd":          {store.Root, brief, closed, "invalid_request", "cwd_unavailable", "denied access to the working directory"},
		"cwd holds the state": {store.Root, brief, filepath.Dir(store.Root), "invalid_request", "state_placement_rejected", "--root"},
		"root below a file":   {roots["below a file"].path, brief, work, "invalid_request", "state_root_invalid", "Check --root"},
		"open root":           {roots["open to all"].path, brief, work, "dispatch_failed", "state_root_unsafe", "chmod 700"},
		"directory as lock":   {lockDirectory, brief, work, "dispatch_failed", "state_root_invalid", ".maintenance.lock is not a regular file"},
		"damaged root":        {roots["damaged"].path, brief, work, "dispatch_failed", "state_root_invalid", "Check --root"},
	} {
		t.Run(name, func(t *testing.T) {
			argv := []string{"dispatch", "--provider", "codex:exec", "--brief", test.brief, "--cwd", test.cwd, "--budget", "1m", "--root", test.root}
			code, response := runRetirementJSON(t, append(argv, "--json"))
			failure := response.Failure
			if code == 0 || failure == nil || failure.Code != test.code || failure.ReasonCode != test.reason || !strings.Contains(response.Error, test.want) || strings.Contains(response.Error, "/none") {
				t.Fatalf("exit %d, failure %+v, error %q", code, failure, response.Error)
			}
			var stdout, stderr bytes.Buffer
			app.Run(argv, &stdout, &stderr, app.Dependencies{})
			if !strings.Contains(stderr.String(), response.Error) || strings.Contains(strings.Join(argv, " "), "/none") != strings.Contains(stderr.String(), "/none") {
				t.Fatalf("a person reads %q", stderr.String())
			}
		})
	}
}

// An operand that cannot be used ends every command that takes it with the same
// exit status.
func TestAnUnusableOperandEndsEveryCommandAlike(t *testing.T) {
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	work, brief, private := t.TempDir(), writeBrief(t), writeBrief(t)
	closed := filepath.Join(t.TempDir(), "closed")
	if err := errors.Join(os.Mkdir(closed, 0o700), os.Chmod(private, 0)); err != nil {
		t.Fatal(err)
	}
	closeFolder(t, closed)
	for name, operands := range map[string]struct{ brief, cwd string }{
		"closed brief":       {private, work},
		"brief out of reach": {closed + "/none", work},
		"brief below a file": {brief + "/none", work},
		"cwd out of reach":   {brief, closed + "/none"},
		"cwd below a file":   {brief, brief + "/none"},
		"closed cwd":         {brief, closed},
	} {
		t.Run(name, func(t *testing.T) {
			argv := []string{"--provider", "codex:exec", "--brief", operands.brief, "--cwd", operands.cwd, "--budget", "1m", "--root", store.Root, "--json"}
			dispatched, _ := runRetirementJSON(t, append([]string{"dispatch"}, argv...))
			scheduled, response := runRetirementJSON(t, append([]string{"schedule", "create", "--cron", "0 9 * * *"}, argv...))
			if dispatched != 2 || scheduled != 2 {
				t.Fatalf("dispatch exits %d, schedule create %d with %q", dispatched, scheduled, response.Error)
			}
		})
	}
}

// A provider that looks into the working directory names a closed one, and a
// directory that can only be searched is not refused.
func TestModelsNamesAClosedWorkingDirectory(t *testing.T) {
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	for name, test := range map[string]struct {
		mode   os.FileMode
		closed bool
	}{"closed": {0, true}, "listing only": {0o400, true}, "search only": {0o100, false}} {
		t.Run(name, func(t *testing.T) {
			work := filepath.Join(t.TempDir(), "work")
			if err := os.Mkdir(work, 0o700); err != nil {
				t.Fatal(err)
			}
			closeFolder(t, work)
			if err := os.Chmod(work, test.mode); err != nil {
				t.Fatal(err)
			}
			code, response := runRetirementJSON(t, []string{"models", "--provider", "pi:json", "--cwd", work, "--root", store.Root, "--json"})
			failure := response.Failure
			if code == 0 || failure == nil {
				t.Fatalf("exit %d, failure %+v, error %q", code, failure, response.Error)
			}
			named := failure.Code == "invalid_request" && failure.ReasonCode == "cwd_unavailable" && strings.Contains(response.Error, "denied access to the working directory")
			if named != test.closed || strings.Contains(response.Error, work) {
				t.Fatalf("exit %d, failure %+v, error %q", code, failure, response.Error)
			}
		})
	}
}

// Each registered adapter refuses a missing CLI in its own way, and a dispatch
// still names the program to install.
func TestDispatchNamesAMissingCLIOfEveryProvider(t *testing.T) {
	store, _, _ := lifecyclefixture.NewAppTestTask(t, false)
	work, brief := t.TempDir(), writeBrief(t)
	t.Setenv("PATH", t.TempDir())
	required := map[string]string{providercontract.OptionModel: "some-model", providercontract.OptionReviewTarget: "uncommitted"}
	providers := nativecatalog.New().Descriptions()
	if len(providers) == 0 {
		t.Fatal("the product registers no provider")
	}
	for _, provider := range providers {
		t.Run(provider.ID, func(t *testing.T) {
			argv := []string{"dispatch", "--provider", provider.ID, "--brief", brief, "--cwd", work, "--budget", "1m", "--root", store.Root, "--json"}
			for _, option := range provider.RequiredOptions {
				argv = append(argv, "--"+option, required[option])
			}
			code, response := runRetirementJSON(t, argv)
			failure := response.Failure
			if code == 0 || failure == nil || failure.Code != "provider_unavailable" || failure.ReasonCode != "provider_executable_not_found" ||
				!strings.Contains(response.Error, "is not on the PATH of this command. Install it") {
				t.Fatalf("exit %d, failure %+v, error %q", code, failure, response.Error)
			}
		})
	}
}

func writeBrief(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "brief.md")
	if err := os.WriteFile(path, []byte("brief"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
