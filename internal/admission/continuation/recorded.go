package continuation

import "fmt"

// RecordedProviderUnknown is its reason code.
const RecordedProviderUnknown = "recorded_provider_unknown"

// RecordedProviderError says that this Delegate has no provider with the ID that
// the earlier task recorded. The caller chose nothing that could be corrected.
type RecordedProviderError struct {
	provider string
	cause    error
}

func (e *RecordedProviderError) Error() string {
	return fmt.Sprintf("The earlier task used the provider %s, which this Delegate does not have. Continue the task with the Delegate version that started it.", e.provider)
}

func (e *RecordedProviderError) Unwrap() error { return e.cause }
