package nativecli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/restartreply"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/subprocess"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func (f *Fixture) Command(ctx context.Context, arguments ...string) (controlresponse.Envelope, int, error) {
	args := append([]string{"supervisor"}, arguments...)
	args = append(args, "--root", f.root, "--json")
	command := exec.Command(filepath.Join(f.bin, "delegate"), args...)
	command.Env, command.Dir = slices.Clone(f.environment), f.base
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	runErr := subprocess.Run(ctx, command)
	code, known := subprocess.ExitCode(runErr)
	if !known {
		return controlresponse.Envelope{}, code, fmt.Errorf("public CLI completion unresolved: %w", runErr)
	}
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		return response, code, fmt.Errorf("public CLI response invalid: %w; stderr=%.2048s", err, stderr.String())
	}
	if response.SupervisorControl != nil && response.SupervisorControl.RuntimeRestart != nil {
		value := response.SupervisorControl.RuntimeRestart.SuccessorStartup
		if value != "" {
			if err := f.rememberStartup(value); err != nil {
				return response, code, err
			}
		}
	}
	if response.Error != "" && !restartreply.PendingDiagnostic(response, code, arguments) {
		return response, code, fmt.Errorf("public CLI returned %s: %.2048s", response.Error, stderr.String())
	}
	return response, code, nil
}
