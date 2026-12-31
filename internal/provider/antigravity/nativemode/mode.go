// Package nativemode maps a task's permission and effort to what Antigravity
// understands. Print mode passes them as flags and ACP as session options.
package nativemode

import agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"

// ForPermission returns the Antigravity execution mode of a permission mode.
func ForPermission(mode string) string {
	if mode == agycontract.ModeReadOnly {
		return "plan"
	}
	return "accept-edits"
}

// ExplicitEffort reports whether a request names an effort of its own.
func ExplicitEffort(effort string) bool { return effort != "" && effort != "default" }
