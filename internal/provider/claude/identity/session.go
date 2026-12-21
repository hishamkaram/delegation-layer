package identity

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// FreshSessionID derives the deterministic UUIDv5 used for a new Claude
// session. The decoded root ID is the UUID namespace and the canonical task ID
// is the ASCII name, so preparing the same immutable request is repeatable.
func FreshSessionID(rootID, taskID string) (string, error) {
	if err := recordid.ValidateRootID(rootID); err != nil {
		return "", err
	}
	if err := recordid.ValidateTaskID(taskID); err != nil {
		return "", err
	}
	namespace, err := hex.DecodeString(rootID)
	if err != nil || len(namespace) != 16 {
		return "", fmt.Errorf("decoding root UUID namespace: %w", err)
	}
	hasher := sha1.New() // UUIDv5 requires SHA-1 over namespace bytes and name.
	if _, err = hasher.Write(namespace); err != nil {
		return "", fmt.Errorf("hashing session namespace: %w", err)
	}
	if _, err = hasher.Write([]byte(taskID)); err != nil {
		return "", fmt.Errorf("hashing session name: %w", err)
	}
	sum := hasher.Sum(nil)
	sum[6] = (sum[6] & 0x0f) | 0x50
	sum[8] = (sum[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s",
		hex.EncodeToString(sum[0:4]),
		hex.EncodeToString(sum[4:6]),
		hex.EncodeToString(sum[6:8]),
		hex.EncodeToString(sum[8:10]),
		hex.EncodeToString(sum[10:16]),
	), nil
}

func ExpectedSessionID(rootID, taskID string, expected tasksession.SessionExpectation) (string, error) {
	if expected.Required {
		if !clcontract.ValidSessionID(expected.ID) {
			return "", errors.New("required Claude session ID is invalid")
		}
		return expected.ID, nil
	}
	if expected.ID != "" {
		return "", errors.New("unexpected Claude continuation session ID")
	}
	return FreshSessionID(rootID, taskID)
}

func SessionMatchesExpectation(rootID, taskID string, expected tasksession.SessionExpectation, sessionID string) bool {
	if !clcontract.ValidSessionID(sessionID) {
		return false
	}
	expectedID, err := ExpectedSessionID(rootID, taskID, expected)
	return err == nil && sessionID == expectedID
}
