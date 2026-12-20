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
	temporary := path + ".tmp"
	file, err := os.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	writeErr := encode(file)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err = errors.Join(writeErr, syncErr, closeErr); err != nil {
		return errors.Join(err, os.Remove(temporary))
	}
	if replace {
		if err = os.Rename(temporary, path); err != nil {
			return errors.Join(err, os.Remove(temporary))
		}
		return nil
	}
	if err = os.Link(temporary, path); err != nil {
		return errors.Join(err, os.Remove(temporary))
	}
	return os.Remove(temporary)
}
