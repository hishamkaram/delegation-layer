package framefixture

import (
	"github.com/charmbracelet/x/ansi"
)

func PrefixAtDisplayColumn(line string, column int) (string, bool) {
	for i := range line {
		if ansi.StringWidth(line[:i]) == column {
			return line[i:], true
		}
	}
	return "", false
}
