package menu

import (
	"bufio"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/term"

	"github.com/dualface/kander/v2/internal/config"
)

var (
	errMenuCancelled = errors.New("menu cancelled")
	errMenuEnded     = errors.New("menu ended")
	errInputEnded    = errors.New("input ended")
)

type choice = Choice

func isTerminal(f *os.File) bool {
	return f != nil && term.IsTerminal(int(f.Fd()))
}

func stdinStderrTTY() bool {
	return isTerminal(os.Stdin) && isTerminal(os.Stderr)
}

func cursesMenuAvailable() bool {
	return !isWindowsOS() && stdinStderrTTY()
}

func digitTarget(buffer string, count int) int {
	if buffer == "" {
		return -1
	}
	number, err := strconv.Atoi(buffer)
	if err != nil || number < 1 || number > count {
		return -1
	}
	return number - 1
}

func digitPrefixPossible(buffer string, count int) bool {
	for index := 1; index <= count; index++ {
		if strings.HasPrefix(strconv.Itoa(index), buffer) {
			return true
		}
	}
	return false
}

func choiceLabels(choices []choice, defaultValue string) []string {
	labels := make([]string, 0, len(choices))
	for _, item := range choices {
		suffix := ""
		if item.Value == defaultValue {
			suffix = config.Text("menu.current")
		}
		labels = append(labels, item.Label+suffix)
	}
	return labels
}

type eofFile struct {
	*os.File
}

func (f *eofFile) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	if n == 0 && errors.Is(err, io.EOF) {
		return 0, errMenuEnded
	}
	return n, err
}

type selectModel struct {
	prompt      string
	labels      []string
	footer      string
	index       int
	digitBuffer string
	allowCancel bool
	done        bool
	cancelled   bool
	ended       bool
}

func (m selectModel) Init() tea.Cmd { return nil }

func (m selectModel) applyDigit(d rune) selectModel {
	s := string(d)
	candidate := m.digitBuffer + s
	if target := digitTarget(candidate, len(m.labels)); target >= 0 {
		m.digitBuffer = candidate
		m.index = target
	} else if digitPrefixPossible(candidate, len(m.labels)) {
		m.digitBuffer = candidate
	} else if single := digitTarget(s, len(m.labels)); single >= 0 {
		m.digitBuffer = s
		m.index = single
	} else {
		m.digitBuffer = ""
	}
	return m
}

func (m selectModel) step(delta int) selectModel {
	m.index = (m.index + delta + len(m.labels)) % len(m.labels)
	m.digitBuffer = ""
	return m
}

func (m selectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	if key.Type == tea.KeyRunes && !key.Alt {
		for _, r := range key.Runes {
			switch {
			case r >= '0' && r <= '9':
				m = m.applyDigit(r)
			case r == 'k' || r == 'K':
				m = m.step(-1)
			case r == 'j' || r == 'J':
				m = m.step(1)
			case (r == 'q' || r == 'Q') && m.allowCancel:
				m.cancelled = true
				return m, tea.Quit
			}
		}
		return m, nil
	}
	switch key.String() {
	case "enter", "ctrl+j":
		m.done = true
		return m, tea.Quit
	case "ctrl+c", "ctrl+d":
		m.ended = true
		return m, tea.Quit
	case "esc":
		if m.allowCancel {
			m.cancelled = true
			return m, tea.Quit
		}
	case "up":
		m = m.step(-1)
	case "down":
		m = m.step(1)
	}
	return m, nil
}

func (m selectModel) View() string {
	if m.done || m.cancelled || m.ended {
		return ""
	}
	var b strings.Builder
	b.WriteByte('\n')
	b.WriteString(m.prompt)
	b.WriteString("\n\n")
	for i, label := range m.labels {
		if i == m.index {
			b.WriteString("\033[7m > " + label + "\033[0m\n")
		} else {
			b.WriteString("   " + label + "\n")
		}
	}
	b.WriteString("\n\033[2m" + m.footer + "\033[0m\n")
	return b.String()
}

func selectIndex(prompt string, labels []string, defaultIndex int, footer string, allowCancel bool) (int, error) {
	if len(labels) == 0 || !cursesMenuAvailable() {
		return 0, errMenuEnded
	}
	index := min(max(defaultIndex, 0), len(labels)-1)
	model := selectModel{
		prompt:      prompt,
		labels:      labels,
		footer:      footer,
		index:       index,
		allowCancel: allowCancel,
	}
	prog := tea.NewProgram(model, tea.WithInput(&eofFile{File: os.Stdin}), tea.WithOutput(os.Stderr))
	final, err := prog.Run()
	if err != nil {
		if errors.Is(err, errMenuEnded) || errors.Is(err, tea.ErrInterrupted) {
			return 0, errMenuEnded
		}
		return 0, err
	}
	out, ok := final.(selectModel)
	if !ok || out.ended {
		return 0, errMenuEnded
	}
	if out.cancelled {
		return 0, errMenuCancelled
	}
	return out.index, nil
}

func askChoice(prompt string, choices []choice, defaultValue string) (string, error) {
	if len(choices) == 0 {
		return "", errors.New(config.Text("menu.no_choices_available", prompt))
	}
	defaultIndex := slices.IndexFunc(choices, func(item choice) bool {
		return item.Value == defaultValue
	})
	if defaultIndex < 0 {
		defaultIndex = 0
		defaultValue = choices[0].Value
	}
	labels := choiceLabels(choices, defaultValue)
	if cursesMenuAvailable() {
		footer := config.Text("menu.jk_move_enter_confirm_digits_jump")
		index, err := selectIndex(prompt, labels, defaultIndex, footer, false)
		if err == nil {
			announceChoice(prompt, labels[index])
			return choices[index].Value, nil
		}
		if errors.Is(err, errMenuEnded) {
			return "", errInputEnded
		}
	}
	reader := bufio.NewReader(os.Stdin)
	for {
		os.Stderr.WriteString("\n" + color("1;36", prompt) + "\n")
		for i, label := range labels {
			os.Stderr.WriteString("  " + strconv.Itoa(i+1) + ". " + label + "\n")
		}
		os.Stderr.WriteString(config.Text(
			"menu.choose_1_or_press_enter_to_keep_the_current", strconv.Itoa(len(choices)),
		))
		answer, err := reader.ReadString('\n')
		if err != nil && answer == "" {
			return "", errInputEnded
		}
		answer = strings.TrimSpace(answer)
		if answer == "" {
			return defaultValue, nil
		}
		if n, convErr := strconv.Atoi(answer); convErr == nil && n >= 1 && n <= len(choices) {
			return choices[n-1].Value, nil
		}
		hint(config.Text("menu.invalid_input_choose_again"))
	}
}
