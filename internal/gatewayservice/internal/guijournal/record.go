package guijournal

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/privatemode"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/stagecommit"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/guiupgrade"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/diskbarrier"

	"golang.org/x/sys/unix"
)

func RandomID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

func Directory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	return privatemode.Directory(info, os.Getuid(), true)
}

func ReadJSON[T any](path string) (value T, resultErr error) {
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return value, err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	info, err := file.Stat()
	if err != nil || privatemode.Unit(info, os.Getuid()) != nil || info.Size() > controlrecord.MaxControlRecordSize {
		return value, errors.Join(guiupgrade.ErrRecord, err)
	}
	decoder := json.NewDecoder(io.LimitReader(file, controlrecord.MaxControlRecordSize+1))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&value); err != nil {
		return value, errors.Join(guiupgrade.ErrRecord, err)
	}
	var extra json.RawMessage
	if err = decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return value, errors.Join(guiupgrade.ErrRecord, err)
	}
	return value, nil
}

func WriteJSON(path string, value any) (resultErr error) {
	data, err := json.Marshal(value)
	if err != nil || len(data) > controlrecord.MaxControlRecordSize {
		return errors.Join(guiupgrade.ErrRecord, err)
	}
	directory, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, directory.Close()) }()
	id, err := RandomID()
	if err != nil {
		return err
	}
	temporary := ".publish-" + id
	temporaryPath := filepath.Join(filepath.Dir(path), temporary)
	file, err := os.OpenFile(temporaryPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		removeErr := os.Remove(temporaryPath)
		if errors.Is(removeErr, os.ErrNotExist) {
			removeErr = nil
		}
		resultErr = errors.Join(resultErr, removeErr)
	}()
	_, writeErr := io.Copy(file, bytes.NewReader(append(data, '\n')))
	if err = errors.Join(writeErr, diskbarrier.BarrierFile(file), file.Close()); err != nil {
		return err
	}
	if err = stagecommit.NoReplace(int(directory.Fd()), temporary, filepath.Base(path)); err != nil {
		return err
	}
	return diskbarrier.BarrierFile(directory)
}

func Barrier(path string) (resultErr error) {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, file.Close()) }()
	return diskbarrier.BarrierFile(file)
}

func OwnedName(name string) bool {
	if PublicationName(name) {
		return true
	}
	switch name {
	case "request.json", "attempted", "job.plist", "alive", "claim", "result.json", "joined", "cleaned", "not_started":
		return true
	default:
		return false
	}
}

func PublicationName(name string) bool {
	return strings.HasPrefix(name, ".publish-") && guiupgrade.InvocationID(strings.TrimPrefix(name, ".publish-"))
}
