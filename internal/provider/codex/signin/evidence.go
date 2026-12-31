// Package signin recognizes the evidence that Codex could not sign in.
package signin

import (
	"bufio"
	"bytes"
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/providerjson"
)

const (
	// missingLogin is the complete line codex exec writes to stderr when it
	// stops before starting a task because no login is available.
	missingLogin = "Error: Not logged in. Run `codex login` or set CODEX_API_KEY."

	unauthorized       = "unauthorized"
	unauthorizedStatus = "401"
	maxErrorCodeBytes  = 64
	maxStatusBytes     = 16
)

// httpErrors are the Codex error categories that carry an HTTP status.
var httpErrors = []string{"httpConnectionFailed", "responseStreamConnectionFailed", "responseStreamDisconnected", "responseTooManyFailedAttempts"}

// Rejected reports whether a Codex error says the service refused the login.
// The error message is never read; an unreadable category proves nothing.
func Rejected(failure providerjson.Value) bool {
	fields, err := failure.Object("codexErrorInfo")
	if err != nil {
		return false
	}
	info, ok := fields["codexErrorInfo"]
	if !ok {
		return false
	}
	if code, codeErr := info.String(maxErrorCodeBytes); codeErr == nil {
		return code == unauthorized
	}
	categories, err := info.Object(httpErrors...)
	if err != nil {
		return false
	}
	for _, category := range categories {
		detail, detailErr := category.Object("httpStatusCode")
		if detailErr != nil {
			continue
		}
		if status, exists := detail["httpStatusCode"]; exists {
			raw, rawErr := status.Raw(maxStatusBytes)
			if rawErr == nil && string(bytes.TrimSpace(raw)) == unauthorizedStatus {
				return true
			}
		}
	}
	return false
}

// Missing reports whether codex exec stopped because no login is available.
// It reads all of stderr, retains one bounded line, and copies nothing out.
func Missing(stderr io.Reader) (bool, error) {
	reader := bufio.NewReaderSize(stderr, 4096)
	found, continued := false, false
	for {
		line, more, err := reader.ReadLine()
		if errors.Is(err, io.EOF) {
			return found, nil
		}
		if err != nil {
			return false, err
		}
		found = found || (!continued && !more && string(line) == missingLogin)
		continued = more
	}
}
