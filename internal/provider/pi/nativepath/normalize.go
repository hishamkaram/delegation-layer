package nativepath

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
)

func expandHomePath(path, home string) string {
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "~\\") {
		return filepath.Join(home, path[2:])
	}
	return path
}

func Normalize(path, home string) (string, error) {
	path = expandHomePath(path, home)
	if !strings.HasPrefix(path, "file://") {
		return path, nil
	}
	parsed, err := url.Parse(path)
	if err != nil || parsed.Scheme != "file" || parsed.Path == "" {
		return "", fmt.Errorf("%w: invalid Pi file URL", picontract.ErrUnsupportedProfile)
	}
	host := parsed.Hostname()
	if parsed.Port() != "" {
		return "", fmt.Errorf("%w: Pi file URL must not include a port", picontract.ErrUnsupportedProfile)
	}
	if host != "" && !strings.EqualFold(host, "localhost") {
		if filepath.Separator != '\\' {
			return "", fmt.Errorf("%w: non-local Pi file URL is unsupported", picontract.ErrUnsupportedProfile)
		}
		if len(parsed.Host) == 2 && parsed.Host[1] == ':' {
			parsed.Path = parsed.Host + parsed.Path
		} else {
			parsed.Path = "//" + parsed.Host + parsed.Path
		}
	}
	path = parsed.Path
	if filepath.Separator == '\\' && len(path) >= 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path), nil
}
