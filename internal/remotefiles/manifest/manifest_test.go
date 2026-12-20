package manifest_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/fixture"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
)

func TestManifestRejectsUnsafePathsAndAmbiguity(t *testing.T) {
	for _, name := range []string{"../x", "/absolute", "a/../x", "a\\b", ".git/config", "a/.GIT/index", ".delegate-control/x", ""} {
		t.Run(name, func(t *testing.T) {
			if err := filemanifest.ValidateManifest(filemanifest.Manifest{Entries: []filemanifest.Entry{fixture.Entry(name, "x")}}); err == nil {
				t.Fatal("unsafe path accepted")
			}
		})
	}
	for _, names := range [][]string{{"a", "A"}, {"a", "a/b"}, {"Foo/a", "foo/b"}} {
		manifest := filemanifest.Manifest{}
		for _, name := range names {
			manifest.Entries = append(manifest.Entries, fixture.Entry(name, "x"))
		}
		if err := filemanifest.ValidateManifest(manifest); err == nil {
			t.Fatal("collision accepted")
		}
	}
	large := fixture.Entry("large", "")
	large.Size = filemanifest.MaxFileBytes + 1
	if err := filemanifest.ValidateManifest(filemanifest.Manifest{Entries: []filemanifest.Entry{large}}); err == nil {
		t.Fatal("oversize accepted")
	}
}
