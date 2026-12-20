package command

import (
	"fmt"
)

func NoPositional(command string, positional []string) error {
	if len(positional) != 0 {
		return fmt.Errorf("unexpected extra argument %q for %s", positional[0], command)
	}
	return nil
}
