package profile

import (
	"encoding/json"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// factsForCurrentRuntime projects saved admission facts onto the current
// candidate's installed executable in memory. The saved proof stays unchanged.
// Its reported version described the executable observed at admission, so it
// is not presented as an observation of the current one.
func factsForCurrentRuntime(candidate providercandidate.ProfileCandidate, facts json.RawMessage) (json.RawMessage, error) {
	if candidate.Inspection == nil || candidate.Inspection.Runtime == nil || len(facts) == 0 {
		return facts, nil
	}
	decoded, err := providerfacts.DecodeInspectionFacts(facts)
	if err != nil || decoded.Runtime == nil {
		return nil, task.ErrEvidenceFault
	}
	runtime := *decoded.Runtime
	runtime.Executable = candidate.Inspection.Runtime.Executable
	runtime.SHA256 = candidate.Inspection.Runtime.ExecutableSHA256
	runtime.Version = ""
	return providerfacts.EncodeInspectionFacts(runtime, decoded.Native)
}
