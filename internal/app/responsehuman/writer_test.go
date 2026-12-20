package responsehuman_test

import (
	"errors"
	"testing"

	outputfixture "github.com/hishamkaram/delegation-layer/internal/app/output/testsupport"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
)

func TestWriteHumanResponsePropagatesWriterFailure(t *testing.T) {
	errWrite := errors.New("human output failed")
	if err := responsehuman.Write(outputfixture.ErrorWriter{Err: errWrite}, controlresponse.New("status")); !errors.Is(err, errWrite) {
		t.Fatalf("human writer error=%v", err)
	}
}
