package protocol

import (
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func CanonicalStartupTime(value string) (time.Time, error) {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || parsed.UTC().Format(time.RFC3339Nano) != value {
		return time.Time{}, prooferr.Classify(infraorigin.ErrIdentity, err)
	}
	return parsed, nil
}

func CleanAbsolutePath(path string) bool {
	return utf8.ValidString(path) && filepath.IsAbs(path) && filepath.Clean(path) == path && !strings.ContainsRune(path, 0)
}
