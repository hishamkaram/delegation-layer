package reconciliation

import (
	"fmt"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/terminal"
)

// Write tells the person what finished late, what is unresolved and how to look
// it up, after the terminal is restored.
func Write(output io.Writer, tracker *session.Tracker, state session.State, joinErr error, restart bool) error {
	if err := writeLateCompletions(output, state.Completed, tracker, &restart); err != nil {
		return err
	}
	if err := writeReconciliation(output, state.Pending); err != nil {
		return err
	}
	if joinErr != nil {
		if _, err := fmt.Fprintln(output, "Observation shutdown did not finish within its grace; process exit will release remaining session handles."); err != nil {
			return err
		}
	}
	if restart {
		if _, err := fmt.Fprintln(output, "Restart required: this root retained cleanup custody. Do not force-close or replay the failed operation."); err != nil {
			return err
		}
	}
	return nil
}

func writeReconciliation(output io.Writer, pending []session.Operation) error {
	for _, op := range pending {
		if op.Kind == session.Read {
			if _, err := fmt.Fprintf(output, "Cancelled observation still closing: %s.\n", terminal.Safe(op.Reference.Description)); err != nil {
				return err
			}
			continue
		}
		if _, err := fmt.Fprintf(output, "Unresolved: %s. Do not automatically retry.\n", terminal.Safe(op.Reference.Description)); err != nil {
			return err
		}
		if len(op.Reference.Command) > 0 {
			if _, err := fmt.Fprintln(output, "Inspect: "+quotedCommand(op.Reference.Command)); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeLateCompletions(output io.Writer, completions []session.Completion, tracker *session.Tracker, restart *bool) error {
	for _, completion := range completions {
		if err := writeCompletedReferences(output, []session.Reference{completion.Reference}); err != nil {
			return err
		}
		*restart = *restart || completion.RestartRequired
		if completion.Err != nil {
			text := terminal.Safe(completion.Err.Error())
			if len(text) > 2048 {
				text = text[:2048] + "…"
			}
			if _, err := fmt.Fprintln(output, "Operation error: "+text); err != nil {
				return err
			}
		}
		tracker.Acknowledge(completion.ID)
	}
	return nil
}

func quotedCommand(argv []string) string {
	quoted := make([]string, len(argv))
	for i, arg := range argv {
		if terminal.Safe(arg) != arg {
			return "[reference contains terminal controls; inspect the recorded context explicitly]"
		}
		quoted[i] = "'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'"
	}
	return strings.Join(quoted, " ")
}

func writeCompletedReferences(output io.Writer, references []session.Reference) error {
	for _, ref := range references {
		if _, err := fmt.Fprintln(output, "Operation returned while closing: "+terminal.Safe(ref.Description)); err != nil {
			return err
		}
		if len(ref.Command) > 0 {
			if _, err := fmt.Fprintln(output, "Inspect: "+quotedCommand(ref.Command)); err != nil {
				return err
			}
		}
	}
	return nil
}
