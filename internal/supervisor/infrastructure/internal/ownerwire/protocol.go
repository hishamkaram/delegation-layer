// Package ownerwire owns owner control framing and protocol selection.
package ownerwire

// Owner wire compatibility evolves separately from persisted record schemas.
const Protocol = 4

// Stop compatibility is independent of preparation and record schemas. These
// bounded subjects name an existing owner; they grant no executable selection.
const StopProtocol = 1

const UpgradeProtocol = 5

// Envelope identifies the protocol before strict decoding of the message.
// Keep the anonymous JSON target so malformed input retains its error shape.
type Envelope = struct {
	Protocol     int `json:"protocol"`
	StopProtocol int `json:"stop_protocol"`
}

func Compatible(e Envelope) bool {
	if e.StopProtocol != 0 {
		return e.StopProtocol == StopProtocol
	}
	return e.Protocol == Protocol || e.Protocol == UpgradeProtocol
}
