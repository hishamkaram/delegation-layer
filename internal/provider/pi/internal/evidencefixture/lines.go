package evidencefixture

import (
	"strings"
)

func WithLines(stream []byte, lines ...string) []byte {
	return []byte(string(stream) + "\n" + strings.Join(lines, "\n"))
}
