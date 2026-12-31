package acp

import (
	"bytes"
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/guided"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/stdoutline"
	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

// acpAnswer observes ordered root answer text without retaining it. When a
// sink is attached, decoded text is streamed to it unchanged. A sink write
// failure is kept separately: it is an operational fault of the caller's
// writer, not a property of the native evidence.
type acpAnswer struct {
	sink     io.Writer
	seen     bool
	nonblank bool
	sinkErr  error
	// runs observes root message runs for the acp-v2 final-run selection and
	// decides which text reaches the sink. The live protocol and acp-v1
	// attach none, so every root text chunk is the answer.
	runs *acpMessageRuns
}

// message observes the boundary of one root agent_message_chunk, text or
// not, before its content is read.
func (a *acpAnswer) message(update providerjson.Value, at stdoutline.Location) {
	if a.runs != nil {
		a.runs.message(update, at)
	}
}

// steps returns the observer of a guided turn's steps, or nil when none is
// attached.
func (a *acpAnswer) steps() *guided.Turn {
	if a.runs == nil {
		return nil
	}
	return a.runs.turn
}

func (a *acpAnswer) add(text providerjson.Value) error {
	a.seen = true
	if err := text.CopyString(a); err != nil {
		if a.sinkErr != nil {
			return a.sinkErr
		}
		return fmt.Errorf("%w: answer text: %w", acpwire.ErrProtocol, err)
	}
	return nil
}

func (a *acpAnswer) Write(p []byte) (int, error) {
	if !a.nonblank && len(bytes.TrimSpace(p)) > 0 {
		a.nonblank = true
	}
	streams := a.sink != nil
	if a.runs != nil {
		a.runs.text(p)
		streams = streams && a.runs.streams()
	}
	if !streams {
		return len(p), nil
	}
	n, err := a.sink.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		a.sinkErr = err
	}
	return n, err
}
