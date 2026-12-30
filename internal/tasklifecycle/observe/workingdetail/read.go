package workingdetail

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
)

// tailBytes is how much of the output is read, however long it is.
const tailBytes = 64 << 10

// Converters picks the converter of a saved request, if there is one.
type Converters interface {
	Display(taskspec.TaskRecord) (display.Converter, bool)
}

// Fill sets the detail of a task that is working. Any other state, a provider
// without a converter and a failed read leave it empty.
func Fill(ctx context.Context, store *taskdir.ReadOnlyStore, converters Converters, id string, state *activity.State) error {
	if state == nil || state.Name != activity.Working {
		return nil
	}
	detail, err := read(ctx, store, converters, id)
	if err != nil {
		return fmt.Errorf("working detail: %w", err)
	}
	state.Detail = detail
	return nil
}

func read(ctx context.Context, store *taskdir.ReadOnlyStore, converters Converters, id string) (_ string, resultErr error) {
	request, err := store.ReadTaskRequest(ctx, id)
	if err != nil {
		return "", err
	}
	converter, found := converters.Display(*request)
	if !found {
		return "", nil
	}
	file, err := store.OpenCapturedFile(ctx, id, "stdout")
	if err != nil || file == nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	start := max(file.Size()-tailBytes, 0)
	tail := make([]byte, file.Size()-start)
	if _, err = io.ReadFull(io.NewSectionReader(file, start, int64(len(tail))), tail); err != nil {
		return "", err
	}
	if start > 0 {
		// The first line began before the tail.
		_, tail, _ = bytes.Cut(tail, []byte{'\n'})
	}
	return newest(tail, converter)
}
