package teamdefinition

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/teamfailure"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	"github.com/hishamkaram/delegation-layer/internal/teams/contract"
)

func Read(path string, input io.Reader) (definition contract.Team, err error) {
	if path != "-" {
		file, openErr := os.Open(path)
		if openErr != nil {
			return definition, fmt.Errorf("opening Team definition: %w", openErr)
		}
		defer func() { err = errors.Join(err, file.Close()) }()
		input = file
	}
	if input == nil {
		return definition, fmt.Errorf("%w: stdin is unavailable; supply Input or a definition file", contract.ErrInvalidDefinition)
	}
	data, err := io.ReadAll(io.LimitReader(input, controlrecord.MaxControlRecordSize+1))
	if err != nil {
		return definition, fmt.Errorf("reading Team definition: %w", err)
	}
	if len(data) > controlrecord.MaxControlRecordSize {
		return definition, fmt.Errorf("%w: %w", contract.ErrInvalidDefinition, controlrecord.ErrControlRecordTooBig)
	}
	definition, err = contract.Decode(data)
	if err != nil {
		return definition, teamfailure.InvalidInput(err)
	}
	return definition, nil
}
