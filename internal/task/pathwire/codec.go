package pathwire

import (
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

// EncodePathJSON preserves Unix pathname bytes with a single canonical wire
// spelling. Text stays unchanged for UTF-8 paths, including historical records.
func EncodePathJSON(path string) (text, encoded string, err error) {
	if len(path) > 4096 || strings.ContainsRune(path, 0) {
		return "", "", fmt.Errorf("%w: invalid path bytes", recordfault.ErrIdentityMismatch)
	}
	if utf8.ValidString(path) {
		return path, "", nil
	}
	return "", base64.StdEncoding.EncodeToString([]byte(path)), nil
}

// DecodePathJSON refuses ambiguous or noncanonical representations before the
// path's owner applies its absolute/canonical/existing-directory rules.
func DecodePathJSON(text, encoded string) (string, error) {
	if encoded == "" {
		if !utf8.ValidString(text) {
			return "", recordfault.ErrIdentityMismatch
		}
		_, _, err := EncodePathJSON(text)
		return text, err
	}
	if text != "" || len(encoded) > base64.StdEncoding.EncodedLen(4096) {
		return "", recordfault.ErrIdentityMismatch
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("%w: path base64", recordfault.ErrIdentityMismatch)
	}
	if base64.StdEncoding.EncodeToString(data) != encoded || utf8.Valid(data) {
		return "", recordfault.ErrIdentityMismatch
	}
	path := string(data)
	if _, _, err = EncodePathJSON(path); err != nil {
		return "", err
	}
	return path, nil
}
