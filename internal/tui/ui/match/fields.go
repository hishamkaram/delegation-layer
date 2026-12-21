package match

import (
	"strings"
)

func Fields(search string, fields ...string) bool {
	return search == "" || strings.Contains(strings.ToLower(strings.Join(fields, " ")), strings.ToLower(search))
}
