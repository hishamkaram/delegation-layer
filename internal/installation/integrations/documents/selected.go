// Package documents reads non-executable skill data from the selected release.
// The coordinator may be an older binary resuming an interrupted activation.
package documents

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/execution/isolated"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/release"
	"github.com/hishamkaram/delegation-layer/internal/installation/selector"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
	"github.com/hishamkaram/delegation-layer/skills"
)

type Files map[string][]byte

type Bundle struct {
	Version string           `json:"version"`
	Items   map[string]Files `json:"items"`
}

// Write is deliberately read-only. It gives a direct caller no authority
// to update a skill or bypass the coordinator's installation lease.
func Write(output io.Writer, version string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if _, err = selected(self, version); err != nil {
		return err
	}
	bundle, err := Embedded(version)
	if err != nil {
		return err
	}
	data, err := controlrecord.MarshalCanonical(bundle)
	if err != nil {
		return err
	}
	if len(data) > controlrecord.MaxControlRecordSize {
		return controlrecord.ErrControlRecordTooBig
	}
	n, err := output.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

func Embedded(version string) (Bundle, error) {
	b := Bundle{Version: version, Items: map[string]Files{}}
	source := skills.Documents()
	err := fs.WalkDir(source, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		item, relative, ok := strings.Cut(path, "/")
		if !ok || !allowed(relative) {
			return os.ErrInvalid
		}
		data, err := fs.ReadFile(source, path)
		if err != nil {
			return err
		}
		if b.Items[item] == nil {
			b.Items[item] = Files{}
		}
		b.Items[item][relative] = data
		return nil
	})
	return b, err
}

func allowed(path string) bool {
	return fs.ValidPath(path) && (filepath.Ext(path) == ".md" || filepath.Ext(path) == ".json")
}

func selected(executable, version string) (string, error) {
	if !release.Stable(version) || !filepath.IsAbs(executable) || filepath.Base(executable) != "delegate" {
		return "", activation.ErrInvalid
	}
	path, err := verifiedexec.LocatePath(executable)
	if err != nil {
		return "", err
	}
	state, err := activation.Read()
	if err != nil {
		return "", err
	}
	if state.Change != nil {
		return "", activation.ErrConflict
	}
	for _, binding := range state.Bindings {
		link := filepath.Join(binding.Installation.Bin, "delegate")
		current, resolveErr := verifiedexec.LocatePath(link)
		if resolveErr != nil || current != path {
			continue
		}
		layout, inspectErr := selector.Inspect(binding.Installation)
		if inspectErr != nil {
			return "", inspectErr
		}
		if len(layout.Loose) != 0 || !strings.HasPrefix(filepath.Base(layout.Previous), version+"-") {
			return "", activation.ErrConflict
		}
		return path, nil
	}
	return "", activation.ErrConflict
}

// Load reads a finite, version-bound snapshot. Only the selected release and
// its own installed runner are invoked. No account settings are required.
func Load(ctx context.Context, executable, version string) (Bundle, error) {
	path, err := selected(executable, version)
	if err != nil {
		return Bundle{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Bundle{}, err
	}
	var output limited
	cmd := exec.Command(path, "upgrade", "--integration-documents", version)
	cmd.Dir = filepath.Dir(path)
	cmd.Env = []string{"HOME=" + home}
	cmd.Stdout = &output
	cmd.Stderr = io.Discard
	bounded, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err = isolated.Run(bounded, filepath.Join(cmd.Dir, "delegate-run"), cmd); err != nil {
		return Bundle{}, err
	}
	if _, err = selected(path, version); err != nil {
		return Bundle{}, err
	}
	return decode(output.data.Bytes(), version)
}

type limited struct{ data bytes.Buffer }

func (b *limited) Write(data []byte) (int, error) {
	if len(data)+b.data.Len() > controlrecord.MaxControlRecordSize {
		return 0, controlrecord.ErrControlRecordTooBig
	}
	return b.data.Write(data)
}

func decode(data []byte, version string) (Bundle, error) {
	var b Bundle
	if err := controlrecord.DecodeStrict(data, &b); err != nil {
		return Bundle{}, err
	}
	if b.Version != version || !release.Stable(version) {
		return Bundle{}, errors.New("selected skill version mismatch")
	}
	for key, item := range b.Items {
		if !fs.ValidPath(key) || strings.Contains(key, "/") || len(item["SKILL.md"]) == 0 {
			return Bundle{}, os.ErrInvalid
		}
		for name, data := range item {
			if !allowed(name) || len(data) == 0 {
				return Bundle{}, os.ErrInvalid
			}
		}
	}
	return b, nil
}
