package menu

import (
	"strconv"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestSelectModelBatchedMultiDigitKeyRunes(t *testing.T) {
	labels := make([]string, 12)
	for i := range labels {
		labels[i] = "Item " + strconv.Itoa(i+1)
	}
	t.Run("batched 12 jumps to twelfth item", func(t *testing.T) {
		m := selectModel{prompt: "Pick", labels: labels}
		next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("12")})
		testassert.Nil(t, cmd, "digit input must not quit")
		got := next.(selectModel)
		testassert.Eq(t, got.index, 11, "index after batched 12")
		testassert.Eq(t, got.digitBuffer, "12", "digitBuffer")
		final, quitCmd := got.Update(tea.KeyMsg{Type: tea.KeyEnter})
		testassert.NotNil(t, quitCmd, "enter must quit")
		testassert.True(t, final.(selectModel).done && final.(selectModel).index == 11, "confirmed index")
	})
	t.Run("batched overflow falls back to trailing digit", func(t *testing.T) {
		m := selectModel{prompt: "Pick", labels: labels}
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("25")})
		got := next.(selectModel)
		testassert.Eq(t, got.index, 4, "index after batched 25 on 12 items")
		testassert.Eq(t, got.digitBuffer, "5", "digitBuffer")
	})
	t.Run("batched navigation runes apply in order", func(t *testing.T) {
		m := selectModel{prompt: "Pick", labels: labels}
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("jjk")})
		testassert.Eq(t, next.(selectModel).index, 1, "index after jjk")
	})
}
