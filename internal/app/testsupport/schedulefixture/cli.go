package schedulefixture

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func Run[D any](t *testing.T, run func([]string, io.Writer, io.Writer, D) int, root string, args ...string) (controlresponse.Envelope, int, string) {
	t.Helper()
	argv := append([]string{"--root", root, "schedule"}, args...)
	argv = append(argv, "--json")
	var stdout, stderr bytes.Buffer
	var deps D
	code := run(argv, &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("decode response %q: %v; stderr=%s", stdout.String(), err, stderr.String())
	}
	return response, code, stdout.String()
}
