package filesystemcommand

import (
	"context"
	"encoding/json"
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"

	"github.com/hishamkaram/delegation-layer/internal/app/controlinput"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/workspacefiles"
)

type Envelope struct {
	SchemaVersion int                    `json:"schema_version"`
	Command       string                 `json:"command"`
	Filesystem    *workspacefiles.Result `json:"filesystem,omitempty"`
	Failure       *workspacefiles.Error  `json:"failure,omitempty"`
	// Error explains a request that could not be read.
	Error string `json:"error,omitempty"`
}

func Run(ctx context.Context, a commandinput.Values, input io.Reader, stdout io.Writer) int {
	ctx, cancel := context.WithTimeout(ctx, a.Connector.ControlTimeout)
	defer cancel()
	var request workspacefiles.Request
	if err := controlinput.ReadJSON(ctx, a.Filesystem.RequestFile, input, &request); err != nil {
		failure := &workspacefiles.Error{Code: workspacefiles.InvalidRequest, Stage: "request"}
		code := 2
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			failure.Code, failure.Retryable, code = workspacefiles.Timeout, true, 1
		}
		refused := Envelope{SchemaVersion: 1, Command: "filesystem", Failure: failure}
		var unusable *controlinput.Error
		if errors.As(err, &unusable) {
			failure.ReasonCode, refused.Error = unusable.ReasonCode, unusable.Error()
		}
		return write(stdout, refused, code)
	}
	root := a.Root
	if root == "" && !pureFilesystemScopeDiscovery(a, request) {
		resolved, err := config.ResolveDefaultRoot()
		if err != nil {
			return write(stdout, Envelope{SchemaVersion: 1, Command: "filesystem", Failure: &workspacefiles.Error{Code: workspacefiles.InvalidRequest, Stage: "root"}}, 1)
		}
		root = resolved
	}
	result, err := workspacefiles.Execute(ctx, root, workspacefiles.Operation(a.Filesystem.Operation), request)
	if err != nil {
		var failure *workspacefiles.Error
		if !errors.As(err, &failure) {
			failure = &workspacefiles.Error{Code: workspacefiles.ResourceLimit, Stage: "observe", Retryable: true}
		}
		return write(stdout, Envelope{SchemaVersion: 1, Command: "filesystem", Failure: failure}, 1)
	}
	return write(stdout, Envelope{SchemaVersion: 1, Command: "filesystem", Filesystem: &result}, 0)
}

func pureFilesystemScopeDiscovery(a commandinput.Values, request workspacefiles.Request) bool {
	return a.Filesystem.Operation == string(workspacefiles.Scopes) && request.ExpectedRoot == "" && request.Scope == (workspacefiles.Scope{})
}

func write(output io.Writer, value Envelope, code int) int {
	if err := json.NewEncoder(output).Encode(value); err != nil {
		return 1
	}
	return code
}
