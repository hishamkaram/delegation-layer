//go:build darwin

package stagecommit

import "golang.org/x/sys/unix"

func NoReplace(directory int, source, target string) error {
	return unix.RenameatxNp(directory, source, directory, target, unix.RENAME_EXCL)
}
