package launch

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/process"
)

const commandName = "kander"

func rulesPath(paths config.InstallPaths, name string) string {
	return process.AgentPath(filepath.Join(paths.RulesDir, name))
}

func render(paths config.InstallPaths, name string, data any) (string, error) {
	return config.RenderRulesTemplate(paths, "templates/prompt/"+name, data, command.NoticeWriter("rules_embedded_fallback"))
}

type fragments struct {
	paths config.InstallPaths
	err   error
}

func (f *fragments) render(name string, data any) string {
	if f.err != nil {
		return ""
	}
	text, err := render(f.paths, name, data)
	if err != nil {
		f.err = err
		return ""
	}
	return text
}

func promptAgents(paths config.InstallPaths) (string, error) {
	return render(paths, "agents-default.md", nil)
}

func SelfMoveInstruction(paths config.InstallPaths, taskID, state string) (string, error) {
	if state != "review" {
		return "", nil
	}
	return render(paths, "self-move-review.md", map[string]string{"Command": commandName, "TaskID": taskID})
}

func cardStateStatus(paths config.InstallPaths, taskID, state string) (string, error) {
	instruction, err := SelfMoveInstruction(paths, taskID, state)
	if err != nil || instruction != "" {
		return instruction, err
	}
	return render(paths, "card-working.md", nil)
}

func resolvePromptLanguage(cardText string, paths config.InstallPaths) (string, error) {
	if lang := strings.TrimSpace(metadataFrom(cardText, board.FieldLanguage)); lang != "" {
		return lang, nil
	}
	_ = paths
	cfg, err := config.Load(false)
	if err != nil {
		return "", err
	}
	return cfg.AgentLanguage, nil
}

func promptLanguageDirective(paths config.InstallPaths, language string) (string, error) {
	return render(paths, "language.md", map[string]string{"Language": language})
}

func rulesAndLanguage(paths config.InstallPaths, language string) (string, error) {
	f := &fragments{paths: paths}
	rules := f.render("rule-loading.md", map[string]string{
		"AgentsRules": rulesPath(paths, "KANDER-AGENTS.md"),
		"Command":     commandName,
		"KanbanRules": rulesPath(paths, "KANDER-KANBAN-RULES.md"),
	})
	directive := f.render("language.md", map[string]string{"Language": language})
	if f.err != nil {
		return "", f.err
	}
	return rules + " " + directive, nil
}

type sizePromptData struct {
	Field  string
	Value  string
	Report bool
	Size   string
}

func ruleLoadingWithLanguage(paths config.InstallPaths, cardText string) (string, error) {
	lang, err := resolvePromptLanguage(cardText, paths)
	if err != nil {
		return "", err
	}
	size, err := board.CardTextSize(cardText)
	if err != nil {
		return "", err
	}
	sizeData := sizePromptData{Field: board.FieldSize, Value: size, Report: size == "large", Size: size}
	if a, aErr := board.AssessmentOf(size, cardText); aErr == nil && a.Present && a.Scale != "" {
		sizeData = sizePromptData{Field: board.FieldScale, Value: a.Scale, Report: a.Scale == "M" || a.Scale == "L", Size: size}
	}
	preamble, err := rulesAndLanguage(paths, lang)
	if err != nil {
		return "", err
	}
	reporting, err := render(paths, "reporting.md", nil)
	if err != nil {
		return "", err
	}
	waiting, err := render(paths, "waiting.md", nil)
	if err != nil {
		return "", err
	}
	sizeText, err := render(paths, "size.md", sizeData)
	if err != nil {
		return "", err
	}
	return strings.Join([]string{preamble, reporting, waiting, sizeText}, " "), nil
}

func promptHead(paths config.InstallPaths, kind, taskID, target string, count int) (string, error) {
	return render(paths, "head.md", map[string]any{"Kind": kind, "TaskID": taskID, "Target": target, "Count": count})
}

func taskFileTrailer(paths config.InstallPaths) process.TaskFileTrailer {
	return process.TaskFileTrailerFor(paths.RulesDir)
}

func taskFileInstruction(paths config.InstallPaths, head, path string) (string, error) {
	return process.TaskFileInstruction(paths.RulesDir, head, path)
}

type snippetRef struct {
	name string
	when string
}

var (
	executeSingleSnippet      = snippetRef{"snippets/execute-single.md", "before executing the card"}
	executeGroupMemberSnippet = snippetRef{"snippets/execute-group-member.md", "for what a task group member does differently"}
	orchestrateSessionSnippet = snippetRef{"snippets/orchestrate-sessions.md", "before orchestrating"}
	orchestrateStartSnippet   = snippetRef{"snippets/orchestrate-start.md", "before starting a task group; later phase snippets are listed in KANDER-LOADING-RULES.md \"Phase Snippets\""}
	fixRoundSnippet           = snippetRef{"snippets/fix-round.md", "before handling the findings"}
	gitSyncSnippet            = snippetRef{"snippets/git-sync.md", "before rebasing the task branch"}
	wrapUpSnippet             = snippetRef{"snippets/wrap-up.md", "before wrapping up"}
)

func executionSnippets(taskGroup string) []snippetRef {
	refs := []snippetRef{executeSingleSnippet}
	if taskGroup != "" {
		refs = append(refs, executeGroupMemberSnippet)
	}
	return refs
}

func dispatchSnippets(kind string) []snippetRef {
	switch kind {
	case "fix":
		return []snippetRef{fixRoundSnippet}
	case "sync":
		return []snippetRef{gitSyncSnippet, executeGroupMemberSnippet}
	case "wrap-up":
		return []snippetRef{wrapUpSnippet}
	}
	return nil
}

func phaseSnippets(paths config.InstallPaths, refs ...snippetRef) string {
	root := "<rules root>"
	if paths.RulesDir != "" {
		root = process.AgentPath(filepath.Clean(paths.RulesDir))
	}
	text := "\n\n" + config.CommandReadSentence(root)
	for _, ref := range refs {
		text += " Read `" + rulesPath(paths, ref.name) + "` " + ref.when + "."
	}
	return text
}

func headedTaskFileInstruction(paths config.InstallPaths, kind, taskID, target string, count int, path string) (string, error) {
	head, err := promptHead(paths, kind, taskID, target, count)
	if err != nil {
		return "", err
	}
	line, err := taskFileInstruction(paths, head, path)
	if err != nil {
		return "", err
	}
	return line, nil
}

func startAgentPrompt(taskID string, paths config.InstallPaths, taskGroup, cardText string) (string, error) {
	preamble, err := ruleLoadingWithLanguage(paths, cardText)
	if err != nil {
		return "", err
	}
	f := &fragments{paths: paths}
	head := f.render("head.md", map[string]any{"Kind": "start", "TaskID": taskID, "Target": "", "Count": 0})
	agents, err := promptAgents(paths)
	if err != nil {
		return "", err
	}
	if f.err != nil {
		return "", f.err
	}
	return render(paths, "start.md", map[string]any{
		"Head":          head,
		"Preamble":      preamble,
		"Command":       commandName,
		"TaskID":        taskID,
		"Agents":        agents,
		"Group":         taskGroup != "",
		"PhaseSnippets": phaseSnippets(paths, executionSnippets(taskGroup)...),
	})
}

func promptStatus(paths config.InstallPaths, taskID, state, cardText string) (string, error) {
	if board.MetadataFrom(cardText, "DISPATCH_ID") != "" {
		return render(paths, "dispatch-bound.md", nil)
	}
	return cardStateStatus(paths, taskID, state)
}

func resumeData(taskID, message string, paths config.InstallPaths, state, cardText, kind string) (map[string]any, error) {
	preamble, err := ruleLoadingWithLanguage(paths, cardText)
	if err != nil {
		return nil, err
	}
	head, err := promptHead(paths, kind, taskID, "", 0)
	if err != nil {
		return nil, err
	}
	status, err := promptStatus(paths, taskID, state, cardText)
	if err != nil {
		return nil, err
	}
	agents, err := promptAgents(paths)
	if err != nil {
		return nil, err
	}
	snippets := phaseSnippets(paths)
	if state != "review" {
		snippets = phaseSnippets(paths, executionSnippets(taskGroupFrom(cardText))...)
	}
	return map[string]any{
		"Head":          head,
		"Status":        status,
		"Preamble":      preamble,
		"Command":       commandName,
		"TaskID":        taskID,
		"Message":       message,
		"Agents":        agents,
		"PhaseSnippets": snippets,
	}, nil
}

func resumeAgentPrompt(taskID, message string, paths config.InstallPaths, state, cardText string) (string, error) {
	data, err := resumeData(taskID, message, paths, state, cardText, "resume")
	if err != nil {
		return "", err
	}
	return render(paths, "resume.md", data)
}

func takeoverAgentPrompt(taskID, message string, paths config.InstallPaths, previous, state, cardText string) (string, error) {
	data, err := resumeData(taskID, message, paths, state, cardText, "takeover")
	if err != nil {
		return "", err
	}
	data["Previous"] = previous
	return render(paths, "takeover.md", data)
}

func readTaskMessage(message string, messageSet bool, messageFile string, command string) (string, error) {
	if messageSet == (messageFile != "") {
		return "", launchError(
			"launch.requires_exactly_one_of_message_or_message_file", command,
		)
	}
	text := message
	if messageFile != "" {
		if fs.IsReparsePoint(messageFile) {
			return "", launchError(
				"launch.message_file_must_not_be_a_symlink_reparse_point", messageFile,
			)
		}
		data, err := os.ReadFile(messageFile)
		if err != nil {
			return "", launchError("launch.failed_to_read_message_file", err.Error())
		}
		text = string(data)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return "", launchError("launch.message_must_not_be_empty", command)
	}
	return text, nil
}

func localRepositoryPrompt(binding string) string {
	if !api.IsLocalRemote(binding) {
		return ""
	}
	return "\n\n" + config.Text("launch.local_repository_prompt") + "\n"
}

func refinementAgentPrompt(request issue.TriageLaunch, paths config.InstallPaths) (string, error) {
	if request.CardSnapshot == nil {
		return "", issue.NewError(issue.ErrorInvalidQuery, "card", issue.Sanitize(request.CardID))
	}
	card := *request.CardSnapshot
	if card.State != "backlog" {
		return "", issue.NewError(issue.ErrorInvalidQuery, "card", issue.Sanitize(request.CardID))
	}
	language, err := resolvePromptLanguage(card.Document, paths)
	if err != nil {
		return "", err
	}
	preamble, err := rulesAndLanguage(paths, language)
	if err != nil {
		return "", err
	}
	return render(paths, "refine.md", map[string]any{
		"Preamble": preamble, "CardID": request.CardID,
		"IssueRules":   rulesPath(paths, "KANDER-ISSUE-RULES.md"),
		"JSONPath":     process.AgentPath(request.JSONPath),
		"MarkdownPath": process.AgentPath(request.MarkdownPath),
		"Command":      commandName,
	})
}

func resultAgentPrompt(request issue.TriageLaunch, paths config.InstallPaths) (string, error) {
	spec := ""
	if request.CardSnapshot != nil {
		spec = request.CardSnapshot.Document
	} else {
		work, err := issue.ReadResultWork(request.Root, request.Repository, request.Number, request.CardID)
		if err != nil {
			return "", err
		}
		spec = work.Anchor().Spec
	}
	lang, err := resolvePromptLanguage(spec, paths)
	if err != nil {
		return "", err
	}
	preamble, err := rulesAndLanguage(paths, lang)
	if err != nil {
		return "", err
	}
	return render(paths, "result.md", map[string]any{
		"Target":     triageTarget(request.Repository, request.Number),
		"CardID":     request.CardID,
		"Preamble":   preamble,
		"JSONPath":   process.AgentPath(request.JSONPath),
		"IssueRules": rulesPath(paths, "KANDER-ISSUE-RULES.md"),
		"Command":    commandName,
		"Number":     request.Number,
		"Host":       request.Repository.Host,
		"Owner":      request.Repository.Owner,
		"Repo":       request.Repository.Name,
	})
}
