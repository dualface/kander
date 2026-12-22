package remote

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

type briefTask struct {
	api.Task
	Text   *struct{}         `json:"text,omitempty"`
	Header map[string]string `json:"header"`
}

type cardSection struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

type sectionsResult struct {
	TaskID   string        `json:"task_id"`
	State    string        `json:"state"`
	Revision uint64        `json:"revision"`
	Sections []cardSection `json:"sections"`
}

func NewShowCommand() *cobra.Command {
	var document string
	var brief bool
	var sections []string
	c := command.RequireProject(&cobra.Command{
		Use:  "show <task-id>",
		Args: command.Args(1, 1),
	})
	c.PreRunE = func(*cobra.Command, []string) error {
		return command.Exclusive(c, "brief", "section", "document")
	}
	c.RunE = func(_ *cobra.Command, args []string) error {
		if c.Flags().Changed("document") {
			return runShowDocument(args[0], document)
		}
		return runShow(args[0], brief, sections)
	}
	command.Once(c.Flags(), &document, "document", "")
	c.Flags().BoolVar(&brief, "brief", false, "")
	c.Flags().StringArrayVar(&sections, "section", nil, "")
	return c
}

func runShowDocument(task, document string) error {
	return withOperationSession(func(ctx context.Context, s *Session) error {
		d, err := s.Project.Document(ctx, task, document)
		if err != nil {
			return fail(err)
		}
		if command.JSON() {
			return emitResult(d)
		}
		io.WriteString(stdout, d.Text)
		return nil
	})
}

func runShow(task string, brief bool, sections []string) error {
	return withOperationSession(func(ctx context.Context, s *Session) error {
		t, err := s.Project.Show(ctx, task)
		if err != nil {
			return fail(err)
		}
		if len(sections) > 0 {
			return showSections(t, sections)
		}
		if command.JSON() {
			if brief {
				return emitResult(briefTask{Task: t, Header: headerFields(t.Text)})
			}
			return emitResult(t)
		}
		fmt.Fprintln(stdout, config.Text("board.show_location", t.State, location(s, t.TaskID)))
		if brief {
			fmt.Fprintln(stdout, config.Text("remote.show_revision", t.Revision))
		}
		if t.Claim != nil {
			fmt.Fprintln(stdout, config.Text("remote.claim_line", t.Claim.Owner, t.Claim.ClientID, t.Claim.Generation, t.Claim.Status, t.Claim.ExpiresAt.Local().Format(time.DateTime)))
		}
		if t.Flow != nil {
			fmt.Fprintln(stdout, FlowText(t.Flow))
		}
		fmt.Fprintln(stdout)
		if brief {
			fmt.Fprintln(stdout, strings.TrimSpace(board.CardHeader(t.Text)))
			return nil
		}
		io.WriteString(stdout, t.Text)
		return nil
	})
}

func showSections(t api.Task, names []string) error {
	all := cardSections(t.Text)
	var picked []cardSection
	var missing []string
	for _, name := range names {
		found := false
		for _, section := range all {
			if section.Name == name {
				picked, found = append(picked, section), true
			}
		}
		if !found {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		var existing []string
		for _, section := range all {
			existing = append(existing, section.Name)
		}
		return fail(command.Coded("section_not_found", fmt.Errorf("%s", config.Text("remote.show_section_missing", command.Escape(strings.Join(missing, ", ")), strings.Join(slices.Compact(existing), ", ")))))
	}
	if command.JSON() {
		return emitResult(sectionsResult{TaskID: t.TaskID, State: t.State, Revision: t.Revision, Sections: picked})
	}
	for i, section := range picked {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintln(stdout, section.Text)
	}
	return nil
}

func headerFields(text string) map[string]string {
	fields := map[string]string{}
	for line := range strings.Lines(board.CardHeader(text)) {
		entry, ok := strings.CutPrefix(line, "- ")
		if !ok {
			continue
		}
		if name, value, ok := strings.Cut(entry, ":"); ok {
			fields[name] = strings.TrimSpace(value)
		}
	}
	return fields
}

func cardSections(text string) []cardSection {
	var sections []cardSection
	var body strings.Builder
	flush := func() {
		if len(sections) > 0 {
			sections[len(sections)-1].Text = strings.TrimSpace(body.String())
		}
		body.Reset()
	}
	fence := ""
	for line := range strings.Lines(text) {
		trimmed := strings.TrimSpace(line)
		switch {
		case fence != "":
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
		case strings.HasPrefix(trimmed, "```"), strings.HasPrefix(trimmed, "~~~"):
			fence = trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed, trimmed[:1]))]
		default:
			if name, ok := strings.CutPrefix(line, "## "); ok {
				flush()
				sections = append(sections, cardSection{Name: strings.TrimSpace(name)})
			}
		}
		body.WriteString(line)
	}
	flush()
	return sections
}
