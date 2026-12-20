package launch

import (
	"bytes"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

// ContextChunkBytes is a format constant: changing boundaries changes manifest
// identities and requires a protocol bump. Native exec owns real feasibility.
const ContextChunkBytes = 512 * 1024

type Manifest struct {
	Protocol             int    `json:"protocol"`
	Root                 string `json:"root"`
	RootID               string `json:"root_id"`
	OS                   string `json:"os"`
	SupervisorExecutable string `json:"supervisor_executable"`
	ControlBytes         int64  `json:"control_bytes"`
	MaintenanceBytes     int64  `json:"maintenance_bytes"`
	Head                 string `json:"head"`
}

type Chunk struct {
	Protocol int    `json:"protocol"`
	Data     []byte `json:"data"`
	Next     string `json:"next"`
}

func environmentBytes(environment []string) (int64, error) {
	var size int64
	maximum := int64(int(^uint(0) >> 1))
	for _, entry := range environment {
		length := int64(len(entry))
		if length >= maximum-size {
			return 0, infraorigin.ErrIdentity
		}
		size += length + 1
	}
	return size, nil
}

// Check counts before summing or converting; no declared count allocates memory.
func (m Manifest) PayloadBytes() (int, error) {
	maximum := int64(int(^uint(0) >> 1))
	if m.ControlBytes < 0 || m.MaintenanceBytes < 0 || m.MaintenanceBytes > maximum || m.ControlBytes > maximum-m.MaintenanceBytes {
		return 0, infraorigin.ErrIdentity
	}
	return int(m.ControlBytes + m.MaintenanceBytes), nil
}

func ContextChunkCount(total int) int {
	if total == 0 {
		return 0
	}
	return 1 + (total-1)/ContextChunkBytes
}

func (m Manifest) Validate() error {
	if m.Protocol != infraprotocol.RecordProtocolVersion || (m.OS != "linux" && m.OS != "darwin") {
		return infraorigin.ErrIdentity
	}
	if !infraprotocol.CleanAbsolutePath(m.SupervisorExecutable) {
		return infraorigin.ErrIdentity
	}
	if _, err := infraorigin.NewOrigin(m.Root, m.RootID); err != nil {
		return err
	}
	total, err := m.PayloadBytes()
	if err != nil {
		return err
	}
	if total == 0 {
		if m.Head != "" {
			return infraorigin.ErrIdentity
		}
	} else if taskdigest.ValidateSHA256(m.Head) != nil {
		return infraorigin.ErrIdentity
	}

	return nil
}

func EncodeLaunchContext(record LaunchContext) (Manifest, []Chunk, error) {
	if err := record.Validate(); err != nil {
		return Manifest{}, nil, err
	}
	control, err := environmentBytes(record.ControlEnvironment)
	if err != nil {
		return Manifest{}, nil, err
	}
	maintenance, err := environmentBytes(record.MaintenanceEnvironment)
	if err != nil {
		return Manifest{}, nil, err
	}
	manifest := Manifest{Protocol: record.Protocol, Root: record.Root, RootID: record.RootID, OS: record.OS, SupervisorExecutable: record.SupervisorExecutable, ControlBytes: control, MaintenanceBytes: maintenance}
	total, err := manifest.PayloadBytes()
	if err != nil {
		return Manifest{}, nil, err
	}
	payload := make([]byte, 0, total)
	for _, role := range [][]string{record.ControlEnvironment, record.MaintenanceEnvironment} {
		for _, entry := range role {
			payload = append(payload, entry...)
			payload = append(payload, 0)
		}
	}
	// Build from the tail so each immutable digest includes its successor.
	// Return payload order; the writer publishes this slice in reverse.
	chunks := make([]Chunk, ContextChunkCount(total))
	next := ""
	for index := len(chunks) - 1; index >= 0; index-- {
		offset := index * ContextChunkBytes
		chunk := Chunk{Protocol: infraprotocol.RecordProtocolVersion, Data: payload[offset : offset+min(ContextChunkBytes, total-offset)], Next: next}
		digest, digestErr := infraprotocol.Digest(controlrecord.MarshalCanonical(chunk))
		if digestErr != nil {
			return Manifest{}, nil, digestErr
		}
		chunks[index] = chunk
		next = digest
	}
	manifest.Head = next
	return manifest, chunks, nil
}

func DecodeContextPayload(manifest Manifest, payload []byte) (LaunchContext, error) {
	if err := manifest.Validate(); err != nil {
		return LaunchContext{}, err
	}
	if int64(len(payload)) != manifest.ControlBytes+manifest.MaintenanceBytes {
		return LaunchContext{}, infraorigin.ErrIdentity
	}
	control, err := splitEnvironment(payload[:manifest.ControlBytes])
	if err != nil {
		return LaunchContext{}, err
	}
	maintenance, err := splitEnvironment(payload[manifest.ControlBytes:])
	if err != nil {
		return LaunchContext{}, err
	}
	record := LaunchContext{Protocol: manifest.Protocol, Root: manifest.Root, RootID: manifest.RootID, OS: manifest.OS, SupervisorExecutable: manifest.SupervisorExecutable, ControlEnvironment: control, MaintenanceEnvironment: maintenance}
	if err = record.Validate(); err != nil {
		return LaunchContext{}, err
	}
	return record, nil
}

func splitEnvironment(payload []byte) ([]string, error) {
	if len(payload) == 0 {
		return []string{}, nil
	}
	if payload[len(payload)-1] != 0 {
		return nil, infraorigin.ErrIdentity
	}
	entries := bytes.Split(payload[:len(payload)-1], []byte{0})
	result := make([]string, len(entries))
	for index, entry := range entries {
		result[index] = string(entry)
	}
	return result, nil
}
