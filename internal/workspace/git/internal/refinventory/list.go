package refinventory

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitoutput"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/gitresult"
)

const Format = "%(refname)%00%(objectname)%00%(objecttype)%00%(symref)%00"

var ErrAbsent = errors.New("owned Git ref is absent")

type Inventory map[string]Entry

type Entry struct {
	ObjectName     string
	ObjectType     string
	SymbolicTarget string
}

func Parse(input io.Reader) (Inventory, error) {
	reader := bufio.NewReader(input)
	inventory := make(Inventory)
	for {
		ref, err := gitoutput.ReadNUL(reader)
		if errors.Is(err, io.EOF) {
			return inventory, nil
		}
		if err != nil {
			return nil, err
		}
		fields := [3]string{}
		for index := range fields {
			field, readErr := gitoutput.ReadNUL(reader)
			if readErr != nil {
				return nil, readErr
			}
			fields[index] = string(field)
		}
		// for-each-ref appends LF after each formatted record, including when
		// its final format field is terminated with NUL.
		if separator, readErr := reader.ReadByte(); readErr != nil || separator != '\n' {
			return nil, errors.Join(errors.New("unterminated Git ref inventory record"), readErr)
		}
		refName := string(ref)
		if err := ownedref.ValidateOwnedRef(refName); err != nil {
			return nil, err
		}
		if _, duplicate := inventory[refName]; duplicate {
			return nil, fmt.Errorf("duplicate Git ref inventory entry %q", refName)
		}
		inventory[refName] = Entry{ObjectName: fields[0], ObjectType: fields[1], SymbolicTarget: fields[2]}
	}
}

func (inventory Inventory) Validate(stderr []byte, prefix string) (Inventory, error) {
	// Git may omit broken refs with a warning and still return exit zero. Such
	// an inventory cannot establish absence for an intentional deletion.
	if len(stderr) != 0 {
		return nil, fmt.Errorf("%w: Git ref inventory reported: %s", ownedref.ErrRefUnreadable, gitresult.TrimNewline(string(stderr)))
	}
	for ref := range inventory {
		if !strings.HasPrefix(ref, prefix) {
			return nil, fmt.Errorf("%w: Git inventory returned ref %q outside prefix %q", ownedref.ErrRefUnreadable, ref, prefix)
		}
	}
	return inventory, nil
}

func (inventory Inventory) Exact(ref, objectFormat string) (string, error) {
	actual, present := inventory[ref]
	if !present {
		return "", ErrAbsent
	}
	if actual.SymbolicTarget != "" || actual.ObjectType == "" {
		return "", fmt.Errorf("%w: Git ref %q is symbolic or has no readable object", ownedref.ErrRefUnreadable, ref)
	}
	if err := gitobject.ValidateOID(actual.ObjectName, objectFormat); err != nil {
		return "", errors.Join(ownedref.ErrRefUnreadable, fmt.Errorf("invalid Git ref object: %w", err))
	}
	return actual.ObjectName, nil
}
