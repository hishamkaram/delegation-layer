package indexinventory

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
)

func decode(record []byte, objectFormat string) (tag byte, entry []byte, stageZero bool, err error) {
	if len(record) < 3 || record[1] != ' ' {
		return 0, nil, false, errors.New("malformed Git index inventory record")
	}
	tag, entry = record[0], record[2:]
	unmerged := tag == 'M' || tag == 'm'
	if !unmerged && tag != 'H' && tag != 'h' && tag != 'S' && tag != 's' {
		return 0, nil, false, fmt.Errorf("unexpected Git index tag %q", tag)
	}
	stageZero, err = stageZeroRecord(entry, objectFormat)
	if err != nil {
		return 0, nil, false, err
	}
	if stageZero == unmerged {
		return 0, nil, false, errors.New("git index tag disagrees with its stage")
	}
	return tag, entry, stageZero, nil
}

func stageZeroRecord(record []byte, objectFormat string) (bool, error) {
	separator := indexRecordSeparator(record)
	if separator < 0 {
		return false, errors.New("malformed Git stage record")
	}
	header := string(record[:separator])
	fields := strings.Split(header, " ")
	if len(fields) != 3 || fields[0] == "" || fields[1] == "" || fields[2] == "" {
		return false, errors.New("malformed Git stage header")
	}
	if err := validateIndexMode(fields[0]); err != nil {
		return false, err
	}
	stage, err := strconv.Atoi(fields[2])
	if err != nil || stage < 0 || stage > 3 {
		return false, errors.New("invalid Git stage number")
	}
	if err = gitobject.ValidateOID(fields[1], objectFormat); err != nil {
		return false, err
	}
	if len(record[separator+1:]) == 0 {
		return false, errors.New("missing Git index path")
	}
	return stage == 0, nil
}

func validateIndexMode(mode string) error {
	switch mode {
	case "100644", "100755", "120000", "160000":
		return nil
	default:
		return fmt.Errorf("invalid Git index mode %q", mode)
	}
}

func indexRecordSeparator(record []byte) int {
	for index, value := range record {
		if value == '\t' {
			return index
		}
	}
	return -1
}
