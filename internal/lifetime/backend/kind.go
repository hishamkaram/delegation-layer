package backend

// Kind identifies the operating-system scope backend.
type Kind string

const (
	KindCgroupV2     Kind = "cgroup-v2"
	KindProcessGroup Kind = "process-group"
)

// Assurance describes the containment guarantee provided by a scope.
type Assurance string

const (
	AssuranceExact       Assurance = "exact"
	AssuranceCooperative Assurance = "cooperative"
)
