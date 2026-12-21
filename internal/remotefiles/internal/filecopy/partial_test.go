package filecopy

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/fixture"
	"github.com/hishamkaram/delegation-layer/internal/remotefiles/internal/transferfault"
)

func TestCaptureCopyRejectsGrowthWithoutWritingBeyondDescriptor(t *testing.T) {
	destination := fixture.Root(t)
	entry := fixture.Entry("selected", "data")
	err := writePartial(t.Context(), destination, "partial", entry, strings.NewReader("data grew"))
	var invalid *transferfault.SourceValidityError
	if !errors.As(err, &invalid) || invalid.Reason() != "changed" {
		t.Fatalf("growth error=%v", err)
	}
	partial, err := destination.ReadFile("partial")
	if err != nil || string(partial) != "data" {
		t.Fatalf("copy exceeded descriptor: %q %v", partial, err)
	}
	if _, err := destination.Lstat("selected"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("changed file published: %v", err)
	}
}
