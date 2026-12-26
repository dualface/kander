package launch

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/terminal"
)

const renameCompletionBudget = 3 * time.Second

type sessionRename struct {
	command string
	config.RenameDelivery
}

func resolveSessionRename(agent config.AgentDefinition, blocked []config.PromptBlocked) sessionRename {
	if agent.RenameCommand == "" {
		return sessionRename{}
	}
	policy := config.RenameDelivery{Blocked: blocked}
	if agent.RenameDelivery != nil {
		policy = *agent.RenameDelivery
	}
	return sessionRename{command: agent.RenameCommand, RenameDelivery: policy}
}

func (plan LaunchPlan) renameObservable() bool {
	caps := plan.capabilities()
	if caps.ProgramStatus {
		return caps.Container && plan.programStatusApp != ""
	}
	return caps.Container && caps.AgentIdentity
}

func (plan LaunchPlan) renameMovesPrompt() bool {
	return plan.rename.command != "" && !plan.rename.AfterArgv &&
		plan.PromptDelivery.Mode != "pane" && plan.renameObservable()
}

func (plan LaunchPlan) usesPanePrompt() bool {
	return plan.PromptDelivery.Mode == "pane" || plan.renameMovesPrompt()
}

func sessionName(label string) string {
	var name strings.Builder
	dash := false
	for _, r := range label {
		switch {
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			continue
		case unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) || r == '_' || r == '.':
			if dash && name.Len() > 0 {
				name.WriteByte('-')
			}
			name.WriteRune(r)
			dash = false
		default:
			dash = true
		}
	}
	return name.String()
}

type renameProbe struct {
	plan     LaunchPlan
	outcome  LaunchOutcome
	blocked  []blockedRule
	complete *regexp.Regexp
	echo     *regexp.Regexp
	wrapped  bool
}

func newRenameProbe(plan LaunchPlan, outcome LaunchOutcome, name string) (renameProbe, error) {
	p := renameProbe{plan: plan, outcome: outcome}
	var err error
	p.blocked, err = compileBlockedRules(plan.rename.Blocked)
	if err != nil {
		return p, err
	}
	if match := plan.rename.Complete; match != "" {
		if pattern, ok := strings.CutPrefix(match, "regex:"); ok {
			match = strings.ReplaceAll(pattern, "{name}", regexp.QuoteMeta(name))
		} else {
			match = wrapTolerantPattern(strings.ReplaceAll(match, "{name}", name))
			p.wrapped = true
		}
		if p.complete, err = regexp.Compile(match); err != nil {
			return p, err
		}
		command := strings.TrimSpace(strings.ReplaceAll(plan.rename.command, "{name}", name))
		p.echo, err = regexp.Compile(`(?:` + wrapTolerantPattern(command) + `)[^\S\n]*\n\z`)
	}
	return p, err
}

func renameAgentSession(plan LaunchPlan, outcome LaunchOutcome, label string) error {
	plan.diagnostics.at(phaseRenameReady)
	if !plan.renameObservable() {
		plan.warn(t("launch.rename_no_status"))
		return nil
	}
	name := sessionName(label)
	probe, err := newRenameProbe(plan, outcome, name)
	var before string
	if err == nil {
		before, err = probe.waitReady(plan.renameMovesPrompt(), nil)
	}
	if err != nil {
		if plan.renameMovesPrompt() || interruption(err) != nil {
			return err
		}
		plan.warn(t("launch.rename_not_ready"))
		return nil
	}
	command := strings.ReplaceAll(plan.rename.command, "{name}", name)
	if name == "" || rejectTypedControlChars(command) != nil {
		plan.warn(t("launch.rename_unconfirmed"))
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), launchCommandTimeout)
	started := nowFn()
	err = plan.backend().DeliverText(ctx, boundedSpawnConn(plan), outcome.Pane, command)
	if d := plan.diagnostics; d != nil {
		d.observations.RenameSend.StartedAt = started.UTC()
		d.observations.RenameSend.DurationMS = nowFn().Sub(started).Milliseconds()
		if err != nil {
			d.observations.RenameSend.Error = err.Error()
		}
	}
	plan.diagnostics.at(phaseRenameComplete)
	cancel()
	sent := err == nil
	confirmed, clean, output, blocked, err := probe.waitComplete(command, before, sent)
	if err != nil {
		return err
	}
	if !confirmed {
		plan.warn(t("launch.rename_unconfirmed"))
	}
	if !plan.usesPanePrompt() || clean {
		return nil
	}
	if plan.renameMovesPrompt() {
		plan.diagnostics.at(phaseRenameWait)
		old := probe.acknowledgements(before, command)
		_, err := probe.waitReady(true, func(view string) bool {
			clean, _ := probe.cleanRenameScreen(before, view, command, sent, old)
			return clean
		})
		return err
	}
	if blocked != nil {
		return blocked.err(trimNL(output))
	}
	return launchPaneError("launch.pane_ready_timeout", trimNL(output))
}

func (p renameProbe) waitReady(waitBlocked bool, clean func(string) bool) (string, error) {
	timeout := p.plan.launchTimeout(terminal.DefaultReadyTimeout)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	deadline := nowFn().Add(timeout)
	var output string
	var blocked *blockedRule
	readyView := ""
	found := false
	err := pollLaunchLoop(p.plan, deadline, ctx, true, func(observationCtx context.Context) (bool, error) {
		view, ready, blocker, ok := p.observe(observationCtx)
		if !ok {
			return false, nil
		}
		output, blocked = view, blocker
		if blocked != nil && !waitBlocked {
			return true, nil
		}
		screenClean := clean == nil || clean(view)
		if ready && screenClean && ctx.Err() == nil && deadline.After(nowFn()) {
			readyView = view
			found = true
			return true, nil
		}
		return false, nil
	}, nil)
	if err != nil {
		return "", err
	}
	if found {
		return readyView, nil
	}
	if blocked != nil {
		return "", blocked.err(trimNL(output))
	}
	return "", launchPaneError("launch.pane_ready_timeout", trimNL(output))
}

func (p renameProbe) waitComplete(command, before string, sent bool) (confirmed, clean bool, output string, blocked *blockedRule, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), renameCompletionBudget)
	defer cancel()
	deadline := nowFn().Add(renameCompletionBudget)
	if p.complete == nil || !sent {
		sleepFn(2 * notifyPollInterval)
	}
	var oldAcknowledgements []renameAcknowledgement
	if sent {
		oldAcknowledgements = p.acknowledgements(before, command)
	}
	err = pollLaunchLoop(p.plan, deadline, ctx, false, func(stepCtx context.Context) (bool, error) {
		clean = false
		if view, ready, blocker, ok := p.observe(stepCtx); ok {
			output, blocked = view, blocker
			p.plan.diagnostics.draft(renameDraftVisible(before, view, command))
			if ready && ctx.Err() == nil && deadline.After(nowFn()) {
				var fresh bool
				clean, fresh = p.cleanRenameScreen(before, view, command, sent, oldAcknowledgements)
				if clean && (!sent || p.complete == nil || fresh) {
					confirmed, clean, blocked = sent, true, nil
					return true, nil
				}
			}
		}
		return false, nil
	}, nil)
	if err != nil {
		return false, false, output, blocked, err
	}
	return confirmed, clean, output, blocked, nil
}

func (p renameProbe) cleanRenameScreen(before, view, command string, sent bool, old []renameAcknowledgement) (bool, bool) {
	fresh := false
	if sent && p.complete != nil {
		var ack renameAcknowledgement
		ack, fresh = newRenameAcknowledgement(before, view, old, p.acknowledgements(view, command))
		if fresh && ack.hasEcho() {
			view = view[:ack.echoStart] + view[ack.lineStart:]
		}
	}
	draft := renameDraftVisible(before, view, command)
	p.plan.diagnostics.draft(draft)
	return !draft, fresh
}

type renameAcknowledgement struct {
	text      string
	echoStart int
	lineStart int
	row       int
}

func (ack renameAcknowledgement) hasEcho() bool { return ack.echoStart < ack.lineStart }

func (p renameProbe) acknowledgements(view, command string) []renameAcknowledgement {
	if p.complete == nil {
		return nil
	}
	var result []renameAcknowledgement
	for _, bounds := range p.complete.FindAllStringIndex(view, -1) {
		raw := view[bounds[0]:bounds[1]]
		content := strings.TrimLeftFunc(raw, unicode.IsSpace)
		if content == "" {
			continue
		}
		start := bounds[1] - len(content)
		line := strings.LastIndexByte(view[:start], '\n') + 1
		ack := renameAcknowledgement{
			text: strings.TrimSpace(content), echoStart: line, lineStart: line,
			row: strings.Count(view[:line], "\n"),
		}
		if p.wrapped {
			ack.text = screenText(content)
		}
		ack.echoStart = p.echoStart(view, line, command)
		result = append(result, ack)
	}
	return result
}

func (p renameProbe) echoStart(view string, line int, command string) int {
	if line == 0 || p.echo == nil {
		return line
	}
	from := line - 1
	for rows := utf8.RuneCountInString(command) + 1; rows > 0 && from > 0; rows-- {
		from = strings.LastIndexByte(view[:from], '\n')
		if from < 0 {
			from = 0
		}
	}
	bounds := p.echo.FindStringIndex(view[from:line])
	if bounds == nil {
		return line
	}
	return strings.LastIndexByte(view[:from+bounds[0]], '\n') + 1
}

func newRenameAcknowledgement(before, after string, old, current []renameAcknowledgement) (renameAcknowledgement, bool) {
	if len(current) == 0 {
		return renameAcknowledgement{}, false
	}
	texts := make(map[string]int)
	firstRows := make(map[string]int)
	type position struct {
		text string
		row  int
	}
	positions := make(map[position]bool)
	for _, ack := range old {
		if texts[ack.text] == 0 {
			firstRows[ack.text] = ack.row
		}
		texts[ack.text]++
		positions[position{ack.text, ack.row}] = true
	}
	var dropped, retained int
	var comparedScroll bool
	var result renameAcknowledgement
	for _, ack := range current {
		texts[ack.text]--
		fresh := texts[ack.text] < 0
		if sameRow := positions[position{ack.text, ack.row}]; ack.hasEcho() && (!fresh || sameRow) {
			if !comparedScroll {
				dropped, retained = renameScrollOverlap(before, after)
				comparedScroll = true
			}
			appended := retained > 0 && ack.row > retained
			replacesDropped := firstRows[ack.text] < dropped
			if sameRow {
				shifted := ack.row - dropped
				fresh = (fresh || replacesDropped) && appended && shifted >= 0 && shifted < retained &&
					slices.ContainsFunc(current, func(oldMatch renameAcknowledgement) bool {
						return oldMatch.row == shifted && oldMatch.text == ack.text
					})
			} else {
				fresh = appended && replacesDropped
			}
		}
		if fresh && (!result.hasEcho() || ack.hasEcho()) {
			result = ack
		}
	}
	return result, result.text != ""
}

func renameScrollOverlap(before, after string) (dropped, retained int) {
	lines := func(view string) []string {
		return strings.Split(strings.TrimRight(strings.ReplaceAll(view, "\r\n", "\n"), "\n"), "\n")
	}
	old, current := lines(before), lines(after)
	for first := 1; first < len(old); first++ {
		kept := old[first:]
		if len(kept) < len(current) && slices.Equal(kept, current[:len(kept)]) &&
			slices.ContainsFunc(kept, func(line string) bool { return strings.TrimSpace(line) != "" }) {
			return first, len(kept)
		}
	}
	return 0, 0
}

func renameDraftVisible(before, current, command string) bool {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return false
	}
	old := renameCommandLines(before, fields[0], command)
	for line, count := range renameCommandLines(current, fields[0], command) {
		if count > old[line] {
			return true
		}
	}
	return false
}

func renameCommandLines(output, word, command string) map[[2]string]int {
	lines := strings.Split(output, "\n")
	found := make(map[[2]string]int)
	for i, line := range lines {
		if !strings.Contains(line, word) {
			continue
		}
		key := [2]string{line, ""}
		if strings.Contains(line, command) && i+1 < len(lines) {
			key[1] = lines[i+1]
		}
		found[key]++
	}
	return found
}

func (p renameProbe) observe(ctx context.Context) (view string, ready bool, blocked *blockedRule, ok bool) {
	backend := p.plan.backend()
	conn := boundedSpawnConn(p.plan)
	if err := ctx.Err(); err != nil {
		p.plan.diagnostics.observe(err)
		return "", false, nil, false
	}
	output, err := backend.ReadOutput(ctx, conn, p.outcome.Pane)
	p.plan.diagnostics.observe(err)
	if err != nil {
		return "", false, nil, false
	}
	for i := range p.blocked {
		if p.blocked[i].match(output) {
			p.plan.diagnostics.blocked(p.blocked[i].reason)
			return output, false, &p.blocked[i], true
		}
	}
	var facts terminal.PaneFacts
	err = ctx.Err()
	if err == nil {
		facts, err = backend.PaneFacts(ctx, conn, p.outcome.Pane)
	}
	p.plan.diagnostics.facts(facts, err)
	ready = err == nil && !facts.Gone && p.plan.reportsRenamedAgent(facts) &&
		(facts.AgentStatus == "idle" || facts.AgentStatus == "done")
	return output, ready, nil, true
}

func (plan LaunchPlan) reportsRenamedAgent(facts terminal.PaneFacts) bool {
	if plan.capabilities().ProgramStatus {
		return plan.programStatusApp != "" && facts.AgentApp == plan.programStatusApp
	}
	return facts.Agent != "" && facts.Agent == plan.agent
}
