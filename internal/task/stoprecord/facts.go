package stoprecord

// Stop facts carry only observed response values; taskdir derives the binding.
type (
	StopReplyFacts struct {
		NumericTaskID int64
		Action        string
		Acknowledged  bool
		Message       string
	}
	StopObservationFacts struct {
		NumericTaskID int64
		Terminated    bool
		State         string
	}
)
