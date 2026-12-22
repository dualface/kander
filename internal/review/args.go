package review

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"unicode/utf8"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

const gitConfigParameters = "GIT_CONFIG_PARAMETERS"

func addReviewGitSafeDirectory(goos string, readGroups []string, worktree string, env map[string]string) {
	if goos != "windows" || len(readGroups) == 0 {
		return
	}
	entry := "'safe.directory=" + strings.ReplaceAll(worktree, "'", `'\''`) + "'"
	if current := env[gitConfigParameters]; current != "" {
		entry = current + " " + entry
	}
	env[gitConfigParameters] = entry
}

func flattenEnv(env map[string]string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

func reviewerArguments(ctx reviewContext, runtime, outputFile, promptFile string) (process.ProcessInvocation, string, error) {
	settings := ctx.settings
	environment := map[string]string{}
	setEnv := func(key, value string) {
		if goruntime.GOOS == "windows" {
			switch strings.ToUpper(key) {
			case gitConfigParameters, "GIT_OPTIONAL_LOCKS":
				key = strings.ToUpper(key)
			}
		}
		environment[key] = value
	}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		setEnv(k, v)
	}
	home, err := filepath.Abs(settings.reviewHome)
	if err != nil {
		home = settings.reviewHome
	}
	if resolved, resErr := filepath.EvalSymlinks(home); resErr == nil {
		home = resolved
	}
	values := map[string]string{
		"model":       settings.model,
		"effort":      settings.effort,
		"root":        ctx.root,
		"runtime":     runtime,
		"home":        home,
		"output":      outputFile,
		"prompt_file": promptFile,
		"instruction": ctx.instruction,
		"rules_dir":   ctx.rulesDir,
		"def_dir":     settings.def.DefinitionDir,
	}
	for name, path := range ctx.promptFilePaths {
		values["prompt_file:"+name] = path
	}
	arguments, err := process.ExpandArgvOmitEmpty(settings.reviewArgs, values, config.ReviewArgvPlaceholders(settings.promptFiles))
	if err != nil {
		return process.ProcessInvocation{}, "", newGateMsg(2, err.Error())
	}
	for key, tmpl := range settings.env {
		expanded, expErr := process.ExpandTemplate(tmpl, values, config.ReviewEnvPlaceholders())
		if expErr != nil {
			return process.ProcessInvocation{}, "", newGateMsg(2, expErr.Error())
		}
		setEnv(key, expanded)
	}
	environment["GIT_OPTIONAL_LOCKS"] = "0"
	addReviewGitSafeDirectory(goruntime.GOOS, reviewReadGroups(ctx.agent), ctx.gitWorktree, environment)
	cwd := runtime
	if settings.cwd == config.ReviewCWDRoot {
		cwd = ctx.root
	}
	inv, err := process.NewProcessInvocation(ctx.program, arguments, environment)
	if err != nil {
		return process.ProcessInvocation{}, "", err
	}
	return inv, cwd, nil
}

func syncStream(writer io.Writer) {
	stream, ok := writer.(*os.File)
	if !ok {
		return
	}
	info, err := stream.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	_ = stream.Sync()
}

func printFile(runtime, path string, stream io.Writer) {
	data, err := fs.ReadRegularFile(runtime, path)
	if err != nil {
		return
	}
	_, _ = stream.Write(data)
	syncStream(stream)
}

func printErrorTail(runtime, path string) {
	data, err := fs.ReadRegularFile(runtime, path)
	if err != nil {
		return
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if len(lines) == 0 {
		return
	}
	start := 0
	if len(lines) > 10 {
		start = len(lines) - 10
	}
	fmt.Fprintln(remarkStream(), strings.Join(lines[start:], "\n"))
}

func reportReviewerRemarks(ctx reviewContext, runtime, path string) error {
	data, err := fs.ReadRegularFile(runtime, path)
	if err != nil || len(data) == 0 {
		return err
	}
	if ctx.archive == nil {
		lines := strings.Split(strings.TrimRight(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), "\n")
		stream := remarkStream()
		fmt.Fprintln(stream, strings.Join(lines[max(0, len(lines)-10):], "\n"))
		syncStream(stream)
		return nil
	}
	for _, execution := range ctx.archive.executions() {
		command.Notify("review_error_log", config.Text("review.error_log", execution.run.RunID, execution.run.TaskIDs[0]))
	}
	return nil
}

func parseReviewOutput(ctx reviewContext, runtime, outputFile, stdoutFile string) error {
	data, err := fs.ReadRegularFile(runtime, outputFile)
	if err != nil || len(data) == 0 || ctx.archive != nil && !utf8.Valid(data) {
		printFile(runtime, stdoutFile, reportStream())
		if ctx.archive != nil {
			printFile(runtime, outputFile, reportStream())
		}
		return incompleteReviewError(ctx.settings)
	}
	text, err := process.ParseReviewOutput(ctx.settings.output, string(data))
	if err != nil || strings.TrimSpace(text) == "" {
		printFile(runtime, outputFile, reportStream())
		return incompleteReviewError(ctx.settings)
	}
	if ctx.archive != nil {
		ctx.archive.report = []byte(text)
		_, _ = reportStream().Write(ctx.archive.report)
		syncStream(reportStream())
		return nil
	}
	fmt.Fprintln(reportStream(), text)
	return nil
}

func incompleteReviewError(settings agentSettings) *gateError {
	return newGate(1, "review.review_did_not_complete_with_review_text", settings.name)
}

func copySpecSnapshot(src, runtime, dest string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := fs.WriteTextAtomic(runtime, dest, board.NormalizeLegacyCard(string(data)), false); err != nil {
		return err
	}
	return fs.MakeRegularFileReadOnly(runtime, dest)
}
