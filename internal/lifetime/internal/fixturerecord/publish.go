package fixturerecord

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Native fixture receipts and asynchronous handshakes share one publication
// owner. Readers see a complete file; create-once handshakes preserve winners.
func Publish(path string, replace bool, encode func(io.Writer) error) error {
	if !filepath.IsAbs(path) {
		return errors.New("native fixture record path is not absolute")
	}
	return publish(path, replace, func(file *os.File) error {
		return errors.Join(encode(file), file.Sync())
	})
}

// Replace writes an already encoded, ephemeral PID or terminal receipt.
// These readers require close-before-rename, without a durability barrier.
func Replace(path string, data []byte) error {
	return publish(path, true, func(file *os.File) error {
		_, err := file.Write(data)
		return err
	})
}

func publish(path string, replace bool, write func(*os.File) error) (resultErr error) {
	dir, name := filepath.Split(path)
	if name == "" || name == "." || name == ".." {
		return os.ErrInvalid
	}
	if dir == "" {
		dir = "."
	}
	parent, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, parent.Close()) }()
	temporary := name + ".tmp"
	file, err := parent.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	created, err := file.Stat()
	if err != nil {
		// Without the opened identity, even cleanup by name is unsafe.
		return errors.Join(err, file.Close())
	}
	remove := func() error {
		if checkErr := checkStage(parent, temporary, created); checkErr != nil {
			return checkErr
		}
		return parent.Remove(temporary)
	}
	if err = errors.Join(write(file), file.Close()); err != nil {
		return errors.Join(err, remove())
	}
	if err = checkStage(parent, temporary, created); err != nil {
		return err
	}
	if replace {
		if err = parent.Rename(temporary, name); err != nil {
			return errors.Join(err, remove())
		}
		return nil
	}
	return errors.Join(parent.Link(temporary, name), remove())
}

// The parent handle keeps operations in the original directory. Reject a
// detached parent or a different stage entry before consuming either name.
func checkStage(parent *os.Root, name string, created os.FileInfo) error {
	opened, err := parent.Stat(".")
	if err != nil {
		return err
	}
	current, err := os.Stat(parent.Name())
	if err != nil {
		return err
	}
	if !os.SameFile(opened, current) {
		return errors.New("native fixture record parent was replaced")
	}
	stage, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if !os.SameFile(created, stage) {
		return errors.New("native fixture record stage was replaced")
	}
	return nil
}
