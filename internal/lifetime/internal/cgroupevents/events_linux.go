//go:build linux

package cgroupevents

import (
	"bufio"
	"errors"
	"strconv"
	"strings"
)

func Empty(data []byte) (bool, error) {
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	seen := false
	populated := false
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 {
			return false, errors.New("cgroup.events line is malformed")
		}
		value, err := strconv.ParseUint(fields[1], 10, 8)
		if err != nil || value > 1 {
			return false, errors.New("cgroup.events value is malformed")
		}
		if fields[0] != "populated" {
			continue
		}
		if seen {
			return false, errors.New("cgroup.events has duplicate populated field")
		}
		seen = true
		populated = value == 1
	}
	if err := scanner.Err(); err != nil {
		return false, err
	}
	if !seen {
		return false, errors.New("cgroup.events has no populated field")
	}
	return !populated, nil
}
