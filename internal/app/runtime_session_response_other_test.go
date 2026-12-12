//go:build !darwin

package app

import "testing"

func TestRuntimeSessionOmittedOffMacOS(t *testing.T) {
	result := commandResult{response: newResponse("supervisor")}
	attachRuntimeSession(t.Context(), t.TempDir(), Dependencies{}, &result)
	if result.response.RuntimeSession != nil {
		t.Fatalf("runtime_session attached off macOS: %+v", result.response.RuntimeSession)
	}
}
