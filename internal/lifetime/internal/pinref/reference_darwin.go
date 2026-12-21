//go:build darwin

package pinref

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/netip"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/incarnation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopeid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

const version = "darwin-pin-v1"

// Identity contains only the persisted pin coordinates and no live authority.
type Identity struct {
	PID                        int
	StartToken, Address, Token string
}

func Encode(identifier string, pin Identity) string {
	return strings.Join([]string{
		identifier,
		version,
		strconv.Itoa(pin.PID),
		base64.RawURLEncoding.EncodeToString([]byte(pin.StartToken)),
		base64.RawURLEncoding.EncodeToString([]byte(pin.Address)),
		pin.Token,
	}, "|")
}

func Decode(identifier string) (string, Identity, error) {
	parts, err := split(identifier)
	if err != nil {
		return "", Identity{}, err
	}
	pid, err := decodePID(parts[2])
	if err != nil {
		return "", Identity{}, err
	}
	startToken, err := decodeIdentity(parts[3])
	if err != nil {
		return "", Identity{}, err
	}
	address, err := decodeAddress(parts[4])
	if err != nil {
		return "", Identity{}, err
	}
	if err = ValidateToken(parts[5]); err != nil {
		return "", Identity{}, err
	}
	err = incarnation.Validate(pid, startToken)
	if err != nil {
		return "", Identity{}, err
	}
	return parts[0], Identity{PID: pid, StartToken: startToken, Address: address, Token: parts[5]}, nil
}

func split(identifier string) ([]string, error) {
	parts := strings.Split(identifier, "|")
	if len(parts) != 6 || parts[1] != version || scopeid.ValidateGroup(parts[0]) != nil {
		return nil, fmt.Errorf("%w: Darwin process-group pin reference is malformed", scopeerr.ErrInvalidRef)
	}
	return parts, nil
}

func decodePID(encoded string) (int, error) {
	pid, err := strconv.Atoi(encoded)
	if err != nil || pid <= 1 || strconv.Itoa(pid) != encoded {
		return 0, fmt.Errorf("%w: Darwin process-group pin PID is malformed", scopeerr.ErrInvalidRef)
	}
	return pid, nil
}

func decodeIdentity(encoded string) (string, error) {
	startToken, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(startToken) == 0 || strings.ContainsRune(string(startToken), '\x00') {
		return "", fmt.Errorf("%w: Darwin process-group pin identity is malformed", scopeerr.ErrInvalidRef)
	}
	return string(startToken), nil
}

func decodeAddress(encoded string) (string, error) {
	addressBytes, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("%w: Darwin process-group pin address is malformed", scopeerr.ErrInvalidRef)
	}
	address := string(addressBytes)
	endpoint, err := netip.ParseAddrPort(address)
	if err != nil || !endpoint.Addr().Is4() || !endpoint.Addr().IsLoopback() || endpoint.Port() == 0 || endpoint.String() != address {
		return "", fmt.Errorf("%w: Darwin process-group pin address is malformed", scopeerr.ErrInvalidRef)
	}
	return address, nil
}

func ValidateToken(token string) error {
	tokenBytes, err := hex.DecodeString(token)
	if err != nil || len(tokenBytes) != 32 || hex.EncodeToString(tokenBytes) != token {
		return fmt.Errorf("%w: Darwin process-group pin token is malformed", scopeerr.ErrInvalidRef)
	}
	return nil
}
