package app

import "slices"

// compiledNativeFeatures is the single executable feature projection. These
// capabilities never become persisted root-format requirements.
func compiledNativeFeatures() []string {
	features := []string{"task-observe-v1", "task-read-v1", "task-history-v1", "task-events-v1", "task-log-range-v1", "native-catalog-read-v1"}
	return append(features, nativeAccessExecutableFeatures()...)
}

func projectNativeReadFeatures(response *Response) {
	if response.Connector == nil {
		return
	}
	projection := *response.Connector
	projection.Features = slices.Clone(projection.Features)
	for _, feature := range compiledNativeFeatures() {
		if !slices.Contains(projection.Features, feature) {
			projection.Features = append(projection.Features, feature)
		}
	}
	response.Connector = &projection
}
