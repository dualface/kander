package tui

import "slices"

func (m *BoardModel) ensureColumnFocus(state string, tasks []Task) {
	if len(tasks) == 0 {
		m.SelectedIDs[state] = ""
		return
	}
	index := slices.IndexFunc(tasks, func(task Task) bool { return task.TaskID == m.SelectedIDs[state] })
	if index < 0 {
		index = m.SelectedIndexes[state]
		if index < 0 || index >= len(tasks) {
			index = 0
		}
		m.SelectedIDs[state] = tasks[index].TaskID
	}
	m.SelectedIndexes[state] = index
}

func (m *BoardModel) MoveFocusEdge(last bool) {
	state := m.CurrentState()
	index := 0
	if last {
		index = len(m.TasksFor(state)) - 1
	}
	if !m.SelectTaskIndex(state, index) {
		m.SelectedIDs[state] = ""
	}
}

func cardLineCount(task Task) int {
	if cardHasStatusLine(task) {
		return 4
	}
	return 3
}

func cardStartRow(tasks []Task, index int) int {
	limit := min(max(index, 0), len(tasks))
	row := 0
	for i := range limit {
		row += cardLineCount(tasks[i]) + 1
	}
	return row
}

func columnTotalRows(tasks []Task) int {
	if len(tasks) == 0 {
		return 0
	}
	total := 0
	for _, task := range tasks {
		total += cardLineCount(task) + 1
	}
	return total - 1
}

func cardRowAt(tasks []Task, row int) (int, int, bool) {
	if row < 0 {
		return 0, 0, false
	}
	cursor := 0
	for i, task := range tasks {
		height := cardLineCount(task)
		if row < cursor+height {
			return i, row - cursor, true
		}
		if row == cursor+height {
			return 0, 0, false
		}
		cursor += height + 1
	}
	return 0, 0, false
}

func pageStep(tasks []Task, current, direction, body int) int {
	dir := 1
	if direction < 0 {
		dir = -1
	}
	used, count := 0, 0
	for i := current; i >= 0 && i < len(tasks); i += dir {
		slot := cardLineCount(tasks[i]) + 1
		if used+slot > body {
			break
		}
		used += slot
		count++
	}
	return max(1, count)
}

func columnWindow(m *BoardModel, state string, bodyHeight int) ([]Task, int) {
	tasks := m.TasksFor(state)
	m.ensureColumnFocus(state, tasks)
	scroll := 0
	if len(tasks) > 0 {
		selected := m.SelectedIndexes[state]
		start := cardStartRow(tasks, selected)
		height := cardLineCount(tasks[selected])
		scroll = start
		if bodyHeight >= height {
			scroll = max(0, min(start, m.Scrolls[state]))
			scroll = max(scroll, start+height-bodyHeight)
			scroll = min(scroll, max(0, columnTotalRows(tasks)-bodyHeight))
		}
	}
	m.Scrolls[state] = scroll
	return tasks, scroll
}

func (a *App) pageFocus(direction int) {
	if direction == 0 || a == nil || a.Model == nil {
		return
	}
	state := a.Model.CurrentState()
	body := a.boardBodyHeight()
	for _, panel := range a.visibleColumnLayout() {
		if panel.State == state {
			body = panel.BodyHeight
			break
		}
	}
	tasks := a.Model.TasksFor(state)
	if len(tasks) == 0 {
		return
	}
	a.Model.ensureColumnFocus(state, tasks)
	current := a.Model.SelectedIndexes[state]
	next := min(max(0, current+direction*pageStep(tasks, current, direction, body)), len(tasks)-1)
	a.Model.SelectTaskIndex(state, next)
	scroll := a.Model.Scrolls[state] + cardStartRow(tasks, next) - cardStartRow(tasks, current)
	a.Model.Scrolls[state] = max(0, min(scroll, columnTotalRows(tasks)-max(body, 1)))
}
