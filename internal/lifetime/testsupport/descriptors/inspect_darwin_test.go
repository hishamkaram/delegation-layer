package descriptors

import (
	"testing"
)

func TestShutdownLeaseLsofRegularDescriptorRecords(t *testing.T) {
	observed, err := parseShutdownLeaseLsof("p123\nf3\nD0x1000005\ni42\nf4\nnpipe\nf5\nD0x1000005\ni43\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(observed) != 2 || observed[3] != (FileID{Device: 0x1000005, Inode: 42}) || observed[5] != (FileID{Device: 0x1000005, Inode: 43}) {
		t.Fatalf("regular descriptor identities changed: %+v", observed)
	}
	for _, invalid := range []string{"f3\nDinvalid\ni42\n", "f3\nD0x1000005\niinvalid\n"} {
		if _, parseErr := parseShutdownLeaseLsof(invalid); parseErr == nil {
			t.Fatal("invalid completed descriptor identity accepted")
		}
	}
}
