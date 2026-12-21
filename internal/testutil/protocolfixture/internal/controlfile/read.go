package controlfile

import (
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
)

func Read(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("control fixture must be regular")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, readErr := boundedio.ReadControlRecord(f)
	return data, errors.Join(readErr, f.Close())
}
