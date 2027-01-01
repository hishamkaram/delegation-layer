package wire

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	FloodLine  = "flood-after-fault\n"
	FloodLines = 60000
)

// Script is the child side of a deterministic line protocol:
// "<x" reads frame x, ">x" writes record x, ">eof" ends the output, and "<eof"
// requires that no other input arrives before natural EOF.
func Script(mode string) ([]string, bool) {
	script, ok := map[string][]string{
		"protocol-exchange":     {"<start", ">request", "<response", ">done", "<eof", ">late"},
		"protocol-incomplete":   {"<start", ">request", "<response"},
		"protocol-wait":         {"<start", ">waiting", "<eof"},
		"protocol-event":        {"<start", ">event", "<eof"},
		"protocol-done-event":   {"<start", ">done", "<eof", ">event"},
		"protocol-done-request": {"<start", ">done", "<eof", ">request"},
		"protocol-flood":        {"<start", ">malformed", "<eof", ">flood"},
		"protocol-interactive":  {">ready", ">done", "<eof"},
		"protocol-output-ends":  {">ready", ">eof", "<eof"},
	}[mode]
	return script, ok
}

func Run(script []string) error {
	input := bufio.NewReader(os.Stdin)
	for _, step := range script {
		if err := protocolHelperStep(input, step); err != nil {
			_, writeErr := fmt.Fprintln(os.Stderr, err)
			return errors.Join(err, writeErr)
		}
	}
	return nil
}

func protocolHelperStep(input *bufio.Reader, step string) error {
	switch {
	case step == "<eof":
		rest, err := io.ReadAll(input)
		if err == nil && len(rest) != 0 {
			err = fmt.Errorf("input after protocol end: %q", rest)
		}
		if err != nil {
			return err
		}
		_, err = io.WriteString(os.Stderr, "stdin-eof\n")
		return err
	case step == ">eof":
		return os.Stdout.Close()
	case step == ">flood":
		_, err := io.WriteString(os.Stdout, strings.Repeat(FloodLine, FloodLines))
		return err
	case strings.HasPrefix(step, "<"):
		line, err := input.ReadString('\n')
		if err == nil && line != step[1:]+"\n" {
			err = fmt.Errorf("unexpected frame %q", line)
		}
		return err
	default:
		_, err := io.WriteString(os.Stdout, step[1:]+"\n")
		return err
	}
}
