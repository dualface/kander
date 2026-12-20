package tui

func visibleColumnCount(width, total int, single bool, desired, minWidth int) int {
	if single || total <= 1 {
		return 1
	}
	count := clampColumns(desired)
	minWidth = clampMinColumnWidth(minWidth)
	if fit := (width + 1) / (minWidth + 1); count > fit {
		count = fit
	}
	if count > total {
		count = total
	}
	if count < 1 {
		count = 1
	}
	return count
}

type columnGeom struct {
	X, Width     int
	HasSeparator bool
}

func columnGeometry(width, count int) []columnGeom {
	if count < 1 {
		count = 1
	}
	separators := count - 1
	usable := width - separators
	if usable < 0 {
		usable = 0
	}
	layout := make([]columnGeom, 0, count)
	cursor := 0
	for index := 0; index < count; index++ {
		start := index * usable / count
		end := (index + 1) * usable / count
		colWidth := end - start
		hasSep := index < separators
		layout = append(layout, columnGeom{X: cursor, Width: colWidth, HasSeparator: hasSep})
		extra := 0
		if hasSep {
			extra = 1
		}
		cursor += colWidth + extra
	}
	return layout
}

func effectiveDesiredColumns(total, desired int) int {
	if total < 1 {
		return 1
	}
	return min(clampColumns(desired), total)
}

func columnBodyLines(model *BoardModel, state string) int {
	return max(1, len(model.TasksFor(state))*cardHeight-1)
}

func panelMinimumHeight(model *BoardModel, state string, skipTop bool) int {
	height := columnBodyLines(model, state) + 1
	if !skipTop {
		height++
	}
	return height
}

func stackedPanelHeights(minimums []int, total int) []int {
	heights := append([]int(nil), minimums...)
	if len(heights) == 0 {
		return heights
	}
	if len(heights) == 1 {
		heights[0] = total
		return heights
	}
	leftover := total
	for _, height := range heights {
		leftover -= height
	}
	share, remainder := leftover/len(heights), leftover%len(heights)
	for index := range heights {
		heights[index] += share
		if index >= len(heights)-remainder {
			heights[index]++
		}
	}
	return heights
}
