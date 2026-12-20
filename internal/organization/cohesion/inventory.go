package cohesion

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
)

const policy = "agents/_data/cohesion.json"

// Check reads only the current maintained inventory, never a base branch,
// merge history, ignored decisions or an author's PR description.
func Check(tree fs.FS, paths []string) error {
	var sources []source
	var decisions []decision
	for _, name := range paths {
		data, err := fs.ReadFile(tree, name)
		if err != nil {
			return fmt.Errorf("read maintained file %q: %w", name, err)
		}
		if name == policy {
			decisions, err = decode(data)
			if err != nil {
				return fmt.Errorf("%s: %w", policy, err)
			}
			continue
		}
		if s, ok := measure(name, data); ok {
			sources = append(sources, s)
		}
	}
	return evaluate(sources, decisions)
}

func decode(data []byte) ([]decision, error) {
	var entries []decision
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&entries); err != nil {
		return nil, err
	}
	if entries == nil {
		return nil, errors.New("expected array of ownership decisions")
	}
	if err := d.Decode(new(json.RawMessage)); err != io.EOF {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("unexpected trailing policy data")
	}
	return entries, nil
}
