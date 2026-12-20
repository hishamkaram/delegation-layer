package content

import (
	"errors"
)

// ValidateSources preserves absent versus explicitly supplied content.
// The content owner validates the bytes; argv can only select the file path.
func ValidateSources(path string, content []byte, required bool) error {
	if path != "" && content != nil {
		return errors.New("choose a file path or inline content, not both")
	}
	if required && path == "" && content == nil {
		return errors.New("a content file or inline content is required")
	}
	return nil
}
