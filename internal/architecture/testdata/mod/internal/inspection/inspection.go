// Package inspection exercises owner resolution through a type alias.
package inspection

import "example.test/fixture/internal/inspection/operation"

// Operation keeps the declaring package distinct from the caller's import.
type Operation = operation.Operation
