package collection

import (
	"errors"
	"io"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// captureStdout returns what run wrote to standard output.
func captureStdout(t *testing.T, run func() int) (int, string) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = writer
	code := run()
	os.Stdout = original
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	output, err := io.ReadAll(reader)
	if err = errors.Join(err, reader.Close()); err != nil {
		t.Fatal(err)
	}
	return code, string(output)
}

// A collection whose publication proof failed reports uncertain durability,
// never the class also joined beside it, and projects no outcome: a winner
// returned beside the failed proof is not established.
func TestCollectionResultReportsUncertaintyWithoutTheOutcome(t *testing.T) {
	pubErr := errors.Join(prooferr.ErrUncertainDurability, task.ErrOutcomeConflict)
	if code := Error(pubErr); code != 13 {
		t.Fatalf("uncertain conflict exit = %d; want 13", code)
	}
	outcome := &taskoutcome.OutcomeRecord{TaskID: "fixture", Verdict: "accepted"}
	code, output := captureStdout(t, func() int { return Result(nil, outcome, nil, pubErr, false) })
	if code != 13 || output != "" {
		t.Fatalf("collection over a failed proof = exit %d, output %q; want 13 and no projected outcome", code, output)
	}
}
