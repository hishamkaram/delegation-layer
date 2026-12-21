package incarnation

import (
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

const (
	legacyDarwinPrefix = "darwin:"
	darwinV2Prefix     = "darwin-v2:"
)

// Matches compares an observed process token with a
// persisted token. Darwin v2 observations carry the stable uniqueid as well
// as the historical start timestamp; v2 matching uses the uniqueid so exec
// cannot invalidate the identity. Existing Darwin records carry only the
// timestamp, so they remain valid only when that checked timestamp matches.
// All other platforms retain exact token comparison.
func Matches(observed, persisted string) bool {
	if observed == persisted {
		if strings.HasPrefix(observed, darwinV2Prefix) {
			_, valid := DarwinV2(observed)
			return valid
		}
		if strings.HasPrefix(observed, legacyDarwinPrefix) {
			_, valid := parseDarwinIdentityToken(observed, legacyDarwinPrefix, 2)
			return valid
		}
		return true
	}
	if strings.HasPrefix(observed, darwinV2Prefix) && strings.HasPrefix(persisted, darwinV2Prefix) {
		observedParts, observedValid := DarwinV2(observed)
		persistedParts, persistedValid := DarwinV2(persisted)
		return observedValid && persistedValid && observedParts[2] == persistedParts[2]
	}
	if strings.HasPrefix(observed, legacyDarwinPrefix) && strings.HasPrefix(persisted, darwinV2Prefix) {
		observed, persisted = persisted, observed
	}
	observedParts, observedValid := DarwinV2(observed)
	persistedParts, persistedValid := parseDarwinIdentityToken(persisted, legacyDarwinPrefix, 2)
	if !observedValid || !persistedValid {
		return false
	}
	return observedParts[0] == persistedParts[0] && observedParts[1] == persistedParts[1]
}

func parseDarwinIdentityToken(token, prefix string, componentCount int) ([]string, bool) {
	if !strings.HasPrefix(token, prefix) {
		return nil, false
	}
	parts := strings.Split(strings.TrimPrefix(token, prefix), ":")
	if len(parts) != componentCount {
		return nil, false
	}
	for _, part := range parts {
		if !decimalIdentityComponent(part) {
			return nil, false
		}
	}
	return parts, true
}

func decimalIdentityComponent(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

// DarwinV2 returns the checked timestamp and unique identity components.
func DarwinV2(token string) ([]string, bool) {
	return parseDarwinIdentityToken(token, darwinV2Prefix, 3)
}

// Validate accepts historical opaque identities while checking known Darwin formats.
func Validate(pid int, token string) error {
	if pid <= 0 || token == "" || strings.ContainsRune(token, '\x00') {
		return scopeerr.ErrInvalidLaunchRef
	}
	for _, format := range []struct {
		prefix     string
		components int
	}{
		{legacyDarwinPrefix, 2}, {darwinV2Prefix, 3},
	} {
		if strings.HasPrefix(token, format.prefix) {
			if _, valid := parseDarwinIdentityToken(token, format.prefix, format.components); !valid {
				return scopeerr.ErrInvalidLaunchRef
			}
		}
	}
	return nil
}

func ValidateHost(token, host string) error {
	switch host {
	case "linux":
		value, found := strings.CutPrefix(token, "linux:")
		ticks, err := strconv.ParseUint(value, 10, 64)
		if found && err == nil && strconv.FormatUint(ticks, 10) == value {
			return nil
		}
	case "darwin":
		for _, format := range []struct {
			prefix string
			parts  int
		}{{legacyDarwinPrefix, 2}, {darwinV2Prefix, 3}} {
			if _, valid := parseDarwinIdentityToken(token, format.prefix, format.parts); valid {
				return nil
			}
		}
	}
	return scopeerr.ErrInvalidLaunchRef
}
