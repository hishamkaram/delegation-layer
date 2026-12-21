//go:build linux || darwin

package leasewire

// A private test handshake lets the parent signal the exact independent driver
// only after it owns both descendants. It grants no cleanup or native authority.
type DriverRecord struct {
	Directory string   `json:"directory"`
	Owner     Identity `json:"owner"`
	CLI       Identity `json:"cli"`
}
