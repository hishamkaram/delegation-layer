package dispatchfailure

func PresentationError(command, record string, cause error) error {
	if command == "dispatch" || command == "continue" {
		if public := PublicError(Classify(cause, record), cause); public != nil {
			return public
		}
	}
	return cause
}
