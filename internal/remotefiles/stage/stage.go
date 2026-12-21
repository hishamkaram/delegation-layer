package stage

import (
	"errors"
	"fmt"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/barrier"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/publication"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/opened"
)

// Stage owns bytes beneath a private caller-created root. The caller must hold
// its task/reference journal transaction across each method: the existing
// journal is the cross-process serialization authority. A manifest must be
// committed in that journal before opening the stage, and its commit receipt
// must be persisted only after Commit succeeds. No provider admission is done.
type Stage struct {
	root      *os.Root
	manifest  filemanifest.Manifest
	reopen    func(*os.Root, string) (*os.File, error)
	syncFile  func(*os.File) error
	publisher publication.Publisher
}

func OpenStage(root *os.Root, manifest filemanifest.Manifest) (*Stage, error) {
	if root == nil {
		return nil, errors.New("stage requires a rooted directory")
	}
	if err := filemanifest.ValidateManifest(manifest); err != nil {
		return nil, err
	}
	owned := filemanifest.Manifest{Entries: append([]filemanifest.Entry(nil), manifest.Entries...)}
	return &Stage{root: root, manifest: owned, reopen: opened.OpenWritable, syncFile: barrier.File, publisher: publication.New()}, nil
}

func (s *Stage) entry(name string) (filemanifest.Entry, error) {
	for _, entry := range s.manifest.Entries {
		if entry.Path == name {
			return entry, nil
		}
	}
	return filemanifest.Entry{}, fmt.Errorf("file %q is not declared", name)
}
