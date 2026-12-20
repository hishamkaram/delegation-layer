package sparseindex

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitoutput"
)

func WritePreservation(path string, paths [][]byte, included map[string]struct{}) error {
	preserve, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("open sparse preservation: %w", err)
	}
	for _, entry := range paths {
		if _, inside := included[string(entry)]; inside {
			continue
		}
		if _, err = preserve.Write(append(append([]byte(nil), entry...), 0)); err != nil {
			closeErr := preserve.Close()
			return errors.Join(fmt.Errorf("write sparse preservation: %w", err), closeErr)
		}
	}
	if err = preserve.Sync(); err != nil {
		closeErr := preserve.Close()
		return errors.Join(fmt.Errorf("sync sparse preservation: %w", err), closeErr)
	}
	if err = preserve.Close(); err != nil {
		return fmt.Errorf("close sparse preservation: %w", err)
	}
	return nil
}

func ReadSkipped(path string) (records [][]byte, result error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { result = errors.Join(result, file.Close()) }()
	reader := bufio.NewReader(file)
	for {
		record, readErr := gitoutput.ReadNUL(reader)
		if errors.Is(readErr, io.EOF) {
			return records, nil
		}
		if readErr != nil {
			return nil, readErr
		}
		records = append(records, append([]byte(nil), record...))
	}
}

func ReadIncluded(path string) (map[string]struct{}, error) {
	records, err := ReadSkipped(path)
	if err != nil {
		return nil, err
	}
	result := make(map[string]struct{}, len(records))
	for _, record := range records {
		result[string(record)] = struct{}{}
	}
	return result, nil
}

func Truncate(path string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("truncate Git capture input: %w", err)
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("close Git capture input: %w", err)
	}
	return nil
}
