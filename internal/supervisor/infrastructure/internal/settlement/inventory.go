package settlement

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/startupread"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Load reads an attempt's evidence in the reverse of the order its owner writes
// it. A passive reader can run beside that owner: a record written between two
// reads then shows an earlier moment, never a publication without assumption.
func Load(ctx context.Context, reader startupread.OwnerReader, pin taskdir.RootPin, reference infrastartup.StartupReference) (Evidence, error) {
	intent, err := startupread.ReferencedIntent(ctx, reader, pin, reference)
	if err != nil {
		return Evidence{}, err
	}
	publication, err := reader.ReadPublication(ctx, recordpath.PublicationName(reference.Sequence))
	published := err == nil
	if err != nil && !task.RecordAbsent(err) {
		return Evidence{}, err
	}
	evidence := Evidence{Intent: intent}
	assumption, err := startupread.Assumption(ctx, reader, pin, reference)
	if err == nil {
		evidence.Assumption = &assumption
	} else if !task.RecordAbsent(err) {
		return Evidence{}, err
	}
	if !published {
		return evidence, nil
	}
	if evidence.Assumption == nil {
		return Evidence{}, fmt.Errorf("%w: owner publication has no assumption", task.ErrEvidenceFault)
	}
	if _, err = publication.Digest(intent, *evidence.Assumption); err != nil {
		return Evidence{}, prooferr.Classify(task.ErrEvidenceFault, err)
	}
	evidence.Publication = &publication
	return evidence, nil
}

func ValidateInventory(ctx context.Context, reader startupread.OwnerReader, pin taskdir.RootPin, reference infrastartup.StartupReference) (bool, error) {
	names, err := reader.Names(ctx)
	if err != nil {
		return false, err
	}
	listed := false
	for _, name := range names {
		if strings.HasPrefix(name, "settlement-") {
			sequence, parseErr := recordpath.IntentSequence("intent-" + strings.TrimPrefix(name, "settlement-"))
			if parseErr != nil {
				return false, parseErr
			}
			listed = listed || sequence == reference.Sequence
			continue
		}
		if err = ValidateNamedEvidence(ctx, reader, pin, name); err != nil {
			return false, err
		}
	}
	return listed, nil
}

func ValidateNamedEvidence(ctx context.Context, reader startupread.OwnerReader, pin taskdir.RootPin, name string) error {
	prefix := startupEvidencePrefix(name)
	if prefix == "" {
		return nil
	}
	sequence, parseErr := recordpath.IntentSequence("intent-" + strings.TrimPrefix(name, prefix))
	if parseErr != nil {
		return parseErr
	}
	intent, readErr := startupread.ReadPinnedIntent(ctx, reader, pin, sequence)
	if readErr != nil {
		return recordpath.EvidenceFault(readErr)
	}
	recordReference, referenceErr := infrastartup.ReferenceStartup(intent)
	if referenceErr != nil {
		return referenceErr
	}
	evidence, evidenceErr := Load(ctx, reader, pin, recordReference)
	if evidenceErr != nil {
		return recordpath.EvidenceFault(evidenceErr)
	}
	if (prefix == "assumption-" && evidence.Assumption == nil) || (prefix == "publication-" && evidence.Publication == nil) {
		return errors.Join(task.ErrEvidenceFault, os.ErrNotExist)
	}
	return nil
}

func startupEvidencePrefix(name string) string {
	for _, prefix := range []string{"assumption-", "publication-"} {
		if strings.HasPrefix(name, prefix) {
			return prefix
		}
	}
	return ""
}
