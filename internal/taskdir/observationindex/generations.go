// Package observationindex owns the remote cache generation names and retention bound.
package observationindex

import (
	"slices"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/cachepath"
)

const (
	Family   = "observation"
	Retained = 2
)

func Name(sequence uint64) (string, error) { return cachepath.Name(Family, sequence) }

// Sequence recognizes a generation name. Readers choose whether invalid
// records are ignored or cause a refusal, and must check for sequence zero.
func Sequence(name string) (uint64, bool) {
	suffix, ok := strings.CutPrefix(name, Family+"-")
	if !ok {
		return 0, false
	}
	suffix, ok = strings.CutSuffix(suffix, ".json")
	if !ok || len(suffix) != 20 {
		return 0, false
	}
	value, err := strconv.ParseUint(suffix, 10, 64)
	return value, err == nil
}

func Retain(names []string, name string) ([]string, error) {
	if !strings.HasPrefix(name, Family+"-") {
		return names, nil
	}
	sequence, ok := Sequence(name)
	if !ok || sequence == 0 {
		return nil, task.ErrEvidenceFault
	}
	names = append(names, name)
	slices.Sort(names)
	return names[max(0, len(names)-Retained):], nil
}

func NewestFirst(names []string) []string { slices.Reverse(names); return names }
