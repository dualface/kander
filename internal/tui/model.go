package tui

import "slices"

type BoardModel struct {
	Cursor          string
	Stale           bool
	Single          bool
	Tasks           []Task
	Query           string
	ShowArchived    bool
	ColumnIndex     int
	ColumnOffset    int
	SelectedIDs     map[string]string
	SelectedIndexes map[string]int
	Scrolls         map[string]int
	Collapsed       map[string]bool
	HeaderFocus     map[string]string
	GeneratedAt     string
	ContentKey      string
	RefreshError    string
	DetailError     string
}

func newBoardModel(single bool) *BoardModel {
	m := &BoardModel{
		Single:          single,
		SelectedIDs:     map[string]string{},
		SelectedIndexes: map[string]int{},
		Scrolls:         map[string]int{},
		Collapsed:       map[string]bool{},
		HeaderFocus:     map[string]string{},
	}
	for _, state := range allStates {
		m.SelectedIDs[state], m.SelectedIndexes[state], m.Scrolls[state], m.HeaderFocus[state] = "", 0, 0, ""
	}
	return m
}

func (m *BoardModel) Error() string {
	if m.RefreshError != "" {
		return m.RefreshError
	}
	return m.DetailError
}

func (m *BoardModel) States() []string {
	if m.ShowArchived {
		return slices.Clone(allStates)
	}
	if slices.ContainsFunc(m.Tasks, func(task Task) bool { return task.State == "handed_off" }) {
		return slices.Insert(slices.Clone(activeStates), 3, "handed_off")
	}
	return slices.Clone(activeStates)
}

func (m *BoardModel) CurrentState() string {
	states := m.States()
	if m.ColumnIndex < 0 || m.ColumnIndex >= len(states) {
		return states[0]
	}
	return states[m.ColumnIndex]
}

func (m *BoardModel) SetBoard(payload BoardPayload) bool {
	m.Cursor = payload.Cursor
	parsed := make([]Task, 0, len(payload.Tasks))
	for _, task := range payload.Tasks {
		if knownState(task.State) {
			parsed = append(parsed, task)
		}
	}
	nextKey := boardContentKey(parsed)
	errorCleared := m.RefreshError != "" || m.Stale != payload.Stale
	m.Stale, m.GeneratedAt, m.RefreshError = payload.Stale, payload.GeneratedAt, ""
	if nextKey == m.ContentKey {
		return errorCleared
	}
	m.Tasks, m.ContentKey = parsed, nextKey
	m.Normalize()
	return true
}

func (m *BoardModel) TasksFor(state string) []Task {
	var out []Task
	for _, task := range m.Tasks {
		if task.State == state && taskMatches(task, m.Query) {
			out = append(out, task)
		}
	}
	return clusterColumnTasks(out)
}

func clusterColumnTasks(tasks []Task) []Task {
	if len(tasks) < 2 {
		return tasks
	}
	counts := map[string]int{}
	for _, task := range tasks {
		if task.TaskGroup != "" {
			counts[task.TaskGroup]++
		}
	}
	emitted := make([]bool, len(tasks))
	out := make([]Task, 0, len(tasks))
	for i, task := range tasks {
		if emitted[i] {
			continue
		}
		if group := task.TaskGroup; group != "" && counts[group] >= 2 {
			for j := i; j < len(tasks); j++ {
				if tasks[j].TaskGroup == group {
					out = append(out, tasks[j])
					emitted[j] = true
				}
			}
			continue
		}
		out = append(out, task)
		emitted[i] = true
	}
	return out
}

func (m *BoardModel) Normalize() {
	states := m.States()
	m.ColumnIndex = min(max(m.ColumnIndex, 0), len(states)-1)
	m.ColumnOffset = min(max(m.ColumnOffset, 0), m.ColumnIndex)
	for _, state := range allStates {
		lines := columnRows(m, state)
		m.ensureColumnFocus(state, lines)
		m.Scrolls[state] = min(max(m.Scrolls[state], 0), max(0, len(lines)-1))
	}
}

func (m *BoardModel) MoveColumn(delta int) {
	if n := len(m.States()); n > 0 {
		m.ColumnIndex = ((m.ColumnIndex+delta)%n + n) % n
	}
}

func (m *BoardModel) FocusState(state string) bool {
	if i := slices.Index(m.States(), state); i >= 0 {
		m.ColumnIndex = i
		return true
	}
	return false
}

func (m *BoardModel) SelectTaskIndex(state string, index int) bool {
	if !m.FocusState(state) {
		return false
	}
	tasks := m.TasksFor(state)
	if len(tasks) == 0 {
		return false
	}
	index = min(max(index, 0), len(tasks)-1)
	if m.HeaderFocus == nil {
		m.HeaderFocus = map[string]string{}
	}
	m.HeaderFocus[state], m.SelectedIDs[state], m.SelectedIndexes[state] = "", tasks[index].TaskID, index
	return true
}

func (m *BoardModel) EnsureColumnVisible(visibleCount int) {
	states := m.States()
	visibleCount = min(max(visibleCount, 1), len(states))
	if m.ColumnIndex < m.ColumnOffset {
		m.ColumnOffset = m.ColumnIndex
	} else if m.ColumnIndex >= m.ColumnOffset+visibleCount {
		m.ColumnOffset = m.ColumnIndex - visibleCount + 1
	}
	m.ColumnOffset = min(max(m.ColumnOffset, 0), max(0, len(states)-visibleCount))
}

func (m *BoardModel) VisibleStates(visibleCount int) []string {
	m.EnsureColumnVisible(visibleCount)
	states := m.States()
	if m.ColumnOffset < 0 || m.ColumnOffset > len(states) {
		return nil
	}
	return slices.Clone(states[m.ColumnOffset:min(m.ColumnOffset+visibleCount, len(states))])
}

func (m *BoardModel) MoveTask(delta int) {
	state := m.CurrentState()
	lines := columnRows(m, state)
	stops := focusStops(lines)
	if len(stops) == 0 {
		m.SelectedIDs[state] = ""
		if m.HeaderFocus != nil {
			m.HeaderFocus[state] = ""
		}
		return
	}
	m.ensureColumnFocus(state, lines)
	m.applyFocusStop(state, stops[min(max(m.focusStopIndex(state, stops)+delta, 0), len(stops)-1)])
}

func (m *BoardModel) SelectedTask() *Task {
	state := m.CurrentState()
	if m.focusedHeaderGroup(state) != "" {
		return nil
	}
	tasks := m.TasksFor(state)
	if i := slices.IndexFunc(tasks, func(t Task) bool { return t.TaskID == m.SelectedIDs[state] }); i >= 0 {
		task := tasks[i]
		return &task
	}
	return nil
}

func (m *BoardModel) ToggleArchived() {
	current := m.CurrentState()
	m.ShowArchived = !m.ShowArchived
	states := m.States()
	if i := slices.Index(states, current); i >= 0 {
		m.ColumnIndex = i
	} else {
		m.ColumnIndex = len(states) - 1
	}
	m.Normalize()
}
