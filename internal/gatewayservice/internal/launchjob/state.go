// Package launchjob interprets launchd state, PID and terminal exit evidence.
package launchjob

import (
	"regexp"
	"strconv"
	"strings"
)

type State struct {
	state string
	PID   int
	Exit  *int
}

var guiJobScalar = regexp.MustCompile(`(?m)^\s*(state|pid|last exit code) = ([a-z 0-9-]+)$`)

func Parse(data []byte) State {
	var state State
	for _, match := range guiJobScalar.FindAllSubmatch(data, -1) {
		switch string(match[1]) {
		case "state":
			if state.state == "" {
				state.state = strings.TrimSpace(string(match[2]))
			}
		case "pid":
			if value, err := strconv.Atoi(string(match[2])); err == nil {
				state.PID = value
			}
		case "last exit code":
			if value, err := strconv.Atoi(string(match[2])); err == nil {
				state.Exit = &value
			}
		}
	}
	return state
}

func (s State) Exited() bool {
	return s.Exit != nil && (s.state == "not running" || s.state == "waiting" || s.state == "exited")
}
