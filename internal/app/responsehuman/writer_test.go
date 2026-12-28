package responsehuman_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	outputfixture "github.com/hishamkaram/delegation-layer/internal/app/output/testsupport"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsehuman"
)

func TestWriteHumanResponsePropagatesWriterFailure(t *testing.T) {
	errWrite := errors.New("human output failed")
	if err := responsehuman.Write(outputfixture.ErrorWriter{Err: errWrite}, controlresponse.New("status")); !errors.Is(err, errWrite) {
		t.Fatalf("human writer error=%v", err)
	}
}

func TestWriteHumanResponseNamesOnlyASettledMode(t *testing.T) {
	for mode, want := range map[interactionmode.Mode]string{"": "", interactionmode.Ordinary: " interaction_mode=ordinary\n", interactionmode.Interactive: " interaction_mode=interactive\n"} {
		response := controlresponse.New("dispatch")
		response.InteractionMode = mode
		var output strings.Builder
		if err := responsehuman.Write(&output, response); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(output.String(), "interaction_mode") != (mode != "") || !strings.Contains(output.String(), want) {
			t.Fatalf("mode %q rendered as %q", mode, output.String())
		}
	}
}
