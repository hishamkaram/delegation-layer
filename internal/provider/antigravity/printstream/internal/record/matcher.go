package record

import (
	"bytes"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

type exactStringMatcher struct {
	expected []byte
	offset   int
	equal    bool
}

func matchesExactString(value providerjson.Value, expected string) (bool, error) {
	matcher := exactStringMatcher{expected: []byte(expected), equal: true}
	if err := value.CopyString(&matcher); err != nil {
		return false, err
	}
	return matcher.equal && matcher.offset == len(matcher.expected), nil
}

func (m *exactStringMatcher) Write(data []byte) (int, error) {
	end := m.offset + len(data)
	if end > len(m.expected) || !bytes.Equal(data, m.expected[m.offset:end]) {
		m.equal = false
	}
	m.offset = end
	return len(data), nil
}
