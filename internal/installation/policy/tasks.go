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

func Choose(saved, once Tasks) (Tasks, error) {
	if once != "" {
		saved = once
	}
	if saved == "" {
		return Cancel, nil
	}
	if !saved.Valid() {
		return "", ErrChoice
	}
	return saved, nil
}
