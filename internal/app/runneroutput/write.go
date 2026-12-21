package runneroutput

import (
	"fmt"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/lifetimediag"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
)

// Result carries only the facts needed for the runner's public diagnostics.
type Result struct {
	Response controlresponse.Envelope
	Code     int
	Err      error
}

func (result Result) Write(stdout, stderr io.Writer, json, lifetimeChild bool) int {
	if json {
		result.Response.SetError(result.Err)
		if err := responsejson.Write(stdout, result.Response); err != nil {
			return 1
		}
		return result.Code
	}
	if err := responsehuman.Write(stdout, result.Response); err != nil {
		return 1
	}
	if result.Err != nil {
		if _, err := fmt.Fprintf(stderr, "error: %v\n", result.Err); err != nil {
			return 1
		}
		// The guardian captures a lifetime worker's stderr in the supervisor
		// log; this line lets that log attribute the failure without error text.
		if lifetimeChild {
			if err := lifetimediag.Write(stderr, "worker", result.Err); err != nil {
				return 1
			}
		}
	}
	return result.Code
}
