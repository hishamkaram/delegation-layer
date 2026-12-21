// Package installation defines scheduler installation health and valid observation states.
package installation

// Health is an observation of the original host's selected files,
// not launch authority. It never includes executable contents or environment.
type Health struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Role   string `json:"role,omitempty"`
}

func Stopping() Health {
	return Health{State: "unknown", Reason: "installation_host_stopping"}
}

func Valid(health Health) bool {
	role := health.Role == "delegate" || health.Role == "delegate_run"
	switch health.State {
	case "available":
		return health.Reason == "" && health.Role == ""
	case "degraded":
		return role && (health.Reason == "installation_missing" || health.Reason == "installation_changed" || health.Reason == "installation_unusable")
	case "unknown":
		switch health.Reason {
		case "installation_observation_incomplete", "installation_baseline_unavailable":
			return role
		case "installation_probe_pending", "installation_host_stopping":
			return health.Role == ""
		default:
			return false
		}
	default:
		return false
	}
}
