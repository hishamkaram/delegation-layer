package layout

// The pool identity marker: data and pure decisions. The pool owns one immutable
// marker per root; its operations on the filesystem live in legacypool/identity_fs.go
// along with the read-only proof of its recorded identity.
//
// A marker is the canonical JSON {"version":1,"pool_id":"<64 lowercase hex>"}
// in a regular file named IdentityName, mode 0600. The id is a random
// nonce, never derived from the root path, the boot or the clock, and it never
// changes once published. The marker carries no timestamp, source or boot field.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

const (
	ImagesDir   = "images"
	ViewsDir    = "views"
	GateName    = ".gate"
	StagePrefix = ".custody-stage-"
	ViewPrefix  = "delegation-layer-verified-"
)

const (
	IdentityName        = ".identity"
	IdentityStagePrefix = ".identity-stage-"
	poolIdentityVersion = 1
	// MaxIdentityBytes bounds a read; the canonical record is under 100 bytes.
	MaxIdentityBytes = 256
	// IdentityMode is the exact mode of the marker and of its stage.
	IdentityMode = 0o600
	// IdentityStageNonceLen is the length of a stage name's lowercase-hex nonce.
	IdentityStageNonceLen = 32
)

var (
	ErrIdentityInvalid = errors.New("custody pool identity is not a 64-character lowercase hex id")
	ErrIdentityRecord  = errors.New("custody pool identity record is not the canonical record")
)

// poolIdentityRecord is the marker's content.
type poolIdentityRecord struct {
	Version int    `json:"version"`
	PoolID  string `json:"pool_id"`
}

func ValidateIdentity(id string) error {
	if err := taskdigest.ValidateSHA256(id); err != nil {
		return fmt.Errorf("%w: %w", ErrIdentityInvalid, err)
	}
	return nil
}

// encodePoolIdentity is the canonical marker bytes for id.
func encodePoolIdentity(id string) ([]byte, error) {
	if err := ValidateIdentity(id); err != nil {
		return nil, err
	}
	return json.Marshal(poolIdentityRecord{Version: poolIdentityVersion, PoolID: id})
}

// DecodeIdentity accepts only the exact canonical bytes of a marker and
// returns its id: unknown fields, other versions, a malformed id, whitespace,
// key reordering and trailing bytes are all refused.
func DecodeIdentity(raw []byte) (string, error) {
	var record poolIdentityRecord
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&record); err != nil {
		return "", fmt.Errorf("%w: %w", ErrIdentityRecord, err)
	}
	if record.Version != poolIdentityVersion {
		return "", fmt.Errorf("%w: version %d", ErrIdentityRecord, record.Version)
	}
	canonical, err := encodePoolIdentity(record.PoolID)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrIdentityRecord, err)
	}
	if !bytes.Equal(canonical, raw) {
		return "", fmt.Errorf("%w: not the canonical bytes", ErrIdentityRecord)
	}
	return record.PoolID, nil
}

// IsIdentityStageName reports whether name has exactly the grammar of a marker
// stage. Anything else in the root is never treated as an abandoned stage.
func IsIdentityStageName(name string) bool {
	nonce, found := strings.CutPrefix(name, IdentityStagePrefix)
	return found && isLowerHex(nonce, IdentityStageNonceLen)
}

func IsDigestName(name string) bool { return isLowerHex(name, 64) }

// isLowerHex reports whether text is exactly length lowercase hexadecimal digits.
func isLowerHex(text string, length int) bool {
	if len(text) != length {
		return false
	}
	for _, r := range text {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}
