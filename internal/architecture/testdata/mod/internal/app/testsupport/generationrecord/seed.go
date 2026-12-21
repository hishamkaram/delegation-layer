package generationrecord

import (
	"context"

	"example.test/fixture/internal/taskdir"
)

func WriteGroup(dir *taskdir.ControlDir) {
	_, _ = dir.Put("request.json", 1)
	_, _ = dir.PutContext(context.Background(), "request.json", 1) // want "ownership/journal taskdir.ControlDir).PutContext referenced outside its owners: control writes belong to the journal owner"
}

func Other(dir *taskdir.ControlDir) {
	_, _ = dir.Put("request.json", 1) // want "ownership/journal taskdir.ControlDir).Put referenced outside its owners: control writes belong to the journal owner"
}
