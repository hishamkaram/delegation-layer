package gitobject

import (
	"errors"
	"fmt"
)

// ErrUnsupportedObjectFormat reports an object format other than SHA-1 or
// SHA-256, the formats whose OID widths this package validates.
var ErrUnsupportedObjectFormat = errors.New("unsupported git object format")

func ValidateObjectFormat(format string) error {
	if format != "sha1" && format != "sha256" {
		return fmt.Errorf("%w: %q", ErrUnsupportedObjectFormat, format)
	}
	return nil
}

func ValidateOID(oid, objectFormat string) error {
	if err := ValidateObjectFormat(objectFormat); err != nil {
		return err
	}
	want := 40
	if objectFormat == "sha256" {
		want = 64
	}
	if len(oid) != want {
		return fmt.Errorf("invalid %s OID length %d", objectFormat, len(oid))
	}
	for _, character := range oid {
		if !isHexDigit(character) {
			return fmt.Errorf("invalid %s OID", objectFormat)
		}
	}
	return nil
}

func isHexDigit(character rune) bool {
	return (character >= '0' && character <= '9') || (character >= 'a' && character <= 'f') || (character >= 'A' && character <= 'F')
}

func ValidateReference(objectID, objectFormat, objectType string) error {
	if err := ValidateOID(objectID, objectFormat); err != nil {
		return err
	}
	if objectType != "commit" && objectType != "tree" {
		return fmt.Errorf("unsupported Git object type %q", objectType)
	}
	return nil
}
