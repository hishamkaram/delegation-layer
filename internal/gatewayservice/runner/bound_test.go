package runner

import (
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/commandoutput"
)

func TestServiceBoundedCommandOutput(t *testing.T) {
	output := &boundedOutput{}
	data := []byte(strings.Repeat("x", commandoutput.MaxBytes+1))
	count, err := output.Write(data)
	if err != nil || count != len(data) || len(output.bytes) != commandoutput.MaxBytes || !output.overflow {
		t.Fatalf("unbounded manager output: count%d length%d overflow%v err%v", count, len(output.bytes), output.overflow, err)
	}
}
