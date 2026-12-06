package workspacefiles

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Device scope intentionally uses the account's normal OS namespace. The
// connector owns authorization; Native owns selectors and held observations.
func deviceRequestPath(request Request) (string, error) {
	if request.RelativePath != "" || request.RelativePathBase64 != "" || (request.Path == "") == (request.PathBase64 == "") {
		return "", failure(InvalidRequest, "device_selector", nil)
	}
	path := request.Path
	if request.PathBase64 != "" {
		if len(request.PathBase64) > base64.StdEncoding.EncodedLen(4096) {
			return "", failure(InvalidRequest, "device_selector", nil)
		}
		data, err := base64.StdEncoding.Strict().DecodeString(request.PathBase64)
		if err != nil {
			return "", failure(InvalidRequest, "device_selector", err)
		}
		if base64.StdEncoding.EncodeToString(data) != request.PathBase64 {
			return "", failure(InvalidRequest, "device_selector", nil)
		}
		path = string(data)
	} else if !utf8.ValidString(path) {
		return "", failure(InvalidRequest, "device_selector", nil)
	}
	if len(path) > 4096 || !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return "", failure(InvalidRequest, "device_selector", nil)
	}
	// Do not clean: link/.. is resolved by the OS, not lexically.
	return path, nil
}

func (s *selection) stat(path string) (os.FileInfo, error) {
	if s.device {
		return os.Stat(path)
	}
	return s.root.Stat(path)
}

func (s *selection) lstat(path string) (os.FileInfo, error) {
	if s.device {
		return os.Lstat(path)
	}
	return s.root.Lstat(path)
}

func (s *selection) openDirectory(path string) (*os.Root, error) {
	if s.device {
		return os.OpenRoot(path)
	}
	return s.root.OpenRoot(path)
}

func (s *selection) content(path string) (*os.File, error) {
	if s.device {
		return openDeviceContent(path)
	}
	return openContent(s.root, path)
}

func (s *selection) entry(path string, info os.FileInfo) (Entry, error) {
	entry, err := makeEntry(path, info)
	if err == nil && s.device {
		entry.Path, entry.PathBase64 = entry.RelativePath, entry.RelativePathBase64
		entry.RelativePath, entry.RelativePathBase64 = nil, ""
	}
	return entry, err
}
