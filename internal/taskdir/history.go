package taskdir

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskconnector "github.com/hishamkaram/delegation-layer/internal/task/connector"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/dirscan"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/roothistory"
)

type rootContextInventory struct {
	entries            []roothistory.Entry
	tasks, inspections int
	digest             string
}

// Only canonical local request families retain local connector tokens. Receipts
// derive from these requests; remote references name another destination.
func (s *Store) rootContextHistory(ctx context.Context, expectedToken string) (rootContextInventory, error) {
	inventory := rootContextInventory{entries: []roothistory.Entry{}}
	for _, family := range []string{"tasks", "inspections"} {
		parent := filepath.Join(s.Root, family)
		ids, scanErr := s.scanPrivateDirectoryIDs(ctx, parent, family)
		if scanErr != nil {
			return rootContextInventory{}, scanErr
		}
		count := 0
		for _, id := range ids {
			entry, readErr := s.rootContextHistoryEntry(ctx, family, id, expectedToken)
			readErr = s.classifyScanCandidate(ctx, parent, id, readErr)
			if prooferr.DecisionIs(readErr, taskretirement.ErrTaskPruned) {
				// A task retired after enumeration has left the history.
				continue
			}
			if readErr != nil {
				return rootContextInventory{}, fmt.Errorf("root context inventory %s/%s: %w", family, id, readErr)
			}
			inventory.entries = append(inventory.entries, entry)
			count++
		}
		if family == "tasks" {
			inventory.tasks = count
		} else {
			inventory.inspections = count
		}
	}
	digest, err := roothistory.Digest(inventory.entries)
	if err != nil {
		return rootContextInventory{}, err
	}
	inventory.digest = digest
	return inventory, nil
}

// Under maintenance EX each canonical request contributes exactly one
// directory. The snapshot's typed paths are built from validated IDs here.
// A replay proves root.json through the winner's readback barrier instead.
func (s *Store) proveRootContextInputs(ctx context.Context, entries []roothistory.Entry, replay bool) error {
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		directory := filepath.Dir(filepath.Join(s.Root, filepath.FromSlash(entry.Path)))
		if err := s.acknowledgeDirectory(directory); err != nil {
			return err
		}
	}
	if replay {
		return ctx.Err()
	}
	if err := s.acknowledgeDirectory(s.Root); err != nil {
		return err
	}
	return ctx.Err()
}

func (s *Store) rootContextHistoryEntry(ctx context.Context, family, id, expectedToken string) (roothistory.Entry, error) {
	directory := filepath.Join(s.Root, family, id)
	if err := s.refuseRootContextStages(ctx, directory); err != nil {
		return roothistory.Entry{}, err
	}
	var data []byte
	var connector *taskconnector.ConnectorContext
	name := "task.json"
	if family == "tasks" {
		td := &TaskDir{store: s, TaskID: id, Dir: directory}
		identity, err := td.recordedTaskIdentityContext(ctx)
		if prooferr.ContextInterruptionOnly(err) {
			return roothistory.Entry{}, err
		}
		if err != nil {
			// A passive preparer has no admission fence or task owner leases.
			// Absence cannot safely classify a preparation/refusal fragment here.
			return roothistory.Entry{}, prooferr.Classify(task.ErrEvidenceFault, fmt.Errorf("cannot classify canonical task request: %w", err))
		}
		data, connector = identity.data, identity.request.ConnectorContext
	} else {
		name = "request.json"
		var err error
		data, err = s.readBytesContext(ctx, filepath.Join(directory, name), controlrecord.MaxControlRecordSize)
		if err != nil {
			return roothistory.Entry{}, err
		}
		request, err := roothistory.Inspection(data, s.RootID, id)
		if err != nil {
			return roothistory.Entry{}, err
		}
		connector = request.Task.ConnectorContext
	}
	return roothistory.Request(family, id, name, data, connector, expectedToken)
}

func (s *Store) refuseRootContextStages(ctx context.Context, directory string) error {
	return s.refuseRootContextStagesExcept(ctx, directory, "")
}

func (s *Store) refuseRootContextStagesExcept(ctx context.Context, directory, ownedStage string) error {
	dir, err := s.openDir(directory)
	if err != nil {
		return err
	}
	return dirscan.Scan(ctx.Err, dir, func(name string) error {
		if name != ownedStage && (strings.HasPrefix(name, "stage.") || strings.HasPrefix(name, "root-upgrade.") || strings.HasPrefix(name, "root-context.")) {
			return fmt.Errorf("%w: unresolved staging entry %s", task.ErrEvidenceFault, name)
		}
		return nil
	})
}
