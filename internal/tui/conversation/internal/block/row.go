// Package block turns one entry of a conversation into the rows a person reads.
package block

import (
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/style"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

// Row is one line of safe text that fits the width it was made for.
type Row struct {
	Text    string
	Role    ui.DisplayRole
	Heading bool
}

// Draw adds the emphasis.
func (r Row) Draw() string {
	if r.Heading && r.Role == ui.RoleNeutral {
		return style.Accent(r.Text)
	}
	return style.Semantic(r.Text, r.Role)
}
