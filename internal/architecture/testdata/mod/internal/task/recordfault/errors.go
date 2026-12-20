// Package recordfault holds the fixture identity verdict.
package recordfault

import "example.test/fixture/internal/task/prooferr"

var ErrIdentityMismatch = prooferr.Verdict{Message: "identity mismatch"}
