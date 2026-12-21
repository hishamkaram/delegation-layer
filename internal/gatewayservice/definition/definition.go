// Package definition owns installed service definition bytes and PATH recovery.
package definition

import (
	"encoding/xml"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrConfiguration  = errors.New("invalid Gateway service configuration")
	ErrForeignService = errors.New("gateway service identity or settings differ")
)

type Platform string

const (
	Linux Platform = "linux"
	MacOS Platform = "darwin"
)

const MaxBytes = 128 * 1024

func ValidPath(value string) bool {
	if value == "" || len(value) > 16384 || !ValidText(value) {
		return false
	}
	for _, directory := range filepath.SplitList(value) {
		if !filepath.IsAbs(directory) {
			return false
		}
	}
	return true
}

func ValidText(value string) bool {
	return utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}

func InstalledPath(platform Platform, data []byte) (string, error) {
	if len(data) > MaxBytes {
		return "", ErrForeignService
	}
	if platform == Linux {
		return installedLinuxPath(data)
	}
	const prefix = "<key>EnvironmentVariables</key><dict><key>PATH</key>"
	_, value, found := strings.Cut(string(data), prefix)
	if !found {
		return "", ErrForeignService
	}
	value, _, found = strings.Cut(value, "</dict><key>AbandonProcessGroup</key>")
	if !found {
		return "", ErrForeignService
	}
	var path string
	if err := xml.Unmarshal([]byte(value), &path); err != nil {
		return "", ErrForeignService
	}
	return path, nil
}

func installedLinuxPath(data []byte) (string, error) {
	var result string
	found := false
	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(line, "Environment=") {
			continue
		}
		if found {
			return "", ErrForeignService
		}
		value, err := strconv.Unquote(strings.TrimPrefix(line, "Environment="))
		if err != nil || !strings.HasPrefix(value, "PATH=") {
			return "", ErrForeignService
		}
		found = true
		result = strings.ReplaceAll(strings.TrimPrefix(value, "PATH="), "%%", "%")
	}
	if !found {
		return "", ErrForeignService
	}
	return result, nil
}
