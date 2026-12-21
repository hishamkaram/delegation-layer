package wire

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

// Reply codes are shared by the guardian and the worker control protocol.
const (
	CodeInvalidOrder = "invalid-order"
	CodeDeadline     = "deadline"
	CodeStarted      = "started-failed"
	CodeFinish       = "finish-failed"
	CodeTermination  = "termination-failed"
)

func ReceiveRequest(ctx context.Context, codec *Codec) (Message, error) {
	if ctx == nil {
		return Message{}, scopeerr.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return Message{}, err
	}
	deadline, bounded := ctx.Deadline()
	if !bounded {
		// Waiting for a frame is idle task lifetime. Once data begins arriving,
		// keep the frame read bounded independently of unlimited execution.
		if err := codec.conn.SetReadDeadline(time.Time{}); err != nil {
			return Message{}, err
		}
		if _, err := codec.reader.Peek(1); err != nil {
			return Message{}, err
		}
		deadline = time.Now().Add(ControlTimeout)
	}
	if err := codec.conn.SetReadDeadline(deadline); err != nil {
		return Message{}, err
	}
	var message Message
	readErr := readLifetimeFrame(codec, &message)
	clearErr := codec.conn.SetReadDeadline(time.Time{})
	if err := errors.Join(readErr, clearErr); err != nil {
		return Message{}, err
	}
	return message, validateLifetimeMessage(message)
}

func ReplyToRequest(ctx context.Context, codec *Codec, message Message, accepted bool, code string) error {
	if ctx == nil {
		return scopeerr.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, bounded := ctx.Deadline()
	if !bounded {
		return errors.New("task lifetime guardian: reply context has no deadline")
	}
	if err := codec.conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	reply := Reply{
		Version:  ProtocolVersion,
		Type:     message.Type,
		Sequence: message.Sequence,
		Accepted: accepted,
		Code:     code,
	}
	if accepted {
		reply.Code = ""
	}
	writeErr := writeLifetimeFrame(codec, reply)
	clearErr := codec.conn.SetWriteDeadline(time.Time{})
	return errors.Join(writeErr, clearErr)
}
