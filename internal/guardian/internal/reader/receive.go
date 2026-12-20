package reader

import (
	"context"
	"errors"
	"sync"

	guardianwire "github.com/hishamkaram/delegation-layer/internal/guardian/internal/wire"
)

type Event struct {
	Message guardianwire.Message
	Err     error
}

func (r *Reader) Events() <-chan Event { return r.events }

type Reader struct {
	events chan Event
	done   chan struct{}
	stop   chan struct{}
	once   sync.Once
	mu     sync.Mutex
	err    error
}

func (reader *Reader) Stop(ctx context.Context, codec *guardianwire.Codec) error {
	reader.once.Do(func() {
		close(reader.stop)
	})
	closeErr := codec.Close()
	select {
	case <-reader.done:
		return closeErr
	case <-ctx.Done():
		return errors.Join(closeErr, ctx.Err())
	}
}

func Start(codec *guardianwire.Codec, receiveCtx context.Context) *Reader {
	reader := &Reader{
		events: make(chan Event, 1),
		done:   make(chan struct{}),
		stop:   make(chan struct{}),
	}
	go func() {
		defer close(reader.done)
		defer close(reader.events)
		contextDone := make(chan struct{})
		defer close(contextDone)
		go func() {
			select {
			case <-receiveCtx.Done():
				if err := codec.Close(); err != nil {
					reader.mu.Lock()
					reader.err = err
					reader.mu.Unlock()
				}
			case <-contextDone:
			}
		}()
		for {
			message, err := guardianwire.ReceiveRequest(receiveCtx, codec)
			reader.mu.Lock()
			closeErr := reader.err
			reader.mu.Unlock()
			if closeErr != nil {
				err = errors.Join(err, closeErr)
			}
			select {
			case reader.events <- Event{Message: message, Err: err}:
			case <-reader.stop:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return reader
}
