package commandclose

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

// Merge applies close failure guidance and invalidates connector evidence only
// for commands that have already attached a connector response.
func Merge(response controlresponse.Envelope, code int, cause error, closeFn func() error) (result controlresponse.Envelope, exitCode int, resultErr error) {
	result, exitCode, resultErr = response, code, cause
	defer func() {
		if result.Connector != nil {
			connectorfailure.Scrub(&result, exitCode, resultErr)
		}
	}()
	closeErr := closeFn()
	return commandfailure.AfterClose(result, exitCode, resultErr, closeErr)
}
