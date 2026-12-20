package managerstate

type State string

const (
	StateAbsent     State = "absent"
	StateInactive   State = "inactive"
	StateRunning    State = "running"
	StateRegistered State = "registered"
	StatePending    State = "pending"
	StateUnknown    State = "unknown"
)

// Status is a service-manager observation, never Native task closure.
type Status struct {
	Name          string `json:"name"`
	Installed     bool   `json:"installed"`
	State         State  `json:"state"`
	StopRequested bool   `json:"stop_requested"`
}
