package route

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/requestfixture"
)

func TestLegacyRuntimeProjectionChecksForwardedEffort(t *testing.T) {
	request := requestfixture.Request()
	help := []byte("--input-format --output-format --verbose --permission-prompts --permission-mode --session-id --resume")
	if _, err := helpProjector(request)(help); err != nil {
		t.Fatal(err)
	}
	request.RequestedConfig.Effort = "high"
	if _, err := helpProjector(request)(help); err == nil {
		t.Fatal("missing forwarded effort accepted")
	}
	if _, err := helpProjector(request)(append(help, []byte(" --effort")...)); err != nil {
		t.Fatal(err)
	}
}
