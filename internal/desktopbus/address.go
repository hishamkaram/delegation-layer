package desktopbus

import (
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"

	"github.com/godbus/dbus/v5"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/envsnapshot"
)

var errAddress = errors.New("no usable desktop session bus address")

// Address accepts only one selected local bus, never bus autolaunch,
// transport fallback or environment mutation.
func Address(environment []string) (string, error) {
	raw := envsnapshot.Value(environment, "DBUS_SESSION_BUS_ADDRESS")
	if len(raw) > 4096 || !strings.HasPrefix(raw, "unix:") || strings.Contains(raw, ";") {
		return "", errAddress
	}
	values := make(map[string]string, 3)
	for field := range strings.SplitSeq(strings.TrimPrefix(raw, "unix:"), ",") {
		key, encoded, ok := strings.Cut(field, "=")
		if !ok || (key != "path" && key != "abstract" && key != "guid") {
			return "", errAddress
		}
		if _, duplicate := values[key]; duplicate {
			return "", errAddress
		}
		value, err := dbus.UnescapeBusAddressValue(encoded)
		if err != nil || value == "" || strings.ContainsAny(value, "\x00\r\n") {
			return "", errAddress
		}
		values[key] = value
	}
	return selectedSocket(values)
}

// UserAddress is Address, or the bus systemd gives each user when the
// environment names none. Delegate's queue drops the bus variable but keeps
// XDG_RUNTIME_DIR, so a task runner needs this.
func UserAddress(environment []string) (string, error) {
	if envsnapshot.Value(environment, "DBUS_SESSION_BUS_ADDRESS") != "" {
		return Address(environment)
	}
	runtime := envsnapshot.Value(environment, "XDG_RUNTIME_DIR")
	if runtime == "" || strings.ContainsAny(runtime, "\x00\r\n") {
		return "", errAddress
	}
	return selectedSocket(map[string]string{"path": filepath.Join(runtime, "bus")})
}

func selectedSocket(values map[string]string) (string, error) {
	if guid, supplied := values["guid"]; supplied {
		if _, err := hex.DecodeString(guid); err != nil || len(guid) != 32 {
			return "", errAddress
		}
	}
	path, file := values["path"]
	abstract, named := values["abstract"]
	if file == named {
		return "", errAddress
	}
	if file {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return "", errAddress
		}
		return path, nil
	}
	if len(abstract) > 107 {
		return "", errAddress
	}
	return "@" + abstract, nil
}
