// Package succession makes sure that one go-ahead continues a finished task at
// most once.
package succession

import "github.com/hishamkaram/delegation-layer/internal/task/unsent"

// State says what is known about a continuation that has not succeeded yet.
type State uint8

const (
	// Starting is under way.
	Starting State = iota
	// Unclear means that the new task may or may not exist.
	Unclear
)

// Attempt is one start and what is known about it.
type Attempt struct {
	unsent.Start
	State   State
	Problem string
}

// Desk remembers, for each finished task, the new task that may exist.
type Desk struct{ attempts map[string]*Attempt }

func New() *Desk { return &Desk{attempts: map[string]*Attempt{}} }

// Begin names the new task before anything starts. It refuses while an earlier
// attempt is open.
func (d *Desk) Begin(task string, start unsent.Start) bool {
	if d.attempts[task] != nil {
		return false
	}
	d.attempts[task] = &Attempt{Start: start}
	return true
}

// Restore takes a start that an earlier screen did not settle.
func (d *Desk) Restore(task string, start unsent.Start) {
	d.attempts[task] = &Attempt{Start: start, State: Unclear, Problem: "the screen that started it did not see the answer"}
}

// Held returns the open attempt of a task, or nil.
func (d *Desk) Held(task string) *Attempt { return d.attempts[task] }

// Unsettled returns the start of a task that is not settled, or nil.
func (d *Desk) Unsettled(task string) *unsent.Start {
	if held := d.attempts[task]; held != nil {
		start := held.Start
		return &start
	}
	return nil
}

// Repeat returns an unclear start, to be run again exactly as it was. The same
// name never makes a second task.
func (d *Desk) Repeat(task string) (unsent.Start, bool) {
	held := d.attempts[task]
	if held == nil || held.State != Unclear {
		return unsent.Start{}, false
	}
	held.State = Starting
	return held.Start, true
}

// GiveUp drops an unclear start, so that another one may be made. Only the person
// can know that this is right.
func (d *Desk) GiveUp(task string) (unsent.Start, bool) {
	held := d.attempts[task]
	if held == nil || held.State != Unclear {
		return unsent.Start{}, false
	}
	delete(d.attempts, task)
	return held.Start, true
}

// Outcome is what the answer to an attempt proves.
type Outcome uint8

const (
	// Open means that the new task may exist. Nothing else may be started.
	Open Outcome = iota
	Created
	// Refused means that there is no new task, so the person may try again.
	Refused
)

// Judge says what an answer proves by what it says about the record of the new
// task. Only "created" proves that there is one. "not_created" is about this run
// alone, so it proves nothing once an earlier run was unclear.
func Judge(record string, repeated bool) Outcome {
	switch {
	case record == "created":
		return Created
	case record == "not_created" && !repeated:
		return Refused
	}
	return Open
}

// Settle takes what became of an attempt. The problem is what went wrong, if
// anything did. It reports false if the attempt was settled before.
func (d *Desk) Settle(task, successor string, outcome Outcome, problem string) bool {
	held := d.attempts[task]
	if held == nil || held.TaskID != successor {
		return false
	}
	if outcome == Open {
		held.State, held.Problem = Unclear, problem
	} else {
		delete(d.attempts, task)
	}
	return true
}
