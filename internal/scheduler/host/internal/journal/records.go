// Package journal owns immutable scheduler generations and the durable facts needed to stop one.
package journal

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

// These immutable records contain identifiers only. H is the sole writer;
// latest generation is derived from canonical numbered epoch records.
type controllerKind string

const (
	Managed    controllerKind = ""
	Foreground controllerKind = "foreground"
)

// BuildID is retained only as historical data. Fresh installed hosts omit it;
// native peer/process identity and the protocol authenticate live controls.
type Epoch struct {
	Protocol int               `json:"protocol"`
	RootID   string            `json:"root_id"`
	Sequence uint64            `json:"sequence"`
	Epoch    string            `json:"epoch"`
	BuildID  string            `json:"build_id,omitempty"`
	Host     protocol.Identity `json:"host"`
	UID      int               `json:"uid"`
	Endpoint string            `json:"endpoint"`
	Kind     controllerKind    `json:"kind,omitempty"`
}

type Attempt struct {
	RootID  string            `json:"root_id"`
	Epoch   string            `json:"epoch"`
	Attempt uint64            `json:"attempt"`
	Child   protocol.Identity `json:"child"`
}

type Stop struct {
	RootID         string            `json:"root_id"`
	Epoch          string            `json:"epoch"`
	Host           protocol.Identity `json:"host"`
	Attempt        uint64            `json:"attempt,omitempty"`
	Child          protocol.Identity `json:"child,omitempty"`
	ChildUncertain bool              `json:"child_uncertain,omitempty"`
}

// Only the H owner can publish this after joining its child and witnessing E
// free. It binds the immutable stop candidate, including uncertain child Start.
type Closed struct {
	Stop Stop `json:"stop"`
}

type ForegroundDone struct {
	RootID string            `json:"root_id"`
	Epoch  string            `json:"epoch"`
	Host   protocol.Identity `json:"host"`
}

func EpochName(sequence uint64) string { return fmt.Sprintf("host-%020d.json", sequence) }

func StopName(sequence uint64) string { return fmt.Sprintf("stop-%020d.json", sequence) }

func ClosedName(sequence uint64) string { return fmt.Sprintf("closed-%020d.json", sequence) }

func ForegroundDoneName(sequence uint64) string { return fmt.Sprintf("finished-%020d.json", sequence) }

func AttemptIntentName(sequence, attempt uint64) string {
	return fmt.Sprintf("attempt-%020d-%020d.json", sequence, attempt)
}

func AttemptName(sequence, attempt uint64) string {
	return fmt.Sprintf("child-%020d-%020d.json", sequence, attempt)
}

func latestSequence(names []string) (uint64, error) {
	var latest uint64
	for _, name := range names {
		if !strings.HasPrefix(name, "host-") {
			continue
		}
		sequence, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(name, "host-"), ".json"), 10, 64)
		if err != nil || sequence == 0 || name != EpochName(sequence) {
			return 0, fmt.Errorf("%w: invalid host epoch record name", task.ErrEvidenceFault)
		}
		latest = max(latest, sequence)
	}
	return latest, nil
}

func (r Epoch) Validate(rootID string) error {
	if r.RootID != rootID || r.Sequence == 0 || r.Protocol <= 0 || r.UID != os.Geteuid() {
		return protocol.ErrIdentity
	}
	if err := r.Kind.validateEndpoint(r.Endpoint); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(r.Epoch); err != nil {
		return fmt.Errorf("%w: %w", protocol.ErrIdentity, err)
	}
	if r.Host.PID <= 0 || r.Host.StartToken == "" {
		return protocol.ErrIdentity
	}
	return nil
}

func (kind controllerKind) validateEndpoint(endpoint string) error {
	switch kind {
	case Managed:
		if endpoint == "" || !filepath.IsAbs(endpoint) || filepath.Base(endpoint) != "s" {
			return protocol.ErrIdentity
		}
	case Foreground:
		if endpoint != "" {
			return protocol.ErrIdentity
		}
	default:
		return protocol.ErrIdentity
	}
	return nil
}
