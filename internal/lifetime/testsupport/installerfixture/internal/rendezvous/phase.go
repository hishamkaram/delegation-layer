// Package rendezvous authenticates one installer phase over inherited pipes.
package rendezvous

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
)

// Confirm requires a fresh reply to this phase's challenge. Neither a stale
// reply nor a request queued for another step may authorize a signal.
func Confirm(proof io.Reader, gate io.Writer, phase string) error {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	if _, err := gate.Write(nonce[:]); err != nil {
		return err
	}
	var response [24]byte
	if _, err := io.ReadFull(proof, response[:]); err != nil {
		return fmt.Errorf("installer %s not ready: %w", phase, err)
	}
	if !bytes.Equal(nonce[:], response[:16]) || string(response[16:]) != fmt.Sprintf("%-8s", phase) {
		return errors.New("unexpected installer phase or stale challenge")
	}
	return nil
}

func Release(gate io.Writer) error {
	_, err := io.WriteString(gate, "+")
	return err
}

func Finished(proof io.Reader) error {
	var extra [1]byte
	n, err := proof.Read(extra[:])
	if n != 0 || !errors.Is(err, io.EOF) {
		return errors.Join(errors.New("installer handshake did not end cleanly"), err)
	}
	return nil
}
