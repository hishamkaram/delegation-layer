package evidencefixture

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
)

type Evidence struct {
	Stdout []byte
	Stderr []byte
}

func (e Evidence) Read(stream predicate.Stream, consume func(io.Reader) error) error {
	if consume == nil {
		return errors.New("nil evidence callback")
	}
	data := e.Stderr
	if stream == predicate.Stdout {
		data = e.Stdout
	}
	return consume(bytes.NewReader(data))
}

func Stream(sessionID, answer string, includeTerminal bool) []byte {
	message := fmt.Sprintf(`{"role":"assistant","content":[{"type":"text","text":%q}],"stopReason":"stop"}`, answer)
	lines := []string{
		pifixture.SessionLine(sessionID),
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		`{"type":"message_update","usage":{"input_tokens":3,"output_tokens":2},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"ignored"}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, message),
	}
	if includeTerminal {
		lines = append(
			lines,
			fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, message),
			fmt.Sprintf(`{"type":"agent_end","messages":[%s]}`, message),
		)
	}
	return []byte(strings.Join(lines, "\n"))
}
