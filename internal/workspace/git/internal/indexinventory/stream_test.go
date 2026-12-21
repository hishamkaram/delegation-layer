package indexinventory

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
)

func TestIndexInventoryDigestsTagsAndRoutesStageZeroAndAbsentSkipped(t *testing.T) {
	workdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workdir, "present"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	entry := func(stage, path string) string {
		return "100644 " + gitfixture.BlobOID + " " + stage + "\t" + path + "\x00"
	}
	inventory := "h " + entry("0", "assumed") + "S " + entry("0", "absent skipped") + "s " + entry("0", "present") + "M " + entry("1", "conflict") + "m " + entry("3", "conflict")
	var overlay, skip bytes.Buffer
	got, err := Copy(strings.NewReader(inventory), &overlay, &skip, workdir, "sha1")
	if err != nil {
		t.Fatal(err)
	}
	if got != gitfixture.Digest([]byte(inventory)) {
		t.Fatalf("digest %s does not cover every tagged record", got)
	}
	if want := entry("0", "assumed") + entry("0", "absent skipped") + entry("0", "present"); overlay.String() != want {
		t.Fatalf("overlay = %q, want stage-zero entries without tags %q", overlay.String(), want)
	}
	if skip.String() != "absent skipped\x00" {
		t.Fatalf("skipped paths = %q, want only the absent skip-worktree path", skip.String())
	}
	for _, malformed := range []string{"X " + entry("0", "unknown tag"), "H " + entry("2", "cached conflict"), "M " + entry("0", "unmerged stage zero"), "H" + entry("0", "untagged")} {
		if _, err = Copy(strings.NewReader(malformed), io.Discard, io.Discard, workdir, "sha1"); err == nil {
			t.Fatalf("malformed inventory %q was accepted", malformed)
		}
	}
}
