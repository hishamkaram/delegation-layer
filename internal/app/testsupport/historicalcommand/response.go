package historicalcommand

import (
	"encoding/json"
	"slices"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	taskqueueview "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/queueview"
)

func Decode(t *testing.T, stdout, stderr []byte, code int) controlresponse.Envelope {
	t.Helper()
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout, &response); err != nil {
		t.Fatalf("decode app response exit=%d stdout=%q stderr=%q: %v", code, stdout, stderr, err)
	}
	return response
}

func Matches(response *taskqueueview.SupervisorObservation, wantID int64) bool {
	return response != nil && response.Matched && response.NumericTaskID != nil && *response.NumericTaskID == wantID
}

func Contains(arguments []string, sequence ...string) bool {
	for index := 0; index+len(sequence) <= len(arguments); index++ {
		if slices.Equal(arguments[index:index+len(sequence)], sequence) {
			return true
		}
	}
	return false
}
