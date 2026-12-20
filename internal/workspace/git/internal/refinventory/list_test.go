package refinventory

import (
	"bytes"
	"slices"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitfixture"
)

func parseOwnedRefInventory(data []byte) (Inventory, error) {
	return Parse(bytes.NewReader(data))
}

func TestParseOwnedRefInventoryRequiresNativeRecordFraming(t *testing.T) {
	ref := "refs/delegate/root/workspaces/one/base"
	valid := gitfixture.RefRecord(ref, gitfixture.BaseOID, "commit", "")
	for _, data := range [][]byte{valid[:len(valid)-1], append(slices.Clone(valid), '\n'), []byte(ref + "\x00")} {
		if _, err := parseOwnedRefInventory(data); err == nil {
			t.Fatalf("malformed inventory %q was accepted", data)
		}
	}
	inventory, err := parseOwnedRefInventory(append(slices.Clone(valid), gitfixture.RefRecord(ref+"-second", gitfixture.TreeOID, "tree", "")...))
	if err != nil || len(inventory) != 2 {
		t.Fatalf("native inventory = %v, error = %v", inventory, err)
	}
}
