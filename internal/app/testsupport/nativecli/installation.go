package nativecli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/candidate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/environment"
)

func (f *Fixture) PrepareKeg(t *testing.T) {
	t.Helper()
	f.bin = filepath.Join(f.base, "new-keg", "bin")
	if err := os.MkdirAll(f.bin, 0o700); err != nil {
		t.Fatal(err)
	}
	f.SelectBin(f.bin)
}

func (f *Fixture) SelectBin(bin string) {
	f.bin = bin
	f.environment = environment.Merge(f.environment, map[string]string{
		"PATH": bin + string(os.PathListSeparator) + filepath.Dir(f.originalClient) + string(os.PathListSeparator) + "/usr/bin:/bin",
	})
}

func (f *Fixture) Build(t *testing.T) {
	t.Helper()
	candidate.BuildPair(t, t.Context(), f.sourceRoot, f.bin)
}
