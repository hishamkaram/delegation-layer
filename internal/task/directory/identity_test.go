package directory

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func TestDirectoryBindingSeparatesPathAuthorityFromPhysicalObservation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project")
	binding := DirectoryIdentity{Kind: PathDirectoryBinding, Path: path}
	first := DirectoryIdentity{Path: path, Device: 7, Inode: 19}
	replacement := DirectoryIdentity{Path: path, Device: 11, Inode: 23}
	if err := binding.Validate(); err != nil {
		t.Fatal(err)
	}
	if !binding.MatchesObservation(first) || !binding.MatchesObservation(replacement) {
		t.Fatal("path binding treated a historical inode as authority")
	}
	if first.MatchesObservation(replacement) || binding.MatchesObservation(binding) {
		t.Fatal("physical authority or observation typing was weakened")
	}
	wrongPath := replacement
	wrongPath.Path = filepath.Join(t.TempDir(), "other")
	if binding.MatchesObservation(wrongPath) {
		t.Fatal("path binding accepted another canonical path")
	}
	for _, invalid := range []DirectoryIdentity{
		{Kind: PathDirectoryBinding, Path: path, Device: 1},
		{Kind: PathDirectoryBinding, Path: path, Inode: 1},
		{Kind: "unknown", Path: path},
		{Path: path},
		{Kind: PathDirectoryBinding, Path: "relative"},
		{Kind: PathDirectoryBinding, Path: filepath.Join(t.TempDir(), string([]byte{0xff}))},
	} {
		if err := invalid.Validate(); !errors.Is(err, recordfault.ErrIdentityMismatch) {
			t.Fatalf("invalid binding %+v accepted: %v", invalid, err)
		}
	}
	legacyBytes := DirectoryIdentity{Path: filepath.Join(t.TempDir(), string([]byte{0xff})), Device: 7, Inode: 19}
	if err := legacyBytes.Validate(); err != nil {
		t.Fatal("new path wire restriction changed legacy physical validity:", err)
	}
}
