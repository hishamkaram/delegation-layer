// Package succession makes sure that one go-ahead continues a finished task at
// most once.
package succession

// State says what is known about a continuation that has not succeeded yet.
type State uint8

const (
	// Starting is under way.
	Starting State = iota
	// Unclear means that the new task may or may not exist.
	Unclear
)

type attempt struct {
	successor string
	state     State
	problem   string
}

// Desk remembers, for each finished task, the new task that may exist.
type Desk struct{ attempts map[string]*attempt }

func New() *Desk { return &Desk{attempts: map[string]*attempt{}} }

// Begin names the new task before anything starts. It refuses while an earlier
// attempt is open.
func (d *Desk) Begin(task, successor string) bool {
	if d.attempts[task] != nil {
		return false
	}
	d.attempts[task] = &attempt{successor: successor}
	return true
}

// Held returns the open attempt of a task, and why it is unclear.
func (d *Desk) Held(task string) (successor string, state State, problem string, found bool) {
	held := d.attempts[task]
	if held == nil {
		return "", Starting, "", false
	}
	return held.successor, held.state, held.problem, true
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

// Settle closes an attempt by what the answer says about the record of the new
// task. Only "created" and "not_created" are proof. The problem is what went
// wrong, if anything did.
func (d *Desk) Settle(task, record, problem string) Outcome {
	switch record {
	case "created":
		delete(d.attempts, task)
		return Created
	case "not_created":
		delete(d.attempts, task)
		return Refused
	}
	if held := d.attempts[task]; held != nil {
		held.state, held.problem = Unclear, problem
	}
	return Open
}
