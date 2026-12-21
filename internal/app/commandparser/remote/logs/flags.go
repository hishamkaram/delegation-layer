package logs

import (
	"errors"
	"flag"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
)

func Register(fs *flag.FlagSet, a *commandinput.Values) {
	fs.StringVar(&a.LogStream, "stream", "", "explicit remote stdout or stderr range")
	fs.StringVar(&a.LogCursor, "cursor", "", "remote log observation cursor")
	fs.Int64Var(&a.LogOffset, "offset", 0, "remote log byte offset")
	fs.Int64Var(&a.LogLimit, "limit", 64<<10, "remote log range limit")
}

type Presence struct{ optionsSet bool }

func (p *Presence) Note(a *commandinput.Values, name string) {
	if name == "offset" {
		a.LogOffsetSet = true
	}
	if name == "offset" || name == "stream" || name == "limit" || name == "cursor" {
		p.optionsSet = true
	}
}

func (p Presence) Validate(a commandinput.Values) error {
	if a.Command != "logs" {
		return nil
	}
	if !p.optionsSet {
		return nil
	}
	if !strings.HasPrefix(a.TaskID, "remote:") && a.Connector.ExpectedRoot == "" {
		return errors.New("log range options require remote:ID")
	}
	if a.LogStream != "stdout" && a.LogStream != "stderr" {
		return errors.New("log ranges require --stream stdout or stderr")
	}
	if a.LogOffset < 0 || a.LogLimit < 1 || a.LogLimit > 64<<10 {
		return errors.New("log range requires nonnegative offset and limit 1..65536")
	}
	return nil
}
