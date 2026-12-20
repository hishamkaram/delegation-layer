package seal

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	injection "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/claimfailure"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/cleanup"
	collection "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/collection"
	fixtureoutput "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/output"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/runnerstart"
)

type sealOptions struct {
	claim                                                 runnerstart.Options
	root                                                  string
	stdout, stderr, stdoutFile, stderrFile, reason, state string
	exit                                                  int
	publish                                               bool
}

func parseSeal(args []string) (*sealOptions, int) {
	fs := flag.NewFlagSet("seal", flag.ContinueOnError)
	o := &sealOptions{}
	fs.StringVar(&o.root, "root", "", "store root")
	fs.StringVar(&o.claim.ID, "task-id", "", "task ID")
	fs.StringVar(&o.claim.Budget, "budget", "", "optional exact immutable budget")
	fs.StringVar(&o.claim.Sink, "fake-sink-event", "", "actual fake Start entry recorder")
	fs.StringVar(&o.stdout, "raw-stdout", "fixture answer\n", "finite fake stdout")
	fs.StringVar(&o.stderr, "raw-stderr", "", "finite fake stderr")
	fs.StringVar(&o.stdoutFile, "raw-stdout-file", "", "stream stdout from regular fixture input")
	fs.StringVar(&o.stderrFile, "raw-stderr-file", "", "stream stderr from regular fixture input")
	fs.StringVar(&o.reason, "reason", "", "definite invocation failure reason")
	fs.StringVar(&o.state, "inv-state", exitrecord.InvocationStarted, "started or start_failed")
	fs.IntVar(&o.exit, "exit-code", 0, "observed exit code")
	fs.BoolVar(&o.publish, "publish", false, "finalize under the same continuous runner lease")
	o.claim.Checkpoint = injection.Register(fs)
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || o.root == "" || o.claim.ID == "" {
		return nil, 2
	}
	if o.state != exitrecord.InvocationStarted && o.state != exitrecord.InvocationStartFailed {
		return nil, 2
	}
	return o, 0
}

func fixtureRawInput(text, path string) (io.ReadCloser, error) {
	if path == "" {
		return io.NopCloser(strings.NewReader(text)), nil
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("raw input must be a regular fixture file")
	}
	return os.Open(path)
}

func writeFixtureRaw(td *taskdir.TaskDir, name, text, path string, c *injection.Injector) error {
	input, err := fixtureRawInput(text, path)
	if err != nil {
		return err
	}
	writer, err := td.OpenRawWriter(name)
	if err != nil {
		return errors.Join(err, input.Close())
	}
	_, writeErr := io.Copy(writer, input)
	inputErr := input.Close()
	if writeErr == nil && inputErr == nil && name == "stdout" {
		if err = c.Point("raw-writer-open"); err != nil {
			return errors.Join(err, writer.Close())
		}
	}
	return errors.Join(writeErr, inputErr, writer.Close())
}

func sealWithLease(cleanupResult *cleanup.Result, td *taskdir.TaskDir, o *sealOptions) int {
	permit, code := runnerstart.Prepare(cleanupResult, td, &o.claim)
	if code != 0 {
		return code
	}
	defer func() { cleanupResult.Report(permit.Release()) }()
	if o.state == exitrecord.InvocationStarted {
		if code = runnerstart.Consume(td, permit, &o.claim); code != 0 {
			return code
		}
	} else {
		if err := permit.Consume(); err != nil {
			return claimfailure.Exit(err, task.ErrAlreadyStarted, 11)
		}
		if err := o.claim.Checkpoint.Point("after-start-consume"); err != nil {
			return claimfailure.Exit(err, task.ErrAlreadyStarted, 11)
		}
	}
	if err := writeFixtureRaw(td, "stdout", o.stdout, o.stdoutFile, o.claim.Checkpoint); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := writeFixtureRaw(td, "stderr", o.stderr, o.stderrFile, o.claim.Checkpoint); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_, meta, err := td.PreparedRecords()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	seal, err := td.Seal(o.state, o.exit, o.reason, meta.Predicate)
	if err != nil {
		return collection.Error(err)
	}
	if o.publish {
		outcome, cleanupErr, pubErr := td.Finalize(meta.Predicate)
		return collection.Result(td, outcome, cleanupErr, pubErr, false)
	}
	return fixtureoutput.JSON(map[string]any{"status": "sealed", "task_id": o.claim.ID, "manifest_sha": seal.ManifestSHA256, "seal": seal})
}

func Run(args []string, cleanupResult *cleanup.Result) int {
	o, code := parseSeal(args)
	if code != 0 {
		return code
	}
	s, err := taskdir.OpenStore(o.root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer cleanupResult.CloseStore(s)
	s.SetFaultInjector(o.claim.Checkpoint)
	td, err := s.OpenTask(o.claim.ID)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer cleanupResult.CloseTask(td)
	return sealWithLease(cleanupResult, td, o)
}
