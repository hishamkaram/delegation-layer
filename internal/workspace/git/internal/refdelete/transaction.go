package refdelete

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	forgetrecord "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitobject"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/gitrepo"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract/ownedref"
	"github.com/hishamkaram/delegation-layer/internal/workspace/git/internal/refinventory"
)

func Ordered(refs []forgetrecord.ForgetRef, prefix, objectFormat string) ([]forgetrecord.ForgetRef, error) {
	ordered := append([]forgetrecord.ForgetRef(nil), refs...)
	sort.Slice(ordered, func(first, second int) bool { return ordered[first].Ref < ordered[second].Ref })
	for index, reference := range ordered {
		if err := ownedref.ValidateOwnedRef(reference.Ref); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(reference.Ref, prefix) {
			return nil, fmt.Errorf("%w: ref %q is outside deletion prefix %q", ownedref.ErrUnownedRef, reference.Ref, prefix)
		}
		if err := gitobject.ValidateOID(reference.ExpectedOID, objectFormat); err != nil {
			return nil, fmt.Errorf("invalid expected Git ref OID for %q: %w", reference.Ref, err)
		}
		if index > 0 && ordered[index-1].Ref == reference.Ref {
			return nil, fmt.Errorf("%w: duplicate expected Git ref %q", gitrepo.ErrIdentityMismatch, reference.Ref)
		}
	}
	return ordered, nil
}

// Match returns the listed refs to delete and the expected
// names the inventory did not list, in order. A missing name is not yet absent.
func Match(ordered []forgetrecord.ForgetRef, inventory refinventory.Inventory, objectFormat string) ([]forgetrecord.ForgetRef, []string, error) {
	deletions := make([]forgetrecord.ForgetRef, 0, len(ordered))
	var missing []string
	for _, reference := range ordered {
		listed, present := inventory[reference.Ref]
		if !present {
			missing = append(missing, reference.Ref)
			continue
		}
		if listed.SymbolicTarget != "" {
			return nil, nil, errors.Join(
				ownedref.ErrRefUnreadable,
				fmt.Errorf("expected Git ref %q is symbolic and points to %q", reference.Ref, listed.SymbolicTarget),
			)
		}
		if listed.ObjectType == "" {
			return nil, nil, fmt.Errorf("%w: expected Git ref %q has no object type", ownedref.ErrRefUnreadable, reference.Ref)
		}
		if err := gitobject.ValidateOID(listed.ObjectName, objectFormat); err != nil {
			return nil, nil, errors.Join(
				ownedref.ErrRefUnreadable,
				fmt.Errorf("expected Git ref %q has invalid object name: %w", reference.Ref, err),
			)
		}
		if !strings.EqualFold(listed.ObjectName, reference.ExpectedOID) {
			return nil, nil, errors.Join(
				ownedref.ErrRefConflict,
				fmt.Errorf("expected Git ref %q points at %s, want %s", reference.Ref, listed.ObjectName, reference.ExpectedOID),
			)
		}
		deletions = append(deletions, reference)
	}
	return deletions, missing, nil
}

func Transaction(refs []forgetrecord.ForgetRef) []byte {
	transaction := make([]byte, 0, len(refs)*96+16)
	transaction = append(transaction, "start\x00"...)
	for _, reference := range refs {
		transaction = append(transaction, "delete "...)
		transaction = append(transaction, reference.Ref...)
		transaction = append(transaction, 0)
		transaction = append(transaction, reference.ExpectedOID...)
		transaction = append(transaction, 0)
	}
	transaction = append(transaction, "prepare\x00commit\x00"...)
	return transaction
}
