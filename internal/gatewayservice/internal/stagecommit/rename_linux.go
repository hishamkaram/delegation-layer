//go:build linux

package stagecommit

import "golang.org/x/sys/unix"

func NoReplace(directory int, source, target string) error {
	return unix.Renameat2(directory, source, directory, target, unix.RENAME_NOREPLACE)
}
