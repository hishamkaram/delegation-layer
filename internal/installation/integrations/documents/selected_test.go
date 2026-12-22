package documents

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestDecodeBindsDocumentsToReleaseAndExcludesCallbacks(t *testing.T) {
	bundle, err := Embedded("0.14.2")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = decode(data, "0.14.1"); err == nil {
		t.Fatal("accepted another release's documents")
	}
	decoded, err := decode(data, "0.14.2")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded.Items["delegate-upgrade"]["SKILL.md"], bundle.Items["delegate-upgrade"]["SKILL.md"]) {
		t.Fatal("selected document changed during transport")
	}
	for _, name := range []string{"scripts/delegate-routing-context.sh", "../extra.md"} {
		bundle.Items["agent-integration"][name] = []byte("unexpected data")
		data, err = json.Marshal(bundle)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = decode(data, "0.14.2"); err == nil {
			t.Fatalf("accepted %s", name)
		}
		delete(bundle.Items["agent-integration"], name)
	}
}
