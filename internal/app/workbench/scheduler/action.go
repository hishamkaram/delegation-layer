package scheduler

import (
	"errors"
)

func Validate(action string) error {
	if action != "status" && action != "stop" && action != "migrate" {
		return errors.New("scheduler serve/run require an independent foreground terminal")
	}
	return nil
}
