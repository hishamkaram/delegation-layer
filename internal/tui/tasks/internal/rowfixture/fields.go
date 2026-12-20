package rowfixture

import (
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func Fields(entry ui.Entry) map[string]string {
	fields := map[string]string{}
	for _, group := range entry.Details {
		for _, field := range group.Fields {
			fields[group.Title+"/"+field.Label] = field.Value
		}
	}
	return fields
}

func Faults(entry ui.Entry) []string {
	var faults []string
	for _, group := range entry.Details {
		for _, field := range group.Fields {
			if field.Label == "Fault" {
				faults = append(faults, field.Value)
			}
		}
	}
	return faults
}
