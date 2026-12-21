package scopeid

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

const (
	groupPrefix  = "pg:"
	cgroupPrefix = "delegate-v1-"
)

func Group(rootID, ownerKind, taskID string) string {
	return groupPrefix + token(rootID, ownerKind, taskID)
}

func Cgroup(rootID, ownerKind, taskID string) string {
	return cgroupPrefix + token(rootID, ownerKind, taskID)
}

func token(rootID, ownerKind, taskID string) string {
	digest := sha256.Sum256([]byte(rootID + "\x00" + ownerKind + "\x00" + taskID))
	return hex.EncodeToString(digest[:16])
}

func ValidateGroup(identifier string) error {
	if len(identifier) != len(groupPrefix)+32 || !strings.HasPrefix(identifier, groupPrefix) || !validToken(identifier[len(groupPrefix):]) {
		return fmt.Errorf("%w: process-group identifier is malformed", scopeerr.ErrInvalidRef)
	}
	return nil
}

func ValidateCgroup(name string) error {
	if !strings.HasPrefix(name, cgroupPrefix) || len(name) != len(cgroupPrefix)+32 || filepath.Base(name) != name || !validToken(name[len(cgroupPrefix):]) {
		return fmt.Errorf("%w: cgroup plan name is invalid", scopeerr.ErrInvalidRef)
	}
	return nil
}

func validToken(value string) bool {
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}
