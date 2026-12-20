package host

import (
	"bufio"
	"context"
	"errors"
	"os"
	"sync"

	hostwire "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
)

type childEvent struct {
	frame hostwire.Child
	err   error
}

// channel owns pollable pipe ends and one joined reader. Only its owner writes;
// events transfer immutable data and never mutate host policy or durable state.
type channel struct {
	reader    *os.File
	writer    *os.File
	events    chan childEvent
	done      chan struct{}
	stop      chan struct{}
	once      sync.Once
	closeErr  error
	writeOnce sync.Once
	writeErr  error
}

func newChannel(reader, writer *os.File) *channel {
	c := &channel{reader: reader, writer: writer, events: make(chan childEvent, 4), done: make(chan struct{}), stop: make(chan struct{})}
	go c.read()
	return c
}

func (c *channel) read() {
	defer close(c.done)
	input := bufio.NewReader(c.reader)
	for {
		var frame hostwire.Child
		err := hostwire.Read(input, &frame)
		select {
		case c.events <- childEvent{frame: frame, err: err}:
		case <-c.stop:
			return
		}
		if err != nil {
			return
		}
	}
}

func (c *channel) next(ctx context.Context) (hostwire.Child, error) {
	select {
	case event := <-c.events:
		return event.frame, event.err
	case <-ctx.Done():
		return hostwire.Child{}, ctx.Err()
	}
}

func (c *channel) close() error {
	c.once.Do(func() {
		close(c.stop)
		c.closeErr = errors.Join(c.reader.Close(), c.stopSending())
		<-c.done
	})
	return c.closeErr
}

func (c *channel) stopSending() error {
	c.writeOnce.Do(func() { c.writeErr = c.writer.Close() })
	return c.writeErr
}
