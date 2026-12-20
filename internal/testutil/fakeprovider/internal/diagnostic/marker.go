package diagnostic

import (
	"bytes"
)

const Marker = "DELEGATE_FIXTURE_ERROR"

type Scanner struct {
	tail  []byte
	found bool
}

func (s *Scanner) Found() bool { return s.found }

func (s *Scanner) Feed(chunk []byte) {
	if s.found {
		return
	}
	combined := make([]byte, 0, len(s.tail)+len(chunk))
	combined = append(combined, s.tail...)
	combined = append(combined, chunk...)
	if bytes.Contains(combined, []byte(Marker)) {
		s.found = true
		return
	}
	keep := len(Marker) - 1
	if len(combined) > keep {
		combined = combined[len(combined)-keep:]
	}
	s.tail = append(s.tail[:0], combined...)
}
