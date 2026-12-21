package testsupport

type ErrorWriter struct{ Err error }

func (w ErrorWriter) Write([]byte) (int, error) { return 0, w.Err }
