//go:build linux

package cgroupref

import (
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/cgroupfs"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/internal/scopeid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
)

const cgroupPlanPrefix = "cgroup2-plan:"

type Locator struct {
	parent string
	dev    uint64
	ino    uint64
	name   string
}

func EncodePlan(parent string, dev, ino uint64, name string) string {
	return encodePlan(Locator{parent: parent, dev: dev, ino: ino, name: name})
}

func (l Locator) Parent() string               { return l.parent }
func (l Locator) Name() string                 { return l.name }
func (l Locator) Path() string                 { return filepath.Join(l.parent, l.name) }
func (l Locator) Matches(dev, ino uint64) bool { return dev == l.dev && ino == l.ino }

func ValidateParent(mountPath string, locator Locator) error {
	if !cgroupfs.Within(mountPath, locator.parent) {
		return scopeerr.ErrInvalidRef
	}
	return nil
}

func encodePlan(locator Locator) string {
	parent := base64.RawURLEncoding.EncodeToString([]byte(locator.parent))
	return cgroupPlanPrefix + parent + ":" + strconv.FormatUint(locator.dev, 10) + ":" + strconv.FormatUint(locator.ino, 10) + ":" + locator.name
}

func DecodePlan(identifier string) (Locator, error) {
	parts := strings.Split(identifier, ":")
	if len(parts) != 5 || parts[0]+":" != cgroupPlanPrefix || parts[1] == "" {
		return Locator{}, fmt.Errorf("%w: cgroup plan is malformed", scopeerr.ErrInvalidRef)
	}
	parent, err := decodeCgroupPlanParent(parts[1])
	if err != nil {
		return Locator{}, err
	}
	dev, err := parseCgroupPlanIdentity("device", parts[2], false)
	if err != nil {
		return Locator{}, err
	}
	ino, err := parseCgroupPlanIdentity("inode", parts[3], true)
	if err != nil {
		return Locator{}, err
	}
	name := parts[4]
	if err = scopeid.ValidateCgroup(name); err != nil {
		return Locator{}, err
	}
	return Locator{parent: parent, dev: dev, ino: ino, name: name}, nil
}

func decodeCgroupPlanParent(encoded string) (string, error) {
	parentBytes, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("%w: cgroup plan parent is malformed", scopeerr.ErrInvalidRef)
	}
	parent := string(parentBytes)
	if parent == "" || !filepath.IsAbs(parent) || filepath.Clean(parent) != parent || strings.ContainsRune(parent, '\x00') {
		return "", fmt.Errorf("%w: cgroup plan parent is invalid", scopeerr.ErrInvalidRef)
	}
	return parent, nil
}

func parseCgroupPlanIdentity(name, value string, positive bool) (uint64, error) {
	identity, err := strconv.ParseUint(value, 10, 64)
	if err != nil || (positive && identity == 0) {
		return 0, fmt.Errorf("%w: cgroup plan %s is invalid", scopeerr.ErrInvalidRef, name)
	}
	return identity, nil
}

func Encode(path string, dev, ino uint64) string {
	encodedPath := base64.RawURLEncoding.EncodeToString([]byte(path))
	return "cgroup2:" + encodedPath + ":" + strconv.FormatUint(dev, 10) + ":" + strconv.FormatUint(ino, 10)
}

func Decode(identifier string) (string, uint64, uint64, error) {
	parts := strings.Split(identifier, ":")
	if len(parts) != 4 || parts[0] != "cgroup2" || parts[1] == "" {
		return "", 0, 0, fmt.Errorf("%w: cgroup identifier is malformed", scopeerr.ErrInvalidRef)
	}
	pathBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", 0, 0, fmt.Errorf("%w: cgroup path encoding is malformed", scopeerr.ErrInvalidRef)
	}
	path := string(pathBytes)
	if path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsRune(path, '\x00') {
		return "", 0, 0, fmt.Errorf("%w: cgroup path is malformed", scopeerr.ErrInvalidRef)
	}
	dev, err := strconv.ParseUint(parts[2], 10, 64)
	if err != nil {
		return "", 0, 0, fmt.Errorf("%w: cgroup device identity is malformed", scopeerr.ErrInvalidRef)
	}
	ino, err := strconv.ParseUint(parts[3], 10, 64)
	if err != nil || ino == 0 {
		return "", 0, 0, fmt.Errorf("%w: cgroup inode identity is malformed", scopeerr.ErrInvalidRef)
	}
	return path, dev, ino, nil
}
