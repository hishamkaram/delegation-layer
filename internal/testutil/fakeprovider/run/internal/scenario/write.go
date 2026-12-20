package scenario

import (
	"fmt"
	"io"
	"strings"

	fixtureconfig "github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/config"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/internal/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/eventstream"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/rendezvous"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/streamwrite"
)

type Timing uint8

const (
	Expected Timing = iota
	Live
)

func writeLateSessionScenario(cfg fixtureconfig.ProviderConfig, stdout io.Writer, timing Timing) error {
	answer := cfg.Answer
	if answer == "" {
		answer = "late session answer"
	}
	if err := eventstream.Answer(stdout, cfg.TaskID, answer); err != nil {
		return err
	}
	if timing == Live {
		if err := rendezvous.Hold(cfg); err != nil {
			return err
		}
	}
	if err := eventstream.Session(stdout, cfg.TaskID, cfg.SessionID); err != nil {
		return err
	}
	return eventstream.Result(stdout, cfg.TaskID, cfg.SessionID, true, true)
}

func writeChildScenario(cfg fixtureconfig.ProviderConfig, stdout io.Writer, timing Timing) error {
	if err := eventstream.Session(stdout, cfg.TaskID, cfg.SessionID); err != nil {
		return err
	}
	if timing == Live {
		if err := rendezvous.Hold(cfg); err != nil {
			return err
		}
	}
	answer := cfg.Answer
	if answer == "" {
		answer = "child fixture answer"
	}
	if err := eventstream.Answer(stdout, cfg.TaskID, answer); err != nil {
		return err
	}
	return eventstream.Result(stdout, cfg.TaskID, cfg.SessionID, true, true)
}

func Write(cfg fixtureconfig.ProviderConfig, brief []byte, stdout, stderr io.Writer, timing Timing) error {
	switch cfg.Scenario {
	case "success", "hold", "nonzero", "diagnostic":
		if err := writeStandardScenario(cfg, brief, stdout, stderr); err != nil {
			return err
		}
		if cfg.Scenario == "hold" && timing == Live {
			return rendezvous.Hold(cfg)
		}
		return nil
	case "large":
		return writeLarge(cfg, stdout, stderr)
	case "empty":
		return writeEmptyScenario(cfg, stdout)
	case "malformed":
		return writeMalformedScenario(cfg, stdout)
	case "truncated":
		return writeTruncatedScenario(cfg, stdout)
	case "late_session":
		return writeLateSessionScenario(cfg, stdout, timing)
	case "parent_exit":
		return nil
	case "child":
		return writeChildScenario(cfg, stdout, timing)
	default:
		return fmt.Errorf("unsupported provider scenario %q", cfg.Scenario)
	}
}

func writeStandardScenario(cfg fixtureconfig.ProviderConfig, brief []byte, stdout, stderr io.Writer) error {
	answer := cfg.Answer
	if answer == "" {
		answer = string(brief)
		if answer == "" {
			answer = "fixture answer"
		}
	}
	if err := eventstream.Session(stdout, cfg.TaskID, cfg.SessionID); err != nil {
		return err
	}
	if err := eventstream.Answer(stdout, cfg.TaskID, answer); err != nil {
		return err
	}
	if err := eventstream.Result(stdout, cfg.TaskID, cfg.SessionID, true, true); err != nil {
		return err
	}
	if cfg.Scenario == "diagnostic" {
		return streamwrite.All(stderr, []byte(diagnostic.Marker))
	}
	return nil
}

func writeEmptyScenario(cfg fixtureconfig.ProviderConfig, stdout io.Writer) error {
	if err := eventstream.Session(stdout, cfg.TaskID, cfg.SessionID); err != nil {
		return err
	}
	if err := eventstream.Answer(stdout, cfg.TaskID, " \t\n"); err != nil {
		return err
	}
	return eventstream.Result(stdout, cfg.TaskID, cfg.SessionID, true, true)
}

func writeMalformedScenario(cfg fixtureconfig.ProviderConfig, stdout io.Writer) error {
	if err := eventstream.Session(stdout, cfg.TaskID, cfg.SessionID); err != nil {
		return err
	}
	return streamwrite.All(stdout, []byte(`{"type":"unknown","task_id":"`+cfg.TaskID+`"}`+"\n"))
}

func writeTruncatedScenario(cfg fixtureconfig.ProviderConfig, stdout io.Writer) error {
	if err := eventstream.Session(stdout, cfg.TaskID, cfg.SessionID); err != nil {
		return err
	}
	if err := eventstream.Answer(stdout, cfg.TaskID, "truncated"); err != nil {
		return err
	}
	return eventstream.Result(stdout, cfg.TaskID, cfg.SessionID, true, false)
}

func writeLarge(cfg fixtureconfig.ProviderConfig, stdout, stderr io.Writer) error {
	stdoutBytes, stderrBytes := cfg.StdoutBytes, cfg.StderrBytes
	if stdoutBytes == 0 {
		stdoutBytes = 2 << 20
	}
	if stderrBytes == 0 {
		stderrBytes = 2 << 20
	}
	if err := eventstream.Session(stdout, cfg.TaskID, cfg.SessionID); err != nil {
		return err
	}
	const chunkBytes = 32 * 1024
	chunk := strings.Repeat("S", chunkBytes)
	for remaining := stdoutBytes; remaining > 0; {
		n := int64(len(chunk))
		if n > remaining {
			n = remaining
		}
		if err := eventstream.Answer(stdout, cfg.TaskID, chunk[:n]); err != nil {
			return err
		}
		remaining -= n
	}
	if err := eventstream.Result(stdout, cfg.TaskID, cfg.SessionID, true, true); err != nil {
		return err
	}
	return writeRepeated(stderr, 'E', stderrBytes)
}

func writeRepeated(w io.Writer, value byte, count int64) error {
	const blockSize = 32 * 1024
	block := strings.Repeat(string(value), blockSize)
	for count > 0 {
		n := int64(len(block))
		if n > count {
			n = count
		}
		if err := streamwrite.All(w, []byte(block[:n])); err != nil {
			return err
		}
		count -= n
	}
	return nil
}
