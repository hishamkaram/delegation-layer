package ownedref

import (
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrUnownedRef reports a ref outside the Delegate-owned namespace.
	ErrUnownedRef = errors.New("git ref is outside the owned namespace")
	// ErrRefConflict reports an owned ref that already points at a different
	// object than the create-only publication expected.
	ErrRefConflict = errors.New("git ref conflicts with the expected object")
	// ErrRefUnreadable reports that an owned ref could not be classified safely.
	ErrRefUnreadable = errors.New("git ref is unreadable")
	// ErrHiddenOwnedRef reports an owned ref name the ref listing omitted that
	// nonetheless exists in Git ref storage: a symbolic ref, or any loose
	// entry at the name. It always accompanies ErrRefUnreadable.
	ErrHiddenOwnedRef = errors.New("an inventory-missing owned ref name exists in Git ref storage")
	// ErrGitAcceptsDanglingRef reports that the selected Git was observed, in a
	// disposable control repository whose cleanup succeeded, to accept a
	// dangling symbolic ref as absent with a clean, fully acknowledged result.
	// Bulk ref absence cannot be proven with that Git. It always accompanies
	// ErrRefUnreadable; a probe fault never carries it.
	ErrGitAcceptsDanglingRef = errors.New("native Git accepted a dangling symbolic ref as absent")
)

func ValidateOwnedRefPrefix(prefix string) error {
	if prefix == "refs/delegate/" {
		return nil
	}
	if !strings.HasSuffix(prefix, "/") {
		return fmt.Errorf("%w: ref deletion prefix must end with /", ErrUnownedRef)
	}
	base := strings.TrimSuffix(prefix, "/")
	if err := ValidateOwnedRef(base); err != nil {
		return err
	}
	return nil
}

func ValidateOwnedRef(ref string) error {
	if !strings.HasPrefix(ref, "refs/delegate/") || len(ref) <= len("refs/delegate/") {
		return fmt.Errorf("%w: %q", ErrUnownedRef, ref)
	}
	if invalidOwnedRefCharacters(ref) || invalidOwnedRefSyntax(ref) || invalidOwnedRefComponents(ref) {
		return fmt.Errorf("%w: invalid ref name %q", ErrUnownedRef, ref)
	}
	return nil
}

func invalidOwnedRefCharacters(ref string) bool {
	for _, character := range ref {
		if character <= 0x20 || character == 0x7f {
			return true
		}
	}
	return false
}

func invalidOwnedRefSyntax(ref string) bool {
	return strings.ContainsAny(ref, "~^:?*[\\") || strings.Contains(ref, "..") || strings.Contains(ref, "@{") || strings.HasSuffix(ref, "/") || strings.Contains(ref, "//")
}

func invalidOwnedRefComponents(ref string) bool {
	for _, component := range strings.Split(ref, "/") {
		if component == "" || component == "." || component == ".." || strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") || strings.HasSuffix(component, ".") {
			return true
		}
	}
	return false
}
