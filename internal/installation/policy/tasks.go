// Package policy owns upgrade task handling. A missing preference has one
// default. Invalid or incomplete choices never imply permission to cancel.
package policy

import "errors"

type Tasks string

const (
	Cancel Tasks = "cancel"
	Wait   Tasks = "wait"
	Ask    Tasks = "ask"
	Manual Tasks = "manual"
)

var ErrChoice = errors.New("choose cancel, wait, manual or ask")

func (t Tasks) Valid() bool { return t == Cancel || t == Wait || t == Ask || t == Manual }

// Choose decides what happens to tasks: the choice for this upgrade goes before
// the saved one. With keep, tasks finish where that would cancel them; a choice
// to wait, be asked or decide stays.
func Choose(saved, once Tasks, keep bool) (Tasks, error) {
	if once != "" {
		saved = once
	}
	if saved == "" {
		saved = Cancel
	}
	if !saved.Valid() {
		return "", ErrChoice
	}
	if keep && saved == Cancel {
		return Wait, nil
	}
	return saved, nil
}
