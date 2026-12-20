// Package memberkey bounds decoded key storage and checks strict object identity.
package memberkey

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/providerjson/fieldfault"
	"github.com/hishamkaram/delegation-layer/internal/providerjson/internal/token"
)

const maxBytes = 4096

// Read consumes the entire key even when it cannot retain all of it.
// Selective readers ignore oversized opaque keys. Strict readers refuse them.
func Read(c *token.Cursor) (string, bool, error) {
	var key strings.Builder
	complete := true
	err := c.StringValue(func(chunk []byte) error {
		if !complete || len(chunk) > maxBytes-key.Len() {
			complete = false
			return nil
		}
		_, err := key.Write(chunk)
		return err
	})
	return key.String(), complete, err
}

// Distinct tracks the keys of a single object in a strict validation pass.
type Distinct struct{ keys []string }

func (s *Distinct) Read(c *token.Cursor) error {
	key, complete, err := Read(c)
	if err != nil {
		return err
	}
	if !complete {
		return &fieldfault.FieldError{Code: "object_key_too_large", Offset: c.Position() - int64(len(key)), Field: key}
	}
	for _, previous := range s.keys {
		if strings.EqualFold(previous, key) {
			return &fieldfault.FieldError{Code: "duplicate_control_field", Offset: c.Position(), Field: key}
		}
	}
	s.keys = append(s.keys, key)
	return nil
}
