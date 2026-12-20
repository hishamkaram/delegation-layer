package descriptors

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

func Inspect(ctx context.Context, pid int, runShutdownLeaseCommand func(context.Context, *exec.Cmd) ([]byte, error)) (map[int]FileID, error) {
	executable, err := exec.LookPath("lsof")
	if err != nil {
		return nil, fmt.Errorf("native C3 proof requires lsof: %w", err)
	}
	data, err := runShutdownLeaseCommand(ctx, exec.Command(executable, "-nP", "-a", "-p", strconv.Itoa(pid), "-F", "fDin"))
	if err != nil {
		return nil, err
	}
	return parseShutdownLeaseLsof(string(data))
}

func parseShutdownLeaseLsof(data string) (map[int]FileID, error) {
	result := make(map[int]FileID)
	number, device, inode := -1, "", ""
	for _, line := range strings.Split(data+"\nfEND", "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'f':
			if number >= 0 && device != "" && inode != "" {
				identity, err := parseShutdownLeaseLsofIdentity(device, inode)
				if err != nil {
					return nil, err
				}
				result[number] = identity
			}
			value, err := strconv.Atoi(line[1:])
			if err != nil {
				number = -1
			} else {
				number = value
			}
			device, inode = "", ""
		case 'D':
			device = line[1:]
		case 'i':
			inode = line[1:]
		}
	}
	return result, nil
}

func parseShutdownLeaseLsofIdentity(device, inode string) (FileID, error) {
	dev, err := strconv.ParseUint(device, 0, 64)
	if err != nil {
		return FileID{}, err
	}
	ino, err := strconv.ParseUint(inode, 10, 64)
	if err != nil {
		return FileID{}, err
	}
	return FileID{Device: dev, Inode: ino}, nil
}
