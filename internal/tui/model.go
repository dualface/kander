package tui

import "slices"

type BoardModel struct {
	Cursor          string
	Stale           bool
	Single          bool
	AllowedStates   []string
	Tasks           []Task
	Query           string
	ShowArchived    bool
	ColumnIndex     int
	ColumnOffset    int
	focusedState    string
	SelectedIDs     map[string]string
	SelectedIndexes map[string]int
	Scrolls         map[string]int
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
	}
	for _, state := range allStates {
		m.SelectedIDs[state], m.SelectedIndexes[state], m.Scrolls[state] = "", 0, 0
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
	if m.AllowedStates != nil {
		return slices.Clone(m.AllowedStates)
	}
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
	if len(states) == 0 {
		return ""
	}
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
	return out
}

func (m *BoardModel) Normalize() {
	states := m.States()
	if len(states) == 0 {
		m.ColumnIndex = 0
		m.ColumnOffset = 0
	} else {
		m.ColumnIndex = min(max(m.ColumnIndex, 0), len(states)-1)
		m.ColumnOffset = min(max(m.ColumnOffset, 0), m.ColumnIndex)
	}
	for _, state := range allStates {
		tasks := m.TasksFor(state)
		m.ensureColumnFocus(state, tasks)
		m.Scrolls[state] = min(max(m.Scrolls[state], 0), max(0, columnTotalRows(tasks)-1))
	}
}

func (m *BoardModel) MoveColumn(delta int) {
	if n := len(m.States()); n > 0 {
		m.ColumnIndex = ((m.ColumnIndex+delta)%n + n) % n
		m.focusedState = ""
	}
}

func (m *BoardModel) FocusState(state string) bool {
	if i := slices.Index(m.States(), state); i >= 0 {
		m.ColumnIndex = i
		m.focusedState = ""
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
	m.SelectedIDs[state], m.SelectedIndexes[state] = tasks[index].TaskID, index
	return true
}

func (m *BoardModel) selectTaskByID(taskID, preferredState string) bool {
	if m == nil || taskID == "" {
		return false
	}
	if preferredState != "" {
		if idx := slices.IndexFunc(m.TasksFor(preferredState), func(task Task) bool { return task.TaskID == taskID }); idx >= 0 {
			return m.SelectTaskIndex(preferredState, idx)
		}
	}
	for _, st := range m.States() {
		if idx := slices.IndexFunc(m.TasksFor(st), func(task Task) bool { return task.TaskID == taskID }); idx >= 0 {
			return m.SelectTaskIndex(st, idx)
		}
	}
	return false
}

func (m *BoardModel) EnsureColumnVisible(visibleCount int) {
	states := m.States()
	if len(states) == 0 {
		m.ColumnOffset = 0
		return
	}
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
	m.ensureColumnFocus(state, m.TasksFor(state))
	m.SelectTaskIndex(state, m.SelectedIndexes[state]+delta)
}

func (m *BoardModel) SelectedTask() *Task {
	state := m.CurrentState()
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
	m.focusedState = ""
	states := m.States()
	if i := slices.Index(states, current); i >= 0 {
		m.ColumnIndex = i
	} else {
		m.ColumnIndex = len(states) - 1
	}
	m.Normalize()
}
