package agentcmd

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
)

type checkStep struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type checkPreview struct {
	Start             []string          `json:"start,omitempty"`
	Resume            []string          `json:"resume,omitempty"`
	Env               map[string]string `json:"env,omitempty"`
	SessionSettings   string            `json:"session_settings,omitempty"`
	ReviewArgs        []string          `json:"review_args,omitempty"`
	ReviewEnv         map[string]string `json:"review_env,omitempty"`
	ReviewPromptFiles map[string]string `json:"review_prompt_files,omitempty"`
}

type checkResult struct {
	Agent   string       `json:"agent"`
	Passed  bool         `json:"passed"`
	Error   string       `json:"error,omitempty"`
	Steps   []checkStep  `json:"steps"`
	Preview checkPreview `json:"preview"`
}

func runCheck(name string, probeDiscovery bool, out, diagnostics io.Writer) error {
	if bad, found := invalidGlobalForName(name); found {
		return fail(diagnostics, fmt.Errorf("%s", config.Text("agent.override_invalid", name, bad.Path, bad.Err.Error())))
	}
	def, source, defPath, ok := config.LookupAgentEntry(name)
	if !ok {
		return fail(diagnostics, fmt.Errorf("%s", config.Text("agent.unknown", name)))
	}

	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}

	steps := make([]checkStep, 0, 4)
	var firstErr string
	record := func(step checkStep) {
		steps = append(steps, step)
		if step.Status == "fail" && firstErr == "" {
			firstErr = step.Detail
		}
	}

	// Step 1: Schema v2 integrity and {def_dir} boundary verification.
	record(checkDefinitionStep(def, source, defPath))

	// Step 2: Executable resolution (main, review, allocate/discovery helpers).
	execStep, agentProg := checkExecutablesStep(def)
	record(execStep)

	// Step 3: Template expansion preview with fixed sample values.
	tmplStep, preview := checkTemplatesStep(def, cwd, agentProg)
	record(tmplStep)

	// Step 4 (optional): Read-only discovery snapshot probe.
	if probeDiscovery {
		record(checkDiscoveryProbeStep(def, cwd, agentProg))
	}

	passed := firstErr == ""
	statusCode := 0
	if !passed {
		statusCode = 1
	}

	if command.JSON() {
		return command.Exit(command.ResultStatus(checkResult{
			Agent:   name,
			Passed:  passed,
			Error:   firstErr,
			Steps:   steps,
			Preview: preview,
		}, statusCode))
	}

	for _, step := range steps {
		if _, err := fmt.Fprintln(out, config.Text("agent.check_step", step.Status, step.Name, step.Detail)); err != nil {
			return command.Exit(1)
		}
	}
	writePreviewText(out, preview)
	if !passed {
		return command.Exit(1)
	}
	return nil
}

func checkDefinitionStep(def config.AgentDefinition, source, defPath string) checkStep {
	if def.SchemaVersion != config.AgentSchemaVersion {
		return checkStep{
			Name:   "definition",
			Status: "fail",
			Detail: fmt.Sprintf("schema_version=%d, want %d", def.SchemaVersion, config.AgentSchemaVersion),
		}
	}
	defDirRefs := collectDefDirExecutables(def)
	for _, ref := range defDirRefs {
		if _, err := config.ExpandDefDirPath(def.DefinitionDir, ref.raw); err != nil {
			return checkStep{Name: "definition", Status: "fail", Detail: fmt.Sprintf("%s: %v", ref.label, err)}
		}
		if _, err := config.ResolveExecutablePath(def, ref.raw, nil); err != nil {
			return checkStep{Name: "definition", Status: "fail", Detail: fmt.Sprintf("%s: %v", ref.label, err)}
		}
	}
	return checkStep{
		Name:   "definition",
		Status: "pass",
		Detail: config.Text("agent.check_definition_ok", source, defPath),
	}
}

type labeledExec struct {
	label string
	raw   string
}

func collectDefDirExecutables(def config.AgentDefinition) []labeledExec {
	var out []labeledExec
	add := func(label, raw string) {
		if strings.Contains(raw, "{def_dir}") {
			out = append(out, labeledExec{label: label, raw: raw})
		}
	}
	add("path", def.Path)
	if def.Review != nil && def.Review.Path != "" {
		add("review.path", def.Review.Path)
	}
	if def.Session.Allocate != nil && len(def.Session.Allocate.Command) > 0 {
		add("session.allocate.command[0]", def.Session.Allocate.Command[0])
	}
	if def.Session.Discovery != nil && len(def.Session.Discovery.Command) > 0 {
		add("session.discovery.command[0]", def.Session.Discovery.Command[0])
	}
	return out
}

func checkExecutablesStep(def config.AgentDefinition) (checkStep, *process.AgentProgram) {
	var resolved []string
	var problems []string

	agentProg, err := config.ResolveAgentProgram(def)
	if err != nil {
		problems = append(problems, fmt.Sprintf("path: %v", err))
	} else if agentProg == nil {
		problems = append(problems, config.Text("agent.check_exec_missing", "path", def.Path))
	} else {
		resolved = append(resolved, "path="+agentProg.Path)
	}

	if def.Args.Review != nil && def.Review != nil {
		reviewProg, reviewErr := config.ResolveReviewProgram(def)
		if reviewErr != nil {
			problems = append(problems, fmt.Sprintf("review: %v", reviewErr))
		} else if reviewProg == nil {
			rawReview := def.Path
			if def.Review.Path != "" {
				rawReview = def.Review.Path
			}
			problems = append(problems, config.Text("agent.check_exec_missing", "review", rawReview))
		} else {
			resolved = append(resolved, "review="+reviewProg.Path)
		}
	}

	if def.Session.Allocate != nil && len(def.Session.Allocate.Command) > 0 && def.Session.Allocate.Command[0] != "{path}" {
		raw := def.Session.Allocate.Command[0]
		prog, allocErr := config.ResolveHelperProgram(def, raw, agentProg)
		if allocErr != nil {
			problems = append(problems, fmt.Sprintf("session.allocate: %v", allocErr))
		} else if prog == nil {
			problems = append(problems, config.Text("agent.check_exec_missing", "session.allocate", raw))
		} else {
			resolved = append(resolved, "allocate="+prog.Path)
		}
	}

	if def.Session.Discovery != nil && len(def.Session.Discovery.Command) > 0 && def.Session.Discovery.Command[0] != "{path}" {
		raw := def.Session.Discovery.Command[0]
		prog, discErr := config.ResolveHelperProgram(def, raw, agentProg)
		if discErr != nil {
			problems = append(problems, fmt.Sprintf("session.discovery: %v", discErr))
		} else if prog == nil {
			problems = append(problems, config.Text("agent.check_exec_missing", "session.discovery", raw))
		} else {
			resolved = append(resolved, "discovery="+prog.Path)
		}
	}

	if len(problems) > 0 {
		return checkStep{Name: "executables", Status: "fail", Detail: strings.Join(problems, "; ")}, agentProg
	}
	return checkStep{
		Name:   "executables",
		Status: "pass",
		Detail: config.Text("agent.check_exec_ok", strings.Join(resolved, ", ")),
	}, agentProg
}

func checkTemplatesStep(def config.AgentDefinition, cwd string, agentProg *process.AgentProgram) (checkStep, checkPreview) {
	const (
		sampleModel      = "example-model"
		sampleEffort     = "high"
		sampleSession    = "00000000-0000-0000-0000-000000000000"
		sampleTaskID     = "example-task"
		samplePrompt     = "example prompt"
		samplePromptFile = "<preview>"
	)
	var preview checkPreview
	var renderedSettings string
	var settingsPlaceholder string
	if def.SessionSettings != nil {
		raw, err := config.RenderSessionSettings(def.SessionSettings, cwd)
		if err != nil {
			return checkStep{Name: "templates", Status: "fail", Detail: fmt.Sprintf("session_settings: %v", err)}, preview
		}
		renderedSettings = string(raw)
		settingsPlaceholder = "<session_settings.json>"
		preview.SessionSettings = renderedSettings
	}

	agentBin := def.Path
	if agentProg != nil && agentProg.Path != "" {
		agentBin = agentProg.Path
	}

	argVals := config.AgentArgValues{
		Model:           sampleModel,
		Effort:          sampleEffort,
		Session:         sampleSession,
		SessionSettings: settingsPlaceholder,
		CWD:             cwd,
		TaskID:          sampleTaskID,
		DefDir:          def.DefinitionDir,
		Prompt:          samplePrompt,
		PromptFile:      samplePromptFile,
	}
	preview.Start = config.ExpandAgentArgs(def.Args.Start, argVals)
	if len(def.Args.Resume) > 0 {
		preview.Resume = config.ExpandAgentArgs(def.Args.Resume, argVals)
	}
	if len(def.Env) > 0 {
		preview.Env = config.ExpandAgentEnv(def.Env, config.AgentEnvValues{
			Model:           sampleModel,
			Effort:          sampleEffort,
			Session:         sampleSession,
			SessionSettings: settingsPlaceholder,
			CWD:             cwd,
			TaskID:          sampleTaskID,
			DefDir:          def.DefinitionDir,
			Path:            agentBin,
		})
	}

	parts := []string{"start"}
	if len(preview.Resume) > 0 {
		parts = append(parts, "resume")
	}
	if len(preview.Env) > 0 {
		parts = append(parts, "env")
	}
	if preview.SessionSettings != "" {
		parts = append(parts, "session_settings")
	}

	if def.Args.Review != nil && def.Review != nil {
		reviewVals := map[string]string{
			"model":       sampleModel,
			"effort":      sampleEffort,
			"root":        cwd,
			"runtime":     "<runtime>",
			"home":        "<home>",
			"output":      "<runtime>/" + def.Review.OutputName,
			"prompt_file": samplePromptFile,
			"instruction": samplePrompt,
			"rules_dir":   "<rules_dir>",
			"def_dir":     def.DefinitionDir,
		}
		for _, pf := range def.Review.PromptFiles {
			reviewVals["prompt_file:"+pf.Name] = "<runtime>/" + pf.Path
		}
		reviewArgs, err := process.ExpandArgvOmitEmpty(def.Args.Review, reviewVals, config.ReviewArgvPlaceholders(def.Review.PromptFiles))
		if err != nil {
			return checkStep{Name: "templates", Status: "fail", Detail: fmt.Sprintf("args.review: %v", err)}, preview
		}
		preview.ReviewArgs = reviewArgs
		if len(def.Review.Env) > 0 {
			envPlaceholders := config.ReviewEnvPlaceholders()
			preview.ReviewEnv = make(map[string]string, len(def.Review.Env))
			for _, k := range slices.Sorted(maps.Keys(def.Review.Env)) {
				expanded, expErr := process.ExpandTemplate(def.Review.Env[k], reviewVals, envPlaceholders)
				if expErr != nil {
					return checkStep{Name: "templates", Status: "fail", Detail: fmt.Sprintf("review.env.%s: %v", k, expErr)}, preview
				}
				preview.ReviewEnv[k] = expanded
			}
		}
		if len(def.Review.PromptFiles) > 0 {
			pfVals := map[string]string{
				"inspection":      def.Review.Inspection,
				"prompt":          samplePrompt,
				"role":            "PMQA",
				"report_language": "en",
				"root":            cwd,
				"runtime":         "<runtime>",
				"output":          "<runtime>/" + def.Review.OutputName,
			}
			pfPlaceholders := config.ReviewPromptFilePlaceholders()
			preview.ReviewPromptFiles = make(map[string]string, len(def.Review.PromptFiles))
			for _, pf := range def.Review.PromptFiles {
				expanded, expErr := process.ExpandTemplate(pf.Template, pfVals, pfPlaceholders)
				if expErr != nil {
					return checkStep{Name: "templates", Status: "fail", Detail: fmt.Sprintf("review.prompt_files.%s: %v", pf.Name, expErr)}, preview
				}
				preview.ReviewPromptFiles[pf.Name] = expanded
			}
		}
		parts = append(parts, "review")
	}

	return checkStep{
		Name:   "templates",
		Status: "pass",
		Detail: config.Text("agent.check_templates_ok", strings.Join(parts, ", ")),
	}, preview
}

func checkDiscoveryProbeStep(def config.AgentDefinition, cwd string, agentProg *process.AgentProgram) checkStep {
	if def.Session.Mode != "discovered" || def.Session.Discovery == nil {
		return checkStep{
			Name:   "discovery_probe",
			Status: "skip",
			Detail: config.Text("agent.check_discovery_skip", def.Session.Mode),
		}
	}
	disc := def.Session.Discovery
	execProg, err := config.ResolveHelperProgram(def, disc.Command[0], agentProg)
	if err != nil {
		return checkStep{Name: "discovery_probe", Status: "fail", Detail: config.Text("agent.check_discovery_failed", err.Error())}
	}
	if execProg == nil {
		return checkStep{Name: "discovery_probe", Status: "fail", Detail: config.Text("agent.check_exec_missing", "session.discovery", disc.Command[0])}
	}

	expandedArgs := config.ExpandHelperArgs(disc.Command[1:], map[string]string{
		"cwd":          cwd,
		"task_id":      "",
		"agent":        def.Name,
		"phase":        "snapshot",
		"launch_start": "",
		"prompt_file":  "",
		"def_dir":      def.DefinitionDir,
	})
	inv, err := process.NewProcessInvocation(*execProg, expandedArgs, nil)
	if err != nil {
		return checkStep{Name: "discovery_probe", Status: "fail", Detail: config.Text("agent.check_discovery_failed", err.Error())}
	}
	if inv.Env == nil {
		inv.Env = map[string]string{}
	}
	agentBin := execProg.Path
	if agentProg != nil && agentProg.Path != "" {
		agentBin = agentProg.Path
	}
	inv.Env["KANDER_AGENT"] = def.Name
	inv.Env["KANDER_AGENT_BIN"] = agentBin
	inv.Env["KANDER_LAUNCH_CWD"] = cwd
	inv.Env["KANDER_TASK_ID"] = ""
	inv.Env["KANDER_LAUNCH_KIND"] = "check"
	inv.Env["KANDER_DISCOVERY_PHASE"] = "snapshot"
	inv.Env["KANDER_LAUNCH_START"] = ""
	inv.Env["KANDER_PROMPT_FILE"] = ""

	ctx, cancel := context.WithTimeout(context.Background(), disc.Timeout())
	defer cancel()

	result, err := probe.CaptureWithEnvDirLimit(ctx, inv.Argv[0], inv.Argv[1:], envSlice(inv.Env), cwd, disc.OutputLimit())
	if err != nil {
		return checkStep{Name: "discovery_probe", Status: "fail", Detail: config.Text("agent.check_discovery_failed", err.Error())}
	}
	if result.Overflow {
		return checkStep{Name: "discovery_probe", Status: "fail", Detail: config.Text("agent.check_discovery_overflow")}
	}
	if result.Code != 0 {
		detail := strings.TrimSpace(result.Stderr)
		if detail == "" {
			detail = strings.TrimSpace(result.Stdout)
		}
		if detail == "" {
			detail = "exit " + strconv.Itoa(result.Code)
		}
		return checkStep{Name: "discovery_probe", Status: "fail", Detail: config.Text("agent.check_discovery_failed", detail)}
	}
	sessions, err := config.ParseSessionList(disc, result.Stdout, cwd, "")
	if err != nil {
		return checkStep{Name: "discovery_probe", Status: "fail", Detail: config.Text("agent.check_discovery_failed", err.Error())}
	}
	return checkStep{
		Name:   "discovery_probe",
		Status: "pass",
		Detail: config.Text("agent.check_discovery_ok", len(sessions)),
	}
}

func envSlice(env map[string]string) []string {
	keys := slices.Sorted(maps.Keys(env))
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+env[k])
	}
	return out
}

func writePreviewText(out io.Writer, preview checkPreview) {
	if len(preview.Start) > 0 {
		fmt.Fprintln(out, config.Text("agent.check_preview_line", "start", strings.Join(preview.Start, " ")))
	}
	if len(preview.Resume) > 0 {
		fmt.Fprintln(out, config.Text("agent.check_preview_line", "resume", strings.Join(preview.Resume, " ")))
	}
	if len(preview.Env) > 0 {
		keys := slices.Sorted(maps.Keys(preview.Env))
		pairs := make([]string, 0, len(keys))
		for _, k := range keys {
			pairs = append(pairs, k+"="+preview.Env[k])
		}
		fmt.Fprintln(out, config.Text("agent.check_preview_line", "env", strings.Join(pairs, " ")))
	}
	if preview.SessionSettings != "" {
		fmt.Fprintln(out, config.Text("agent.check_preview_line", "session_settings", preview.SessionSettings))
	}
	if len(preview.ReviewArgs) > 0 {
		fmt.Fprintln(out, config.Text("agent.check_preview_line", "review", strings.Join(preview.ReviewArgs, " ")))
	}
}
