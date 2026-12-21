package retainedfault

type Error struct{ Cause error }

func (*Error) Error() string           { return "fixture retained preparation" }
func (e *Error) Unwrap() error         { return e.Cause }
func (*Error) RetainsResidentCleanup() {}
