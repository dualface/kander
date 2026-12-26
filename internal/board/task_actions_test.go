package board

import (
	"slices"
	"testing"
)

func TestAvailableTaskActions(t *testing.T) {
	cases := []struct {
		state, window string
		blocked       bool
		want          []string
	}{
		{"backlog", "", false, []string{"start", "pick", "archive", "trash"}},
		{"backlog", "", true, []string{"talk", "pick", "archive", "trash"}},
		{"todo", "", false, []string{"start", "backlog", "archive", "trash"}},
		{"todo", "w", true, []string{"start", "backlog", "archive", "trash", "focus"}},
		{"done", "", false, []string{"archive"}},
		{"working", " ", false, nil},
		{"working", "herdr-core:t8", false, []string{"focus"}},
		{"archived", "", false, nil},
	}
	for _, c := range cases {
		if got := AvailableTaskActions(c.state, c.window, c.blocked); !slices.Equal(got, c.want) {
			t.Errorf("AvailableTaskActions(%q, %q, %t) = %v, want %v", c.state, c.window, c.blocked, got, c.want)
		}
	}
}
