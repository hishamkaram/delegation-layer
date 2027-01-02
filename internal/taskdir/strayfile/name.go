// Package strayfile recognizes files that another program, such as macOS
// Finder, left in a folder that Delegate owns. Delegate skips them: it never
// reads, changes or deletes them.
package strayfile

import "strings"

const (
	// companionPrefix starts the file that macOS writes beside another file to
	// keep its metadata on volumes that cannot store it.
	companionPrefix = "._"
	recordIDSize    = 32
)

// ForeignName reports whether Delegate can never have written name in a folder
// of records, not even as a damaged or renamed record. It accepts only a dot
// name whose rest has an underscore and no further dot or hyphen, such as
// .DS_Store: record names have no underscore. A run of 32 hexadecimal
// characters could be an identity, so such a name stays a possible record.
//
// The name alone is not enough to skip an entry; Foreign also checks its type.
func ForeignName(name string) bool {
	rest, hidden := strings.CutPrefix(strings.TrimPrefix(name, companionPrefix), ".")
	return hidden && strings.Contains(rest, "_") && !strings.ContainsAny(rest, ".-") && !holdsIdentity(rest)
}

func holdsIdentity(name string) bool {
	run := 0
	for _, character := range []byte(name) {
		if !hexadecimal(character) {
			run = 0
			continue
		}
		if run++; run == recordIDSize {
			return true
		}
	}
	return false
}

func hexadecimal(character byte) bool {
	return '0' <= character && character <= '9' || 'a' <= character && character <= 'f' || 'A' <= character && character <= 'F'
}
