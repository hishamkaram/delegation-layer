package chunkfixture

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/recordpath"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func PrepareShape(t *testing.T, kind string, manifest *infralaunch.Manifest, chunks []infralaunch.Chunk) {
	t.Helper()
	switch kind {
	case "short-middle":
		last := chunks[1].Data[len(chunks[1].Data)-1]
		chunks[1].Data = chunks[1].Data[:len(chunks[1].Data)-1]
		chunks[2].Data = append([]byte{last}, chunks[2].Data...)
	case "extra":
		chunks[2].Data = append(slices.Clone(chunks[2].Data), 'x')
	case "protocol":
		chunks[1].Protocol++
	}
	manifest.Head = link(t, chunks)
	switch kind {
	case "swapped":
		manifest.Head = chunks[0].Next
	case "wrong-next":
		chunks[0].Next = "invalid"
	case "missing-link":
		chunks[0].Next = taskdigest.ComputeSHA256([]byte("missing link"))
	case "extra-link":
		chunks[2].Next = manifest.Head
		manifest.Head = relinkPrefix(t, chunks, 2)
	case "early-tail":
		chunks[1].Next = ""
		manifest.Head = relinkPrefix(t, chunks, 1)
	}
	if kind == "wrong-next" || kind == "missing-link" {
		digest, err := infraprotocol.Digest(controlrecord.MarshalCanonical(chunks[0]))
		if err != nil {
			t.Fatal(err)
		}
		manifest.Head = digest
	}
}

func link(t *testing.T, chunks []infralaunch.Chunk) string {
	t.Helper()
	if len(chunks) == 0 {
		return ""
	}
	chunks[len(chunks)-1].Next = ""
	return relinkPrefix(t, chunks, len(chunks)-1)
}

func relinkPrefix(t *testing.T, chunks []infralaunch.Chunk, last int) string {
	t.Helper()
	digest, err := infraprotocol.Digest(controlrecord.MarshalCanonical(chunks[last]))
	if err != nil {
		t.Fatal(err)
	}
	for index := last - 1; index >= 0; index-- {
		chunks[index].Next = digest
		digest, err = infraprotocol.Digest(controlrecord.MarshalCanonical(chunks[index]))
		if err != nil {
			t.Fatal(err)
		}
	}
	return digest
}

func DamageRecord(t *testing.T, root string, kind string, chunks []infralaunch.Chunk) {
	t.Helper()
	digest, err := infraprotocol.Digest(controlrecord.MarshalCanonical(chunks[1]))
	if err != nil {
		t.Fatal(err)
	}
	name, err := recordpath.ContextChunkName(digest)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "infrastructure", name)
	switch kind {
	case "missing":
		if err = os.Remove(path); err != nil {
			t.Fatal(err)
		}
	case "oversize":
		if err = os.WriteFile(path, bytes.Repeat([]byte{'x'}, controlrecord.MaxControlRecordSize+1), 0o600); err != nil {
			t.Fatal(err)
		}
	case "truncated":
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if err = os.WriteFile(path, data[:len(data)-3], 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func RemoveHead(t *testing.T, root, head string) {
	t.Helper()
	name, err := recordpath.ContextChunkName(head)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(filepath.Join(root, "infrastructure", name)); err != nil {
		t.Fatal(err)
	}
}
