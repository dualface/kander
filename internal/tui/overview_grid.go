package tui

import "slices"

const (
	overviewCardMinWidth = 32
	overviewCardHeight   = 4
	overviewSortRow      = 2
)

type overviewGridHeader struct {
	y      int
	pinned bool
	count  int
}

type overviewGridCard struct {
	projectIdx int
	row        int
	col        int
	x          int
	width      int
	y          int
	height     int
}

func (c overviewGridCard) end() int {
	return c.y + c.height - 1
}

type overviewGrid struct {
	cols        int
	pinnedCount int
	otherCount  int
	headers     []overviewGridHeader
	cards       []overviewGridCard
	cardRows    [][]int
	totalRows   int
}

func overviewGridColumns(width int) int {
	return max(1, (width+1)/(overviewCardMinWidth+1))
}

func buildOverviewGrid(projects []OverviewProject, prefs overviewPrefs, width int) overviewGrid {
	cols := overviewGridColumns(width)
	geom := columnGeometry(width, cols)
	pinnedCount := 0
	for _, proj := range projects {
		if prefs.isPinned(proj.ID) {
			pinnedCount++
		}
	}
	otherCount := len(projects) - pinnedCount

	grid := overviewGrid{
		cols:        cols,
		pinnedCount: pinnedCount,
		otherCount:  otherCount,
		cards:       make([]overviewGridCard, len(projects)),
	}
	if len(projects) == 0 {
		return grid
	}

	y := 0
	addSection := func(startIdx, count int, withHeader, isPinned bool) {
		if count <= 0 {
			return
		}
		if withHeader {
			grid.headers = append(grid.headers, overviewGridHeader{
				y:      y,
				pinned: isPinned,
				count:  count,
			})
			y++
		}
		for offset := 0; offset < count; offset += cols {
			rowIdx := len(grid.cardRows)
			endOffset := min(offset+cols, count)
			rowIndices := make([]int, 0, endOffset-offset)
			for c := 0; c < endOffset-offset; c++ {
				projIdx := startIdx + offset + c
				g := geom[c]
				grid.cards[projIdx] = overviewGridCard{
					projectIdx: projIdx,
					row:        rowIdx,
					col:        c,
					x:          g.X,
					width:      g.Width,
					y:          y,
					height:     overviewCardHeight,
				}
				rowIndices = append(rowIndices, projIdx)
			}
			grid.cardRows = append(grid.cardRows, rowIndices)
			y += overviewCardHeight
		}
	}

	if pinnedCount > 0 {
		addSection(0, pinnedCount, true, true)
		if otherCount > 0 {
			y++
			addSection(pinnedCount, otherCount, true, false)
		}
	} else {
		addSection(0, len(projects), false, false)
	}

	grid.totalRows = y
	return grid
}

func (g overviewGrid) moveVertical(selected, deltaRows int) int {
	if len(g.cards) == 0 || deltaRows == 0 {
		return selected
	}
	if selected < 0 || selected >= len(g.cards) {
		return 0
	}
	cur := g.cards[selected]
	targetRow := cur.row + deltaRows
	if targetRow < 0 || targetRow >= len(g.cardRows) {
		return selected
	}
	rowCards := g.cardRows[targetRow]
	if len(rowCards) == 0 {
		return selected
	}
	targetCol := min(cur.col, len(rowCards)-1)
	return rowCards[targetCol]
}

func (g overviewGrid) hitCard(x, contentRow int) int {
	for _, card := range g.cards {
		if contentRow >= card.y && contentRow <= card.end() && x >= card.x && x < card.x+card.width {
			return card.projectIdx
		}
	}
	return -1
}

func (g overviewGrid) visibleCardRange(scroll, bodyHeight int) (int, int, bool) {
	if len(g.cards) == 0 || bodyHeight <= 0 {
		return 0, 0, false
	}
	viewTop := scroll
	viewBottom := scroll + bodyHeight - 1
	first, last := -1, -1
	for i, card := range g.cards {
		if card.end() >= viewTop && card.y <= viewBottom {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return 0, 0, false
	}
	return first + 1, last + 1, true
}

func (g overviewGrid) headerAt(row int) (overviewGridHeader, bool) {
	idx := slices.IndexFunc(g.headers, func(h overviewGridHeader) bool { return h.y == row })
	if idx < 0 {
		return overviewGridHeader{}, false
	}
	return g.headers[idx], true
}
