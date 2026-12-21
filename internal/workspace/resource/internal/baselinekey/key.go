package baselinekey

import (
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/sequencekey"
)

const Prefix = "turn-baseline-"

func Name(sequence uint64) string             { return sequencekey.Name(Prefix, sequence, ".json") }
func Parse(name string) (uint64, bool, error) { return sequencekey.Parse(name, Prefix, ".json") }
