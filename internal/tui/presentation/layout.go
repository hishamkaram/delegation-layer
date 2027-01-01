// Package presentation renders workbench values without observing or mutating
// application state. The TUI model owns selection and viewport offsets.
package presentation

import (
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/table"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

const (
	minimumSplitHeight = 20
	panelBorderWidth   = 2
	panelBorderHeight  = 2
	panelDividerWidth  = 1
)

// The narrowest pane beside the list that is still readable.
const (
	DetailsWidth      = 44
	ConversationWidth = 62
)

// TooSmall reports a terminal that cannot show anything useful.
func TooSmall(width, height int) bool { return width < 38 || height < 12 }

// Layout is one geometry calculation shared by rendering and viewport sizing.
type Layout struct {
	BodyHeight, ListWidth, DetailWidth int
	FrameHeight, ContentWidth          int
	Split                              bool
}

// Measure reserves actual chrome heights before allocating the content panes.
// side is the narrowest pane that is worth showing beside the whole list.
func Measure(width, height, headerRows, footerRows int, columns []ui.Column, side int) Layout {
	result := Layout{
		FrameHeight:  max(0, height-max(0, headerRows)-max(0, footerRows)),
		ContentWidth: max(0, width-panelBorderWidth),
	}
	result.BodyHeight = max(0, result.FrameHeight-panelBorderHeight)
	result.ListWidth = result.ContentWidth
	natural, valid := table.NaturalWidth(columns)
	if !valid || result.ContentWidth < natural+panelDividerWidth+side || height < minimumSplitHeight {
		return result
	}
	result.Split = true
	result.ListWidth = natural
	result.DetailWidth = result.ContentWidth - natural - panelDividerWidth
	return result
}
