package integrations

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/installation/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/installation/integrations/documents"
	"github.com/hishamkaram/delegation-layer/internal/installation/integrations/internal/replacement"
	"github.com/hishamkaram/delegation-layer/internal/installation/release"
	"github.com/hishamkaram/delegation-layer/skills"
)

const callback = "scripts/delegate-routing-context.sh"

type stamp struct {
	Mode    uint32 `json:"mode"`
	SHA256  string `json:"sha256,omitempty"`
	Device  string `json:"device,omitempty"`
	Inode   string `json:"inode,omitempty"`
	Changed string `json:"changed,omitempty"`
}

type registration struct {
	Schema  int              `json:"schema"`
	Scope   string           `json:"scope"`
	Source  string           `json:"source"`
	Target  string           `json:"target"`
	Version string           `json:"version"`
	Device  string           `json:"device"`
	Inode   string           `json:"inode"`
	Files   map[string]stamp `json:"files"`
}

func (r registration) valid(filename string) bool {
	if r.Schema != 1 || r.Scope != "global" || r.Source != "git+https://github.com/hishamkaram/delegation-layer.git" ||
		!release.Stable(r.Version) || !fs.ValidPath(r.Target) || filename != strings.ReplaceAll(r.Target, "/", "--")+".json" {
		return false
	}
	name := filepath.Base(r.Target)
	if name != "agent-integration" && name != "delegate-upgrade" {
		return false
	}
	if _, ok := r.Files[callback]; ok != (name == "agent-integration") {
		return false
	}
	return skills.GlobalPath(filepath.Dir(r.Target))
}

func plan(home string, record *registration, assets documents.Bundle) ([]replacement.File, error) {
	root := filepath.Join(home, record.Target)
	owner, err := directory(root)
	if err != nil {
		return nil, diagnostic.SkillTarget.Wrap(err)
	}
	if fmt.Sprint(owner.Dev) != record.Device || fmt.Sprint(owner.Ino) != record.Inode {
		return nil, diagnostic.SkillTarget.Wrap(os.ErrInvalid)
	}
	source := assets.Items[filepath.Base(root)]
	if len(source["SKILL.md"]) == 0 {
		return nil, diagnostic.SkillBundle.Wrap(os.ErrInvalid)
	}
	for name := range source {
		if _, exists := record.Files[name]; !exists {
			return nil, os.ErrInvalid
		}
	}
	return compare(root, record, source)
}

func compare(root string, record *registration, source documents.Files) ([]replacement.File, error) {
	var changes []replacement.File
	count := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		if entry.IsDir() {
			return checkDirectory(source, name, path, record.Files[callback].Inode != "")
		}
		expected, ok := record.Files[name]
		if !ok || !entry.Type().IsRegular() {
			return os.ErrInvalid
		}
		count++
		if name == callback {
			return diagnostic.SkillCallback.Wrap(checkCallback(path, expected))
		}
		next, checkErr := change(path, name, expected, source)
		if checkErr != nil {
			return checkErr
		}
		if next != nil {
			expected.SHA256 = digest(next.Data)
			record.Files[name] = expected
			changes = append(changes, *next)
		}
		return nil
	})
	if err != nil || count != len(record.Files) {
		return nil, errors.Join(os.ErrInvalid, err)
	}
	return changes, nil
}

func checkDirectory(source documents.Files, name, path string, hasCallback bool) error {
	allowed := name == "." || (name == "scripts" && hasCallback)
	for file := range source {
		if strings.HasPrefix(file, name+"/") {
			allowed = true
			break
		}
	}
	if !allowed {
		return os.ErrInvalid
	}
	_, err := directory(path)
	return err
}

func checkCallback(path string, expected stamp) error {
	var info unix.Stat_t
	if err := unix.Lstat(path, &info); err != nil {
		return err
	}
	if info.Mode&unix.S_IFMT != unix.S_IFREG || info.Nlink != 1 || int(info.Uid) != os.Geteuid() ||
		expected.Mode != uint32(info.Mode&0o7777) || fmt.Sprint(info.Dev) != expected.Device ||
		fmt.Sprint(info.Ino) != expected.Inode || fmt.Sprint(info.Ctim.Nano()) != expected.Changed {
		return os.ErrInvalid
	}
	return nil
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func change(path, name string, expected stamp, source documents.Files) (*replacement.File, error) {
	data := source[name]
	if len(data) == 0 {
		return nil, os.ErrInvalid
	}
	existing, err := document(path)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return nil, diagnostic.SkillMode.Wrap(err)
		}
		return nil, diagnostic.SkillTarget.Wrap(err)
	}
	if uint32(existing.Before.Mode&0o7777) != expected.Mode {
		return nil, diagnostic.SkillMode.Wrap(os.ErrInvalid)
	}
	if digest(existing.Data) != expected.SHA256 {
		return nil, diagnostic.SkillChanged.Wrap(os.ErrInvalid)
	}
	if digest(data) == expected.SHA256 {
		return nil, nil
	}
	// An interpreted callback consumes the routing rule. Do not change
	// either input to a previously trusted hook during a documentation refresh.
	if name == "references/routing-rule.json" {
		return nil, diagnostic.SkillRouting.Wrap(os.ErrPermission)
	}
	existing.Data = data
	return &existing, nil
}

func document(path string) (file replacement.File, resultErr error) {
	file.Path = path
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return file, err
	}
	defer func() { resultErr = errors.Join(resultErr, f.Close()) }()
	if err = unix.Fstat(int(f.Fd()), &file.Before); err != nil {
		return file, err
	}
	if err = replacement.CheckPermissions(f); err != nil {
		return file, err
	}
	info := file.Before
	if info.Mode&unix.S_IFMT != unix.S_IFREG || info.Mode&0o7133 != 0 || info.Mode&0o200 == 0 ||
		int(info.Uid) != os.Geteuid() || info.Nlink != 1 || info.Size > controlrecord.MaxControlRecordSize {
		return file, os.ErrPermission
	}
	file.Data, err = io.ReadAll(io.LimitReader(f, info.Size+1))
	if err != nil || int64(len(file.Data)) != info.Size {
		return file, errors.Join(os.ErrInvalid, err)
	}
	return file, nil
}
