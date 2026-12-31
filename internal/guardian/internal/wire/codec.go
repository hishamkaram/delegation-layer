package wire

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
)

const ProtocolVersion = 1

const ControlTimeout = 10 * time.Second

const (
	Hello   = "hello"
	Begin   = "begin"
	Started = "started"
	Failed  = "failed"
	Finish  = "finish"
	Stop    = "stop"
	Close   = "close"
)

type Message struct {
	Cause    string `json:"cause,omitempty"`
	Version  int    `json:"version"`
	Type     string `json:"type"`
	TaskID   string `json:"task_id"`
	Sequence uint64 `json:"sequence,omitempty"`
	PID      int    `json:"pid,omitempty"`
}

type Reply struct {
	Version  int    `json:"version"`
	Type     string `json:"type"`
	Sequence uint64 `json:"sequence,omitempty"`
	Accepted bool   `json:"accepted"`
	Code     string `json:"code,omitempty"`
}

type Codec struct {
	conn   net.Conn
	reader *bufio.Reader
	mu     sync.Mutex
	closed bool
}

func New(conn io.ReadWriteCloser) (*Codec, error) {
	if conn == nil {
		return nil, task.ErrEvidenceFault
	}
	network, ok := conn.(net.Conn)
	if !ok {
		return nil, task.ErrEvidenceFault
	}
	return &Codec{conn: network, reader: bufio.NewReaderSize(network, int(controlrecord.MaxControlRecordSize)+1)}, nil
}

func (c *Codec) CallContext(ctx context.Context, message Message) error {
	if c == nil {
		return task.ErrEvidenceFault
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return osClosedError()
	}
	if err := validateLifetimeMessage(message); err != nil {
		return err
	}
	clear, err := c.setDeadline(ctx)
	if err != nil {
		return err
	}
	defer clear()
	if err = writeLifetimeFrame(c, message); err != nil {
		return err
	}
	var reply Reply
	if err = readLifetimeFrame(c, &reply); err != nil {
		return err
	}
	if err := validateLifetimeReply(reply, message); err != nil {
		return err
	}
	if !reply.Accepted {
		return errors.New("task lifetime request refused: " + reply.Code)
	}
	return nil
}

func (c *Codec) Receive() (Message, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ControlTimeout)
	defer cancel()
	return c.receiveContext(ctx)
}

func (c *Codec) receiveContext(ctx context.Context) (Message, error) {
	if c == nil {
		return Message{}, task.ErrEvidenceFault
	}
	clear, err := c.setDeadline(ctx)
	if err != nil {
		return Message{}, err
	}
	defer clear()
	var message Message
	if err = readLifetimeFrame(c, &message); err != nil {
		return Message{}, err
	}
	return message, validateLifetimeMessage(message)
}

func (c *Codec) Reply(message Message, accepted bool, code string) error {
	ctx, cancel := context.WithTimeout(context.Background(), ControlTimeout)
	defer cancel()
	return c.replyContext(ctx, message, accepted, code)
}

func (c *Codec) replyContext(ctx context.Context, message Message, accepted bool, code string) error {
	if c == nil {
		return task.ErrEvidenceFault
	}
	clear, err := c.setDeadline(ctx)
	if err != nil {
		return err
	}
	defer clear()
	reply := Reply{Version: ProtocolVersion, Type: message.Type, Sequence: message.Sequence, Accepted: accepted, Code: code}
	if accepted {
		reply.Code = ""
	}
	return writeLifetimeFrame(c, reply)
}

func (c *Codec) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	return c.conn.Close()
}

func (c *Codec) setDeadline(ctx context.Context) (func(), error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	deadline, bounded := ctx.Deadline()
	if !bounded {
		return nil, task.ErrEvidenceFault
	}
	if err := c.conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	return func() { clearLifetimeDeadline(c.conn) }, nil
}

func clearLifetimeDeadline(conn net.Conn) {
	if conn == nil {
		return
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return
	}
}

type lifetimeFrame interface {
	Message | Reply
}

func writeLifetimeFrame[T lifetimeFrame](c *Codec, value T) error {
	data, err := json.Marshal(value)
	if err != nil {
		return task.ErrEvidenceFault
	}
	if int64(len(data)+1) > controlrecord.MaxControlRecordSize {
		return task.ErrEvidenceFault
	}
	data = append(data, '\n')
	for len(data) > 0 {
		written, writeErr := c.conn.Write(data)
		if writeErr != nil {
			return writeErr
		}
		if written <= 0 || written > len(data) {
			return io.ErrShortWrite
		}
		data = data[written:]
	}
	return nil
}

func readLifetimeFrame[T lifetimeFrame](c *Codec, value *T) error {
	data, err := c.reader.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return task.ErrEvidenceFault
	}
	if err != nil {
		return err
	}
	if len(data) == 0 || int64(len(data)) > controlrecord.MaxControlRecordSize {
		return task.ErrEvidenceFault
	}
	return controlrecord.DecodeStrict(data[:len(data)-1], value)
}

// namedStopCause reports whether a stop message names cause. The execution
// budget is the cause of a message that names none.
func namedStopCause(cause string) bool {
	return cause == silencepolicy.StopCauseOutputSilence || cause == lifetimerecord.LifetimeTerminationRecovery
}

func validateLifetimeMessage(message Message) error {
	if message.Version != ProtocolVersion || recordid.ValidateTaskID(message.TaskID) != nil {
		return task.ErrEvidenceFault
	}
	if message.Cause != "" && (message.Type != Stop || !namedStopCause(message.Cause)) {
		return task.ErrEvidenceFault
	}
	switch message.Type {
	case Hello, Stop, Close:
		if message.Sequence != 0 || message.PID != 0 {
			return task.ErrEvidenceFault
		}
	case Begin, Failed, Finish:
		if message.Sequence == 0 || message.PID != 0 {
			return task.ErrEvidenceFault
		}
	case Started:
		if message.Sequence == 0 || message.PID <= 0 {
			return task.ErrEvidenceFault
		}
	default:
		return task.ErrEvidenceFault
	}
	return nil
}

func validateLifetimeReply(reply Reply, request Message) error {
	if reply.Version != ProtocolVersion || reply.Type != request.Type || reply.Sequence != request.Sequence {
		return task.ErrEvidenceFault
	}
	if reply.Accepted == (reply.Code != "") {
		return task.ErrEvidenceFault
	}
	return nil
}

func osClosedError() error {
	return errors.New("task lifetime control is closed")
}
