package environment

import (
	"slices"
	"strings"
)

func Merge(original []string, selected map[string]string) []string {
	result := make([]string, 0, len(original)+len(selected))
	for _, entry := range original {
		key, _, _ := strings.Cut(entry, "=")
		if _, replaced := selected[key]; !replaced {
			result = append(result, entry)
		}
	}
	keys := make([]string, 0, len(selected))
	for key := range selected {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		result = append(result, key+"="+selected[key])
	}
	return result
}
