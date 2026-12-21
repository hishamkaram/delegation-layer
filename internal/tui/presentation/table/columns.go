package table

import (
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/style"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

const (
	columnGap           = 2
	frozenOverflowWidth = 12
)

func NaturalWidth(columns []ui.Column) (int, bool) {
	if len(columns) == 0 {
		return 0, false
	}
	width := style.SelectionWidth + columnGap*(len(columns)-1)
	for _, column := range columns {
		if column.Width <= 0 {
			return 0, false
		}
		width += column.Width
	}
	return width, true
}

// ClampOffset normalizes the model-owned index among the non-ID columns.
func ClampOffset(columns []ui.Column, width, offset int) int {
	natural, valid := NaturalWidth(columns)
	if !valid || width >= natural || len(columns) < 2 {
		return 0
	}
	return min(max(0, offset), len(columns)-2)
}

type visibleColumn struct{ index, width int }

func visibleColumns(columns []ui.Column, width, offset int) []visibleColumn {
	natural, valid := NaturalWidth(columns)
	if !valid || width <= 0 {
		return nil
	}
	if width >= natural {
		visible := make([]visibleColumn, len(columns))
		for i, column := range columns {
			visible[i] = visibleColumn{index: i, width: column.Width}
		}
		return visible
	}
	idWidth := min(columns[0].Width, frozenOverflowWidth, max(0, width-style.SelectionWidth))
	visible := []visibleColumn{{index: 0, width: idWidth}}
	used := style.SelectionWidth + idWidth
	for i := ClampOffset(columns, width, offset) + 1; i < len(columns); i++ {
		if used+columnGap+columns[i].Width > width {
			break
		}
		visible = append(visible, visibleColumn{index: i, width: columns[i].Width})
		used += columnGap + columns[i].Width
	}
	return visible
}
