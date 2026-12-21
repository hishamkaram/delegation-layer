package checkpoint

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/eventlog"
	handshake "github.com/hishamkaram/delegation-layer/internal/testutil/protocolfixture/internal/rendezvous"
)

// Checkpoints belong only to this finite acceptance executable. Every injected
// exit identifies its reached boundary before exiting without deferred cleanup.
type Injector struct {
	faultfixture.BaseFaultInjector
	checkpoint  string
	rendezvous  string
	events      string
	release     string
	timeout     time.Duration
	stages      map[string]stageTrace
	skipCleanup map[string]int
	cleanupDest string
}

type stageTrace struct {
	dest          string
	linkAttempted bool
}

func Register(fs *flag.FlagSet) *Injector {
	c := &Injector{timeout: 10 * time.Second}
	fs.StringVar(&c.checkpoint, "checkpoint", "", "exact crash/fault/hold boundary")
	fs.StringVar(&c.rendezvous, "rendezvous", "", "checkpoint receipt path")
	fs.StringVar(&c.events, "events", "", "ordered operation trace path")
	fs.StringVar(&c.release, "release-file", "", "cooperative release; otherwise a checkpoint self-exits")
	fs.DurationVar(&c.timeout, "wait-budget", 10*time.Second, "finite handshake budget")
	return c
}

func recordKind(path string) string {
	name := filepath.Base(path)
	names := map[string]string{"brief.md": "brief", "task.json": "task", "meta.json": "meta", "submit.json": "submit", "provider.start": "start", "provider.started.json": "started", "provider.exit": "seal", "result.txt": "payload", "publish.reject": "payload", "outcome.json": "outcome"}
	if kind, ok := names[name]; ok {
		return kind
	}
	for suffix, kind := range map[string]string{".claim.json": "session-claim-record", ".release.json": "session-release-record"} {
		if id, ok := strings.CutSuffix(name, suffix); ok && recordid.ValidateTaskID(id) == nil {
			return kind
		}
	}
	return name
}

func (c *Injector) Event(operation, path string) error {
	return eventlog.Record(c.events, operation, filepath.Base(path))
}

func (c *Injector) Point(name string) error {
	if err := c.Event(name, ""); err != nil {
		return err
	}
	if c.checkpoint != name {
		return nil
	}
	if err := handshake.Signal(c.rendezvous, name); err != nil {
		return err
	}
	if c.release != "" {
		return handshake.WaitForFile(c.release, c.timeout)
	}
	os.Exit(3)
	return nil
}

func (c *Injector) fault(operation, path string) error {
	if err := c.Event(operation, path); err != nil {
		return err
	}
	name := "fail-" + recordKind(path) + "-" + operation
	if c.checkpoint != name {
		return nil
	}
	return errors.Join(fmt.Errorf("injected %s", name), handshake.Signal(c.rendezvous, name))
}

func (c *Injector) OnStageWrite(path string, data []byte) (int, error) {
	if c.checkpoint == "fail-"+recordKind(path)+"-short-write" {
		if err := handshake.Signal(c.rendezvous, c.checkpoint); err != nil {
			return 0, err
		}
		return len(data) / 2, nil
	}
	if err := c.fault("write", path); err != nil {
		return 0, err
	}
	return len(data), nil
}

func (c *Injector) OnStageBarrier(path string) error {
	return c.fault("file-barrier", path)
}
func (c *Injector) OnStageClose(path string) error { return c.fault("close", path) }

func (c *Injector) OnBeforeStageCreate(stage, path string) error {
	if c.stages == nil {
		c.stages = make(map[string]stageTrace)
	}
	c.stages[stage] = stageTrace{dest: path}
	return c.Event("stage-create", path)
}

func (c *Injector) OnLink(stage, path string) error {
	trace, ok := c.stages[stage]
	if !ok {
		return fmt.Errorf("link stage has no creation trace: %s", stage)
	}
	if trace.dest != path {
		return fmt.Errorf("link stage destination mismatch: stage=%s got=%s want=%s", stage, path, trace.dest)
	}
	trace.linkAttempted = true
	c.stages[stage] = trace
	if err := c.fault("link", path); err != nil {
		return err
	}
	if recordKind(path) == "seal" {
		if err := c.Point("before-seal"); err != nil {
			return err
		}
	}
	return c.Point("before-" + recordKind(path) + "-link")
}

func (c *Injector) OnPostLinkDirBarrier(path string) error {
	if err := c.Point("after-" + recordKind(path) + "-link-before-barrier"); err != nil {
		return err
	}
	return c.fault("barrier", path)
}

func (c *Injector) OnAfterLinkDirBarrier(path string) error {
	if err := c.Event("barrier-complete", path); err != nil {
		return err
	}
	return c.Point("after-" + recordKind(path) + "-barrier")
}

func (c *Injector) OnCleanupUnlink(stage string) error {
	trace, ok := c.stages[stage]
	if !ok {
		return fmt.Errorf("cleanup stage has no destination trace: %s", stage)
	}
	if !trace.linkAttempted {
		if c.skipCleanup == nil {
			c.skipCleanup = make(map[string]int)
		}
		c.skipCleanup[filepath.Dir(stage)]++
		return nil
	}
	c.cleanupDest = trace.dest
	if err := c.Point("before-" + recordKind(trace.dest) + "-cleanup"); err != nil {
		return err
	}
	return c.fault("cleanup", trace.dest)
}

func (c *Injector) OnCleanupDirBarrier(path string) error {
	if n := c.skipCleanup[path]; n > 0 {
		if n == 1 {
			delete(c.skipCleanup, path)
		} else {
			c.skipCleanup[path] = n - 1
		}
		return nil
	}
	return c.fault("cleanup-barrier", c.cleanupDest)
}

func (c *Injector) OnDirBarrier(path string) error {
	return c.fault("directory-barrier", path)
}

func (c *Injector) OnParentDirBarrier(path string) error {
	return c.fault("parent-barrier", path)
}

func (c *Injector) OnRawWrite(path string) error { return c.fault("raw-write", path) }

func (c *Injector) OnRawBarrier(path string) error {
	return c.fault("raw-barrier", path)
}

func (c *Injector) OnRawClose(path string) error { return c.fault("raw-close", path) }

func (c *Injector) OnRawDirBarrier(path string) error {
	return c.fault("raw-directory-barrier", path)
}

// Prepared acknowledges preparation without triggering a fault or recording a sink event.
func (c *Injector) Prepared() error { return handshake.Signal(c.rendezvous, "prepared") }
