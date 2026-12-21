package testsupport

import (
	"io"
)

const Definition = `{"schema_version":1,"id":"review","name":"Review","purpose":"Find regressions","roles":[{"id":"reviewer","name":"Reviewer","responsibility":"Check correctness"}],"members":[{"id":"primary","name":"Primary","role_ids":["reviewer"]}]}`

type BrokenWriter struct{}

func (BrokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
