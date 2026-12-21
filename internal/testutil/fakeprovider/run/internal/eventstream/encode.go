package eventstream

import (
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/run/internal/streamwrite"
)

func Session(w io.Writer, taskID, sessionID string) error {
	return writeJSONLine(w, struct {
		Type      string `json:"type"`
		TaskID    string `json:"task_id"`
		SessionID string `json:"session_id"`
	}{"session", taskID, sessionID}, true)
}

func Answer(w io.Writer, taskID, answer string) error {
	if answer == "" {
		return writeAnswerFrame(w, taskID, answer)
	}
	// A JSON string can expand a control byte to a six-byte escape. Keeping the
	// source chunk below 8 KiB leaves ample room under the 64 KiB frame limit.
	const maxAnswerChunkBytes = 8 * 1024
	for len(answer) > 0 {
		n := len(answer)
		if n > maxAnswerChunkBytes {
			n = maxAnswerChunkBytes
			for n > 0 && !utf8.ValidString(answer[:n]) {
				n--
			}
		}
		if n == 0 {
			return errors.New("provider answer contains an invalid UTF-8 boundary")
		}
		if err := writeAnswerFrame(w, taskID, answer[:n]); err != nil {
			return err
		}
		answer = answer[n:]
	}
	return nil
}

func writeAnswerFrame(w io.Writer, taskID, answer string) error {
	return writeJSONLine(w, struct {
		Type   string `json:"type"`
		TaskID string `json:"task_id"`
		Text   string `json:"text"`
	}{"answer_chunk", taskID, answer}, true)
}

func Result(w io.Writer, taskID, sessionID string, success, newline bool) error {
	return writeJSONLine(w, struct {
		Type      string `json:"type"`
		TaskID    string `json:"task_id"`
		SessionID string `json:"session_id"`
		Success   bool   `json:"success"`
	}{"result", taskID, sessionID, success}, newline)
}

func writeJSONLine(w io.Writer, value any, newline bool) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if newline {
		data = append(data, '\n')
	}
	return streamwrite.All(w, data)
}
