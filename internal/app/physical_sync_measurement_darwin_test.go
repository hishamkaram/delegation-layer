//go:build darwin

package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"

	"github.com/hishamkaram/delegation-layer/internal/task"
	resourcefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/resource"
)

// A public command opens its own stores, so a per-store fault injector cannot
// count what one whole command syncs, and the private supervisor store has no
// injector at all. This measurement therefore counts the physical requests the
// process issues: every fsync and F_FULLFSYNC, attributed to the path it was
// issued on. It reruns itself under a dyld interposer because the Go runtime
// reaches both calls through libSystem.
const (
	syncTraceEnvironment = "DELEGATE_SYNC_TRACE"
	syncTraceSource      = `#include <fcntl.h>
#include <stdarg.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/param.h>
#include <unistd.h>

static void record(char kind, int fd) {
	const char *target = getenv("` + syncTraceEnvironment + `");
	if (target == NULL || target[0] == '\0') return;
	char path[MAXPATHLEN];
	if (fcntl(fd, F_GETPATH, path) == -1) strlcpy(path, "?", sizeof path);
	char line[MAXPATHLEN + 8];
	int length = snprintf(line, sizeof line, "%c %s\n", kind, path);
	int out = open(target, O_WRONLY | O_APPEND | O_CREAT | O_CLOEXEC, 0600);
	if (out == -1) return;
	if (write(out, line, (size_t)length) == -1) { /* measurement only */ }
	close(out);
}
static int traced_fsync(int fd) { record('S', fd); return fsync(fd); }
static int traced_fcntl(int fd, int command, ...) {
	va_list arguments;
	va_start(arguments, command);
	long argument = va_arg(arguments, long);
	va_end(arguments);
	if (command == F_FULLFSYNC || command == F_BARRIERFSYNC) record('F', fd);
	return fcntl(fd, command, argument);
}
#define INTERPOSE(replacement, original) \
	__attribute__((used)) static struct { const void *r; const void *o; } interpose_##original \
	__attribute__((section("__DATA,__interpose"))) = { (const void *)&replacement, (const void *)&original }
INTERPOSE(traced_fsync, fsync);
INTERPOSE(traced_fcntl, fcntl);
`
)

// syncCounts is the number of physical sync requests one command issued, by
// the kind of path that received them.
type syncCounts struct {
	lockFile, lockParent, probe, privateFile, privateDirectory, file, directory int
	paths                                                                       map[string]int
}

func (c syncCounts) total() int {
	return c.lockFile + c.lockParent + c.probe + c.privateFile + c.privateDirectory + c.file + c.directory
}

// records is what a command synced beyond opening its locks and probing the
// store's filesystem: the record writes and record proofs a report must not
// issue.
func (c syncCounts) records() int { return c.total() - c.lockOpens() - c.probe }

// lockOpens is what a command synced to open lock files: the lock file and
// its parent directory, which only an open that may create the lock issues.
func (c syncCounts) lockOpens() int { return c.lockFile + c.lockParent }

// TestPhysicalSyncCountsPerCommand reports the sync requests of the public
// commands whose cost the durability rules trade against, and holds each
// command to its complete budget, including the store probe.
func TestPhysicalSyncCountsPerCommand(t *testing.T) {
	if trace := os.Getenv(syncTraceEnvironment); trace != "" {
		measurePhysicalSyncs(t, trace)
		return
	}
	compiler, err := exec.LookPath("cc")
	if err != nil {
		t.Skipf("the sync tracer needs a C compiler: %v", err)
	}
	directory := supervisorfixturepaths.CanonicalTempDir(t)
	source, library, trace := filepath.Join(directory, "trace.c"), filepath.Join(directory, "trace.dylib"), filepath.Join(directory, "trace.log")
	if err = os.WriteFile(source, []byte(syncTraceSource), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, buildErr := exec.Command(compiler, "-dynamiclib", "-o", library, source).CombinedOutput(); buildErr != nil {
		t.Fatalf("building the sync tracer: %v\n%s", buildErr, output)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(executable, "-test.run=^TestPhysicalSyncCountsPerCommand$", "-test.v", "-test.count=1")
	child.Env = append(os.Environ(), "DYLD_INSERT_LIBRARIES="+library, syncTraceEnvironment+"="+trace)
	output, err := child.CombinedOutput()
	t.Logf("traced run:\n%s", output)
	if err != nil {
		t.Fatalf("traced run failed: %v", err)
	}
}

func measurePhysicalSyncs(t *testing.T, trace string) {
	var report strings.Builder
	record := func(name string, code int, counts syncCounts) {
		fmt.Fprintf(&report, "%-24s exit=%d total=%3d records=%2d lock-file=%2d lock-parent=%2d store-probe=%d file=%3d directory=%3d private-file=%2d private-directory=%2d\n",
			name, code, counts.total(), counts.records(), counts.lockFile, counts.lockParent, counts.probe, counts.file, counts.directory, counts.privateFile, counts.privateDirectory)
		if os.Getenv("DELEGATE_SYNC_TRACE_PATHS") != "" {
			names := make([]string, 0, len(counts.paths))
			for path := range counts.paths {
				names = append(names, path)
			}
			sort.Strings(names)
			for _, path := range names {
				fmt.Fprintf(&report, "    %2d %s\n", counts.paths[path], path)
			}
		}
	}

	store, deps, owner := newColdSupervisorProbeTestFixture(t)
	// The probe pair only answers capability help; this pair also accepts the
	// staged submission, without running a provider.
	deps.InitialSupervisorExecutable, _ = writeRefusedContinueSupervisorPair(t, store.RootID)
	deps = withSupervisorProbeRouting(t, deps, owner)
	provider := preflightcase.Fixture{Root: store.Root, Cwd: supervisorfixturepaths.CanonicalTempDir(t)}
	deps.Catalog = preflightcase.Catalog(t, provider.Candidate)
	deps.RunnerExecutable = applaunch.Executable(t)
	deps.PublisherVersion = "sync-measurement"
	brief := filepath.Join(provider.Cwd, "brief.md")
	if err := os.WriteFile(brief, []byte("measure the syncs of one dispatch"), 0o600); err != nil {
		t.Fatal(err)
	}
	dispatchArguments := []string{
		"--root", store.Root, "dispatch", "--provider", "fixture:preflight", "--cwd", provider.Cwd, "--brief", brief,
		"--runner", deps.RunnerExecutable, "--permission", "read-only", "--budget", "1m", "--json",
	}
	measure := func(name string, command func(stdout, stderr io.Writer) int, accept func(int, controlresponse.Envelope) bool) controlresponse.Envelope {
		t.Helper()
		before := traceLength(t, trace)
		var stdout, stderr bytes.Buffer
		code := command(&stdout, &stderr)
		counts := readSyncCounts(t, trace, before)
		var response controlresponse.Envelope
		if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
			t.Fatalf("%s: exit %d stdout %q stderr %q: %v", name, code, stdout.String(), stderr.String(), err)
		}
		if !accept(code, response) {
			t.Fatalf("%s: exit %d response %s stderr %q", name, code, stdout.String(), stderr.String())
		}
		record(name, code, counts)
		want, ok := commandSyncs[name]
		if !ok {
			t.Fatalf("no sync budget for %q", name)
		}
		got := commandSyncBudget{records: counts.records(), lockOpens: counts.lockOpens(), probes: counts.probe}
		if got != want {
			t.Errorf("%s syncs = %+v, want %+v: %v", name, got, want, counts.paths)
		}
		return response
	}
	run := func(name string, arguments []string, dependencies Dependencies, accept func(int, controlresponse.Envelope) bool) controlresponse.Envelope {
		t.Helper()
		return measure(name, func(stdout, stderr io.Writer) int { return Run(arguments, stdout, stderr, dependencies) }, accept)
	}
	admitted := func(code int, response controlresponse.Envelope) bool {
		return code == 0 && response.TaskRecord == "created" && response.Admission == task.AdmissionAdmitted.String()
	}
	succeeded := func(code int, _ controlresponse.Envelope) bool { return code == 0 }
	pending := func(code int, _ controlresponse.Envelope) bool { return code == 3 }

	first := run("first dispatch", dispatchArguments, deps, admitted)
	warm := run("warm private dispatch", dispatchArguments, deps, admitted)
	if first.TaskID == warm.TaskID {
		t.Fatal("the warm dispatch replayed the first task")
	}
	run("status (admitted)", []string{"--root", store.Root, "status", warm.TaskID, "--json"}, deps, succeeded)
	run("collect (admitted)", []string{"--root", store.Root, "collect", warm.TaskID, "--json"}, deps, pending)
	run("wait (admitted)", []string{"--root", store.Root, "wait", "--all", warm.TaskID, "--watch=0s", "--json"}, deps, pending)

	sealedStore, sealedTask, sealed := lifecyclefixture.NewAppTestTask(t, true)
	defer lifecyclefixture.CloseAppTestTask(t, sealedStore, sealedTask)
	sealedDeps := Dependencies{ResourceChecker: resourcecheck.Clear()}
	run("status (sealed)", []string{"--root", sealedStore.Root, "status", sealed.TaskID, "--json"}, sealedDeps, succeeded)
	run("collect (sealed)", []string{"--root", sealedStore.Root, "collect", sealed.TaskID, "--json"}, sealedDeps, succeeded)
	run("collect (collected)", []string{"--root", sealedStore.Root, "collect", sealed.TaskID, "--json"}, sealedDeps, succeeded)
	run("wait (sealed)", []string{"--root", sealedStore.Root, "wait", "--all", sealed.TaskID, "--watch=0s", "--json"}, sealedDeps, succeeded)

	workspaceStore, resource := resourcefixture.NewResource(t)
	workspaceStatus := []string{"--root", workspaceStore.Root, "workspace", "status", resource.Request().WorkspaceID, "--json"}
	runStatus := func(stdout, stderr io.Writer) int {
		return responseclock.Run(t, func() int { return Run(workspaceStatus, stdout, stderr, sealedDeps) })
	}
	measure("workspace status", runStatus, succeeded)
	measure("workspace status (again)", runStatus, succeeded)
	run("workspace list", []string{"--root", workspaceStore.Root, "workspace", "list", "--json"}, sealedDeps, succeeded)

	if traceLength(t, trace) == 0 {
		t.Fatal("the tracer recorded no sync request")
	}
	t.Logf("physical sync requests per command (fsync and F_FULLFSYNC calls):\n%s", report.String())
}

// These disjoint categories cover every sync in the trace.
type commandSyncBudget struct {
	records   int
	lockOpens int
	probes    int
}

// Dispatch publishes task and private supervisor records. Sealed collect
// publishes its result for the first time. Wait needs no store probe.
// Status of an admitted private task writes and syncs a
// task-observation record in the private supervisor store today. Workspace
// status owes its two record syncs: it reconciles the workspace, so its load
// of the workspace journal is an acting read. Its first run also creates the
// workspace's lifetime-owner lock, which costs the two lock-open syncs; the
// repeat reopens that lock and issues none.
var commandSyncs = map[string]commandSyncBudget{
	"first dispatch":           {records: 48, lockOpens: 6, probes: 2},
	"warm private dispatch":    {records: 18, lockOpens: 4, probes: 2},
	"status (admitted)":        {records: 2, probes: 2},
	"collect (admitted)":       {probes: 2},
	"wait (admitted)":          {},
	"status (sealed)":          {probes: 2},
	"collect (sealed)":         {records: 5, probes: 2},
	"collect (collected)":      {probes: 2},
	"wait (sealed)":            {},
	"workspace status":         {records: 2, lockOpens: 2, probes: 2},
	"workspace status (again)": {records: 2, probes: 2},
	"workspace list":           {probes: 2},
}

func traceLength(t *testing.T, trace string) int64 {
	t.Helper()
	info, err := os.Stat(trace)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

// readSyncCounts classifies the trace lines written after offset.
func readSyncCounts(t *testing.T, trace string, offset int64) syncCounts {
	t.Helper()
	counts := syncCounts{paths: make(map[string]int)}
	// A lock open syncs the lock file and then its directory.
	lockParents := make(map[string]int)
	data, err := os.ReadFile(trace)
	if os.IsNotExist(err) {
		return counts
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(data[offset:]), "\n"), "\n") {
		if line == "" {
			continue
		}
		counts.add(line[2:], lockParents)
	}
	return counts
}

// add classifies one synced path. lockParents carries the lock files whose
// directory sync is still expected.
func (c *syncCounts) add(path string, lockParents map[string]int) {
	c.paths[path]++
	info, statErr := os.Lstat(path)
	directory := statErr == nil && info.IsDir()
	private := strings.Contains(path, string(filepath.Separator)+".supervisor"+string(filepath.Separator)) || strings.HasSuffix(path, string(filepath.Separator)+".supervisor")
	switch {
	case !directory && strings.HasSuffix(filepath.Base(path), ".lock"):
		c.lockFile++
		lockParents[filepath.Dir(path)]++
	case directory && lockParents[path] > 0:
		lockParents[path]--
		c.lockParent++
	case strings.Contains(path, string(filepath.Separator)+".probe"+string(filepath.Separator)):
		c.probe++
	case private && directory:
		c.privateDirectory++
	case private:
		c.privateFile++
	case directory:
		c.directory++
	default:
		c.file++
	}
}
