package taskdir

import (
	"context"
	"path/filepath"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/persisttime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

func (td *TaskDir) Inspect() (*taskfacts.TaskInspection, error) {
	return td.InspectContext(context.Background())
}

func (td *TaskDir) InspectContext(ctx context.Context) (*taskfacts.TaskInspection, error) {
	return td.inspectContext(ctx, ObserveControlReads)
}

func (td *TaskDir) inspectContext(ctx context.Context, onRefusal ControlReading) (*taskfacts.TaskInspection, error) {
	if err := persisttime.Err(ctx); err != nil {
		return nil, err
	}
	insp := &taskfacts.TaskInspection{TaskID: td.TaskID, Publication: task.PublicationUnknown}
	if err := td.inspectPresence(insp); err != nil {
		return insp, td.publicationRefusal(onRefusal, err)
	}
	_, meta, spec, metaHash, err := td.loadAndValidatePreparedSetContext(ctx)
	if err != nil {
		return insp, td.publicationRefusal(onRefusal, err)
	}
	if insp.OutcomeExists {
		return td.inspectWinnerContext(ctx, insp, meta, spec, metaHash, onRefusal)
	}
	if insp.SealExists {
		if _, err = td.readSealForDecision(ctx, meta.Predicate, spec, metaHash, onRefusal); err != nil {
			return insp, err
		}
		insp.Publication = task.PublicationPending
	}
	// An unselected payload alone provides no terminal authority.
	for _, name := range []string{"result.txt", "publish.reject"} {
		exists, e := td.store.exists(filepath.Join(td.Dir, name))
		if e != nil && !task.RecordAbsent(e) {
			return insp, td.publicationRefusal(onRefusal, e)
		}
		if exists {
			insp.PayloadBasename = name
			insp.Publication = task.PublicationPending
		}
	}
	return insp, nil
}

// InspectDurableContext is InspectContext for a caller that acts on what it
// finds: it reports a task terminal, refuses or repeats a submission or
// start, suppresses a cancellation, or removes the task's queue row. Every
// record an inspection reads lives in the task directory, so one barrier of
// that directory after the reads proves them all. A failed barrier returns
// no inspection beside the uncertainty: nothing unproven reaches a response.
// Reports of current state keep InspectContext, which syncs nothing.
func (td *TaskDir) InspectDurableContext(ctx context.Context) (*taskfacts.TaskInspection, error) {
	return td.inspectForAction(ctx, false)
}

// InspectPublicationContext proves a late publication or a refusal based on
// visible records. Without a publication the other fields are observations
// only. Callers acting on those fields must use InspectDurableContext.
func (td *TaskDir) InspectPublicationContext(ctx context.Context) (*taskfacts.TaskInspection, error) {
	return td.inspectForAction(ctx, true)
}

func (td *TaskDir) inspectForAction(ctx context.Context, publicationOnly bool) (*taskfacts.TaskInspection, error) {
	inspection, err := td.inspectContext(ctx, ProveControlReads)
	if err != nil {
		return nil, err
	}
	if publicationOnly && !inspection.HasPublication() {
		return inspection, nil
	}
	if err = td.store.acknowledgeDirectory(td.Dir); err != nil {
		return nil, err
	}
	return inspection, nil
}

func (td *TaskDir) inspectPresence(insp *taskfacts.TaskInspection) error {
	for _, entry := range []struct {
		name    string
		present *bool
	}{
		{"brief.md", &insp.BriefExists}, {"task.json", &insp.TaskExists}, {"meta.json", &insp.MetaExists}, {"submit.json", &insp.SubmitExists}, {"provider.start", &insp.StartExists}, {"provider.started.json", &insp.StartedExists}, {"provider.exit", &insp.SealExists}, {"outcome.json", &insp.OutcomeExists},
	} {
		present, err := td.store.entryExists(filepath.Join(td.Dir, entry.name))
		*entry.present = present
		if err != nil {
			return err
		}
	}
	return nil
}

func (td *TaskDir) inspectWinnerContext(ctx context.Context, insp *taskfacts.TaskInspection, meta *taskmeta.MetaRecord, spec, metaHash string, onRefusal ControlReading) (*taskfacts.TaskInspection, error) {
	winner, e := td.readWinnerContext(ctx, meta, spec, metaHash, onRefusal)
	if e != nil {
		return insp, e
	}
	// The winner is reported only once every check of its directory passed.
	other := taskfacts.AlternatePayload(winner)
	extra, e := td.store.exists(filepath.Join(td.Dir, other))
	if e != nil {
		return insp, td.publicationRefusal(onRefusal, e)
	}
	insp.ApplyWinner(winner, other, extra)
	return insp, nil
}
