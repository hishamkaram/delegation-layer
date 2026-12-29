package app

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

// BenchmarkStatusByOutputSize records what status costs as captured output
// grows, while the provider runs and after the task finished. It asks no
// supervisor, whose own cost does not depend on the output.
func BenchmarkStatusByOutputSize(b *testing.B) {
	for _, finished := range []bool{false, true} {
		for _, size := range []struct {
			name  string
			bytes int64
		}{{"1MiB", 1 << 20}, {"100MiB", 100 << 20}, {"1GiB", 1 << 30}} {
			b.Run(fmt.Sprintf("finished=%t/%s", finished, size.name), func(b *testing.B) {
				root, id := taskWithOutput(b, size.bytes, finished)
				arguments := Arguments{Values: commandinput.Values{Root: root, TaskID: id}}
				deps := Dependencies{ResourceChecker: resourcecheck.Clear()}
				b.ReportAllocs()
				for b.Loop() {
					if result := status(arguments, deps); result.err != nil || (result.response.Outcome != nil) != finished || result.response.Activity == nil {
						b.Fatalf("status = %+v", result)
					}
				}
			})
		}
	}
}

func taskWithOutput(b *testing.B, size int64, finished bool) (root, id string) {
	b.Helper()
	store, td, _ := lifecyclefixture.NewAppTestTask(b, false)
	permit, err := td.PrepareStart(0)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			b.Error(releaseErr)
		}
	})
	if err = errors.Join(permit.Consume(), td.RecordStarted(0), td.WriteRawFrom(strings.NewReader("answer\n"), io.LimitReader(zeros{}, size))); err != nil {
		b.Fatal(err)
	}
	if finished {
		publishBenchmarkTask(b, td, permit)
	}
	return store.Root, td.TaskID
}

func publishBenchmarkTask(b *testing.B, td *taskdir.TaskDir, permit *taskdir.StartPermit) {
	b.Helper()
	if _, err := td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		b.Fatal(err)
	}
	if err := permit.Release(); err != nil {
		b.Fatal(err)
	}
	outcome, cleanup, err := td.Collect(predicateref.FixturePredicateRef())
	if outcome == nil || errors.Join(cleanup, err) != nil {
		b.Fatalf("publication = %+v, %v, %v", outcome, cleanup, err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
