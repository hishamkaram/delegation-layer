package capture

import (
	"errors"
	"io"
	"os"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type Stream struct {
	name    string
	observe *observedReader
	framer  *providerjson.Framer
	reader  *os.File
	writer  *os.File
	raw     io.WriteCloser
	done    chan error
}

func New(td *taskdir.TaskDir, name string) (*Stream, error) {
	raw, err := td.OpenRawWriter(name)
	if err != nil {
		return nil, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(err, raw.Close())
	}
	var observe *observedReader
	if name == "stdout" {
		file, openErr := td.OpenRawObserverReader()
		err = openErr
		if openErr == nil {
			observe = &observedReader{file: file}
		}
		if err != nil {
			return nil, errors.Join(err, r.Close(), w.Close(), raw.Close())
		}
	}
	return &Stream{name: name, observe: observe, reader: r, writer: w, raw: raw, done: make(chan error, 1)}, nil
}

func (c *Stream) Discard() error {
	return errors.Join(c.writer.Close(), c.reader.Close(), c.raw.Close(), c.CloseObserver())
}

type observedWriter struct {
	raw      io.Writer
	observer transport.IdentityObserver
}

func (w observedWriter) Write(p []byte) (int, error) {
	n, err := w.raw.Write(p)
	if n > 0 {
		w.observer.Observe(p[:n])
	}
	return n, err
}

// Run saves the stream until its end. It calls ended once, when the observer gets
// nothing more: after the last record, or with the error as soon as saving fails,
// because the observer sees only saved bytes.
func (c *Stream) Run(observer transport.IdentityObserver, activity func(), ended func(error), copyHook func(string, io.Writer, io.Reader) error, emit func(string)) {
	var dst io.Writer = c.raw
	if c.name == "stdout" && observer != nil {
		if records, ok := observer.(transport.RecordIdentityObserver); ok {
			c.framer = providerjson.NewFramer(func(start, end int64, _ uint64) error {
				return records.ObserveRecord(providerjson.Value{Reader: recordReader{ReaderAt: c.observe}, Start: start, End: end})
			})
			dst = recordWriter{raw: c.raw, framer: c.framer}
		} else {
			dst = observedWriter{raw: c.raw, observer: observer}
		}
	}
	reader := activityReader{Reader: c.reader, activity: activity}
	var err error
	if copyHook != nil {
		err = copyHook(c.name, dst, reader)
	} else {
		_, err = io.Copy(dst, reader)
	}
	if err == nil {
		emit(c.name + "-eof")
	} else {
		if ended != nil {
			ended(err)
			ended = nil
		}
		// Once capture is faulty no seal is possible, but we still own the pipe.
		// Drain it to natural EOF so a finite child can finish without backpressure
		// or a reader-close-induced broken pipe. Preserve the original failure.
		_, drainErr := io.Copy(io.Discard, reader)
		err = errors.Join(err, drainErr)
		if drainErr == nil {
			emit(c.name + "-drained-after-error")
		}
	}
	err = errors.Join(err, c.reader.Close(), c.raw.Close())
	emit(c.name + "-raw-closed")
	if c.framer != nil {
		// Semantic observation faults are decided again from the sealed stream.
		// Reader and recorder failures remain operational through Close/Complete.
		if observationErr := c.framer.Finish(); observationErr != nil {
			emit("stdout-observation-rejected")
		}
	}
	if ended != nil {
		ended(err)
	}
	c.done <- err
}

func (c *Stream) CloseObserver() error {
	if c.observe == nil {
		return nil
	}
	return c.observe.Close()
}

type recordWriter struct {
	raw    io.Writer
	framer *providerjson.Framer
}

func (w recordWriter) Write(p []byte) (int, error) {
	n, err := w.raw.Write(p)
	if n > 0 {
		w.framer.Feed(p[:n])
	}
	return n, err
}

// observedReader preserves operational read failures independently from a
// provider's semantic decision and expires when core observation completes.
type observedReader struct {
	mu    sync.Mutex
	file  *os.File
	fault error
}

func (r *observedReader) ReadAt(p []byte, offset int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n, err := r.file.ReadAt(p, offset)
	if err != nil {
		r.fault = errors.Join(r.fault, err)
	}
	return n, err
}

func (r *observedReader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return errors.Join(r.fault, r.file.Close())
}

// recordReader exposes reads only; adapters cannot close the core-owned file.
type recordReader struct{ io.ReaderAt }

// activityReader observes native bytes independently of writer/parser success.
type activityReader struct {
	io.Reader
	activity func()
}

func (r activityReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if n > 0 && r.activity != nil {
		r.activity()
	}
	return n, err
}

// Writer is the native pipe end the invocation lends to Start and closes
// after Start returns. Discard closes both ends before capture begins.
func (c *Stream) Writer() *os.File { return c.writer }

// Wait joins the sole capture worker. The observer stays readable until
// the invocation completes its protocol and calls CloseObserver.
func (c *Stream) Wait() error { return <-c.done }
