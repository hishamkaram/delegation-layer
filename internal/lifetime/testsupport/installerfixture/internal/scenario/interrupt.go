//go:build darwin || linux

// Package scenario defines the only supported interruptions of install.sh.
package scenario

import (
	"fmt"
	"syscall"
)

type Step struct {
	Phase  string
	Signal syscall.Signal
}

func Steps(name string) ([]Step, error) {
	switch name {
	case "HUP-curl":
		return []Step{{"curl", syscall.SIGHUP}}, nil
	case "INT-curl":
		return []Step{{"curl", syscall.SIGINT}}, nil
	case "TERM-curl":
		return []Step{{"curl", syscall.SIGTERM}}, nil
	case "HUP-install":
		return []Step{{"install", syscall.SIGHUP}}, nil
	case "INT-install":
		return []Step{{"install", syscall.SIGINT}}, nil
	case "TERM-install":
		return []Step{{"install", syscall.SIGTERM}}, nil
	case "TERM-install-cleanup":
		return []Step{{"install", syscall.SIGTERM}, {"cleanup", syscall.SIGHUP}}, nil
	default:
		return nil, fmt.Errorf("unsupported installer interruption")
	}
}
