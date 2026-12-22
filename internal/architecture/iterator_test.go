package architecture

import (
	"fmt"
	"go/types"
	"os"
	"path/filepath"
	"testing"
)

// Ranging over the same imported generic result from sibling packages used
// to race go/types' lazy expansion of iter.Seq[string] during one load.
func TestSharedIteratorResult(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.org/shared\n\ngo 1.27.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const siblings = 16
	const source = `package consumer
import "strings"
func Visit(s string) {
	for part := range strings.SplitSeq(s, ",") { println(part) }
}
`
	for i := range siblings {
		path := filepath.Join(dir, fmt.Sprintf("consumer%d", i))
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "consumer.go"), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p, err := loadProgram(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.pkgs) != siblings {
		t.Fatalf("loaded %d of %d consumers", len(p.pkgs), siblings)
	}
	var shared types.Object
	for _, pkg := range p.pkgs {
		var found types.Object
		for id, obj := range pkg.TypesInfo.Uses {
			if id.Name == "SplitSeq" {
				found = obj
			}
		}
		if found == nil || (shared != nil && found != shared) {
			t.Fatalf("%s lost shared strings.SplitSeq identity", pkg.PkgPath)
		}
		shared = found
	}
}
