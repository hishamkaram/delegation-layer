// Package notification watches the originating package while a managed host
// is already running. Only the installation owner can decide to activate it.
package notification

import (
	"context"
	"log"
	"path/filepath"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/notification/probe"
	"github.com/hishamkaram/delegation-layer/internal/installation/sessionjob"
)

// Start lends the watcher to a single foreground host until it exits or execs.
func Start(parent context.Context, root string) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		watch(ctx, root)
	}()
	return func() { cancel(); <-done }
}

func watch(ctx context.Context, root string) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	w := watcher{root: root, start: sessionjob.Start}
	var reported string
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := w.inspect(ctx)
			message := ""
			if err != nil {
				message = diagnostic.Summary(err, diagnostic.Selection)
			}
			if message != "" && message != reported && ctx.Err() == nil {
				log.Print(message)
			}
			reported = message
		}
	}
}

type watcher struct {
	root      string
	start     func(context.Context, string, []string) error
	submitted map[submission]bool
}

type submission struct {
	installation activation.Installation
	version      string
}

func (w *watcher) inspect(ctx context.Context) error {
	s, err := activation.Read()
	if err != nil || s.Change != nil {
		return err
	}
	i, ok := s.Binding(w.root)
	if !ok {
		return nil
	}
	update, err := probe.Detect(ctx, i)
	if err != nil || update.Version == "" {
		return err
	}
	key := submission{installation: i, version: update.Version}
	if w.submitted[key] {
		return nil
	}
	// A host must not own the lifetime of the process that will pause it.
	// Remember even an uncertain submission for this watcher's lifetime.
	if w.submitted == nil {
		w.submitted = make(map[submission]bool)
	}
	w.submitted[key] = true
	runner := filepath.Join(i.Bin, "delegate-run")
	return diagnostic.Submission.Wrap(w.start(ctx, runner, append(update.Args, "--root", w.root)))
}
