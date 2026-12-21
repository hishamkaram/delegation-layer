package controlfixture

import (
	"example.test/fixture/internal/taskdir"
)

func Read(dir *taskdir.ControlDir) {
	_ = taskdir.ObserveControlReads
	_ = dir.TryObserve            // want "authority/passive-reader taskdir.ControlDir).TryObserve referenced outside its owners: a passive read proves nothing; only a named observer may use it"
	_ = taskdir.ProveControlReads // want "authority/report-only report-only function reads in proving mode taskdir.ProveControlReads"
}

func Other() {
	_ = taskdir.ObserveControlReads // want "authority/passive-reader taskdir.ObserveControlReads referenced outside its owners: a passive read proves nothing; only a named observer may use it"
}
