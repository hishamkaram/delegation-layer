// Package retentionpath defines the store-relative locations of retired tasks.
package retentionpath

import (
	"path"
	"path/filepath"
)

// Task retention owns three root-level names. Retirement records live outside
// tasks/ so an absent task directory is classified only through a record, and
// trash lives outside tasks/ so no task scan ever enumerates a removed tree.
const (
	Directory = ".retention"
	IDs       = "ids"
	Trash     = "trash"
)

func Records(root string) string { return filepath.Join(root, Directory, IDs) }

func Filename(id string) string { return id + ".json" }

func Record(root, id string) string { return filepath.Join(root, Directory, IDs, Filename(id)) }

func Removed(root string) string { return filepath.Join(root, Directory, Trash) }

func Entry(root, id string) string { return filepath.Join(root, Directory, Trash, id) }

// Logical returns the slash-separated path consumed by logical size accounting.
func Logical(id string) string { return path.Join(Directory, Trash, id) }
