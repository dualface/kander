package server

import "testing"

func ScheduleHistory(t *testing.T) (string, string) {
	t.Helper()
	source := v1Board(t)
	return source, addClosedCard(t, source, "done", "history", false)
}
