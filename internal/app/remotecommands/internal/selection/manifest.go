package selection

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/hishamkaram/delegation-layer/internal/boundedio"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/filepaths"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

func Outputs(file string) ([]string, error) {
	if file == "" {
		return nil, nil
	}
	input, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	data, err := boundedio.ReadBounded(input, controlrecord.MaxControlRecordSize)
	err = errors.Join(err, input.Close())
	if err != nil {
		return nil, err
	}
	var paths []string
	if err = controlrecord.DecodeStrict(data, &paths); err != nil {
		return nil, err
	}
	sort.Strings(paths)
	if err = filepaths.ValidateSelectors(paths); err != nil {
		return nil, err
	}
	return paths, nil
}

type remoteInputSelection struct {
	Source string   `json:"source"`
	Paths  []string `json:"paths"`
}

func Inputs(file string) (string, []string, error) {
	input, err := os.Open(file)
	if err != nil {
		return "", nil, err
	}
	data, err := boundedio.ReadBounded(input, controlrecord.MaxControlRecordSize)
	err = errors.Join(err, input.Close())
	if err != nil {
		return "", nil, err
	}
	var selection remoteInputSelection
	if err = controlrecord.DecodeStrict(data, &selection); err != nil {
		return "", nil, err
	}
	if !filepath.IsAbs(selection.Source) {
		return "", nil, errors.New("snapshot source must be absolute")
	}
	return selection.Source, selection.Paths, nil
}

func Digest(source string, paths []string) (string, error) {
	selected := slices.Clone(paths)
	sort.Strings(selected)
	if err := filepaths.ValidateSelectors(selected); err != nil {
		return "", err
	}
	data, err := controlrecord.MarshalCanonical(remoteInputSelection{Source: filepath.Clean(source), Paths: selected})
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}
