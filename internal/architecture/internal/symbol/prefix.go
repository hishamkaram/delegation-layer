// Package symbol names shared module-relative object prefixes for the typed guard.
package symbol

const (
	TaskPkg     = "internal/task."
	ProofPkg    = "internal/task/prooferr."
	TaskdirPkg  = "internal/taskdir."
	ControlPkg  = "internal/pueue."
	ControlDir  = "(*internal/taskdir.ControlDir)."
	TaskDir     = "(*internal/taskdir.TaskDir)."
	Store       = "(*internal/taskdir.Store)."
	ReadOnly    = "(*internal/taskdir.ReadOnlyStore)."
	Transaction = "(*internal/taskdir.ControlTransaction)."
	Client      = "(*internal/pueue.Client)."
)
