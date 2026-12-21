//go:build linux

package procstat

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Live omits zombie identities from live observations. The Start owner
// can still use Identity to record an unreaped launch before its single Wait.
func Live(present, zombie bool, token string, err error) (bool, string, error) {
	if err != nil || !present || zombie {
		return present && !zombie, "", err
	}
	return true, token, nil
}

func Identity(data []byte) (bool, bool, string, error) {
	record, err := Parse(data)
	if err != nil {
		return false, false, "", err
	}
	return true, record.Zombie, record.StartToken, nil
}

// Record is one parsed process identity, including the thread group's liveness.
type Record struct {
	PID, ParentPID, PGID, SessionID int
	StartToken                      string
	Zombie                          bool
}

func Parse(data []byte) (Record, error) {
	text := strings.TrimSpace(string(data))
	opening := strings.Index(text, " (")
	closing := strings.LastIndex(text, ")")
	if opening <= 0 || closing <= opening+1 || closing+2 > len(text) || text[closing+1] != ' ' {
		return Record{}, errors.New("linux process stat is malformed")
	}
	pid, err := integer(text[:opening], "PID")
	if err != nil || pid <= 1 {
		return Record{}, errors.New("linux process stat PID is invalid")
	}
	fields := strings.Fields(text[closing+2:])
	// The suffix starts at proc(5)'s field 3 (state). PPID, process group,
	// session, thread count, and starttime are indexes 1, 2, 3, 17, and 19.
	if len(fields) <= 19 || len(fields[0]) != 1 {
		return Record{}, errors.New("linux process stat is incomplete")
	}
	parentPID, pgid, sessionID, err := topology(fields)
	if err != nil {
		return Record{}, err
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil || strconv.FormatUint(start, 10) != fields[19] {
		return Record{}, errors.New("linux process start token is invalid")
	}
	threads, err := integer(fields[17], "thread count")
	if err != nil || threads < 0 {
		return Record{}, errors.New("linux process thread count is invalid")
	}
	// State describes the leader only. A zombie leader can still have live
	// threads; discovery, identity, signaling, and reaping share this verdict.
	zombie := fields[0] == "Z" && threads <= 1
	return Record{PID: pid, ParentPID: parentPID, PGID: pgid, SessionID: sessionID, StartToken: "linux:" + fields[19], Zombie: zombie}, nil
}

func topology(fields []string) (int, int, int, error) {
	parentPID, err := integer(fields[1], "PPID")
	if err != nil || parentPID < 0 {
		return 0, 0, 0, errors.New("linux process stat PPID is invalid")
	}
	pgid, err := integer(fields[2], "process group")
	if err != nil {
		return 0, 0, 0, errors.New("linux process stat process group is invalid")
	}
	sessionID, err := integer(fields[3], "session")
	if err != nil {
		return 0, 0, 0, errors.New("linux process stat session is invalid")
	}
	return parentPID, pgid, sessionID, nil
}

func integer(value, field string) (int, error) {
	parsed, err := strconv.ParseInt(value, 10, 32)
	if err != nil || strconv.FormatInt(parsed, 10) != value {
		return 0, fmt.Errorf("linux process stat %s is malformed", field)
	}
	return int(parsed), nil
}
