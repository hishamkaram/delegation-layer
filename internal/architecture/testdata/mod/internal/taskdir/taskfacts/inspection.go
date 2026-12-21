// Package taskfacts models the detached inspection returned by the fixture store.
package taskfacts

type TaskInspection struct{ published bool }

func (i *TaskInspection) HasPublication() bool { return i != nil && i.published }

func Published() *TaskInspection { return &TaskInspection{published: true} }
