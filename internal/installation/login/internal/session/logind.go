// Package session binds a manual Linux host to a single logind session.
// User-manager lifetime alone is insufficient on lingering accounts.
package session

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/isolated"
	"github.com/hishamkaram/delegation-layer/internal/execution/isolated/receipt"
)

var ErrUnavailable = errors.New("cannot verify a unique active graphical login for this user")

type report struct {
	id        string
	timestamp string
	graphical bool
	state     string
}

func (r report) identity() string { return r.id + ":" + r.timestamp }

func validID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			continue
		}
		return false
	}
	return true
}

func sessionIDs(ctx context.Context, runner string) ([]string, error) {
	uid := strconv.Itoa(os.Geteuid())
	out, err := query(ctx, runner, "show-user", uid, "--all", "--property=UID", "--property=Sessions")
	if err != nil {
		return nil, errors.Join(ErrUnavailable, err)
	}
	return parseIDs(out, uid)
}

func parseIDs(data, uid string) ([]string, error) {
	lines := strings.Split(strings.TrimSpace(data), "\n")
	if len(lines) != 2 || !slices.Contains(lines, "UID="+uid) {
		return nil, ErrUnavailable
	}
	for _, line := range lines {
		if value, ok := strings.CutPrefix(line, "Sessions="); ok {
			ids := strings.Fields(value)
			for _, id := range ids {
				if !validID(id) {
					return nil, ErrUnavailable
				}
			}
			return ids, nil
		}
	}
	return nil, ErrUnavailable
}

func Current(ctx context.Context, runner string) (string, error) {
	ids, err := sessionIDs(ctx, runner)
	if err != nil {
		return "", err
	}
	var sessions []report
	for _, id := range ids {
		r, readErr := inspect(ctx, runner, id)
		if readErr != nil {
			return "", errors.Join(ErrUnavailable, readErr)
		}
		sessions = append(sessions, r)
	}
	return selectActive(sessions)
}

func selectActive(reports []report) (string, error) {
	identity := ""
	for _, r := range reports {
		if !r.graphical || r.state != "active" {
			continue
		}
		if identity != "" {
			return "", ErrUnavailable
		}
		identity = r.identity()
	}
	if identity == "" {
		return "", ErrUnavailable
	}
	return identity, nil
}

// Once bound, screen locking and switching to another seat do not stop the
// service. A different login with the same ID can never inherit ownership.
func Present(ctx context.Context, runner, identity string) (bool, error) {
	id, _, found := strings.Cut(identity, ":")
	if !found || !validID(id) {
		return false, ErrUnavailable
	}
	current, err := inspect(ctx, runner, id)
	if err != nil {
		// logind removes a closed session before the next poll. Only a
		// clean command exit and an independent absence prove logout.
		if code, ok := receipt.ExitCode(err); ok && code != 0 {
			ids, listErr := sessionIDs(ctx, runner)
			if listErr == nil && !slices.Contains(ids, id) {
				return false, nil
			}
			err = errors.Join(err, listErr)
		}
		return false, errors.Join(ErrUnavailable, err)
	}
	return current.matches(identity), nil
}

func (r report) matches(identity string) bool {
	return r.graphical && r.identity() == identity && (r.state == "active" || r.state == "online")
}

func inspect(ctx context.Context, runner, id string) (report, error) {
	if !validID(id) {
		return report{}, ErrUnavailable
	}
	data, err := query(ctx, runner, sessionArgs(id)...)
	if err != nil {
		return report{}, err
	}
	return decode(data, id, strconv.Itoa(os.Geteuid()))
}

func sessionArgs(id string) []string {
	// loginctl may treat a comma-separated list as one unknown property.
	return []string{
		"show-session", id, "--property=Id", "--property=User",
		"--property=Class", "--property=Type", "--property=State", "--property=TimestampMonotonic",
	}
}

func decode(data, id, uid string) (report, error) {
	fields := make(map[string]string)
	for line := range strings.SplitSeq(strings.TrimSpace(data), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok || value == "" || fields[key] != "" {
			return report{}, ErrUnavailable
		}
		fields[key] = value
	}
	if fields["Id"] != id || fields["User"] != uid || fields["State"] == "" || fields["Class"] == "" || fields["Type"] == "" {
		return report{}, ErrUnavailable
	}
	stamp := fields["TimestampMonotonic"]
	t, err := strconv.ParseUint(stamp, 10, 64)
	if err != nil || t == 0 {
		return report{}, ErrUnavailable
	}
	graphical := fields["Class"] == "user" && (fields["Type"] == "x11" || fields["Type"] == "wayland")
	return report{id: id, timestamp: stamp, state: fields["State"], graphical: graphical}, nil
}

func query(ctx context.Context, runner string, args ...string) (string, error) {
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.Command("/usr/bin/loginctl", append([]string{"--no-pager"}, args...)...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	var output limited
	cmd.Stdout = &output
	if err := isolated.Run(check, runner, cmd); err != nil {
		return "", err
	}
	return output.data.String(), nil
}

type limited struct{ data bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	if len(p) > 16384-l.data.Len() {
		return 0, io.ErrShortWrite
	}
	return l.data.Write(p)
}

func Arguments(identity string, args []string) []string {
	return append([]string{"upgrade", "--session-host", identity, "--"}, args...)
}
