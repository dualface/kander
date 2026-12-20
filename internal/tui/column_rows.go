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

func columnWindow(m *BoardModel, state string, bodyHeight int) ([]Task, int) {
	tasks := m.TasksFor(state)
	m.ensureColumnFocus(state, tasks)
	scroll := 0
	if len(tasks) > 0 {
		start := m.SelectedIndexes[state] * cardHeight
		scroll = start
		if bodyHeight >= cardHeight-1 {
			scroll = max(0, min(start, m.Scrolls[state]))
			scroll = max(scroll, start+cardHeight-1-bodyHeight)
			scroll = min(scroll, max(0, len(tasks)*cardHeight-1-bodyHeight))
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
	next := min(max(0, current+direction*max(1, body/cardHeight)), len(tasks)-1)
	a.Model.SelectTaskIndex(state, next)
	scroll := a.Model.Scrolls[state] + (next-current)*cardHeight
	a.Model.Scrolls[state] = max(0, min(scroll, len(tasks)*cardHeight-1-max(body, 1)))
}
