package framing

import (
	"bytes"
)

const MaxBytes = 64 * 1024

type Scanner struct {
	pending []byte
	stopped bool
	onFrame func([]byte)
	isFault func() bool
}

func New(onFrame func([]byte), isFault func() bool) Scanner {
	return Scanner{onFrame: onFrame, isFault: isFault}
}

func (s *Scanner) Feed(data []byte) {
	if s.stopped {
		return
	}
	for len(data) > 0 && !s.stopped {
		lf := bytes.IndexByte(data, '\n')
		if lf < 0 {
			if len(s.pending)+len(data) > MaxBytes {
				s.onFrame(nil)
				s.stopped = true
				return
			}
			s.pending = append(s.pending, data...)
			return
		}
		frameLen := len(s.pending) + lf
		if frameLen == 0 || frameLen > MaxBytes {
			s.onFrame(nil)
			s.stopped = true
			return
		}
		frame := make([]byte, 0, frameLen)
		frame = append(frame, s.pending...)
		frame = append(frame, data[:lf]...)
		s.pending = s.pending[:0]
		s.onFrame(frame)
		if s.isFault() {
			s.stopped = true
			return
		}
		data = data[lf+1:]
	}
}

func (s *Scanner) Finish() {
	if s.stopped {
		return
	}
	if len(s.pending) > 0 {
		s.onFrame(nil)
		s.pending = nil
	}
	s.stopped = true
}
