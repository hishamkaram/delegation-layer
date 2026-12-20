package reference

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/testutil/harnesscli/internal/testsupport/configfiles"

	"golang.org/x/sys/unix"
)

func TestFixtureReadersRefuseSpecialFiles(t *testing.T) {
	dir := configfiles.Directory(t)
	regular := filepath.Join(dir, "regular")
	if err := os.WriteFile(regular, []byte("finite"), 0o600); err != nil {
		t.Fatal(err)
	}
	link, pipe := filepath.Join(dir, "link"), filepath.Join(dir, "pipe")
	if err := os.Symlink(regular, link); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, pipe} {
		if _, err := ReadRegular(path, 32); err == nil {
			t.Fatalf("read accepted non-regular reference %s", path)
		}
		if _, err := Executable(path); err == nil {
			t.Fatalf("metadata accepted non-canonical or non-regular reference %s", path)
		}
	}
	if data, err := ReadRegular(regular, 32); err != nil || string(data) != "finite" {
		t.Fatalf("regular file changed: data=%q err=%v", data, err)
	}
	executable := filepath.Join(dir, "provider")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nexit 0\n"), 0o111); err != nil {
		t.Fatal(err)
	}
	if selected, err := Executable(executable); err != nil || selected != executable {
		t.Fatalf("executable metadata selection failed: path=%s err=%v", selected, err)
	}
}
