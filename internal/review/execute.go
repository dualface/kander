package review

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"syscall"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

func executeReview(ctx reviewContext, abort <-chan os.Signal) int {
	finish := func(code int, reason string) int {
		if ctx.archive != nil {
			if reason != "" {
				ctx.archive.reason = reason
			}
			return ctx.archive.finish(code)
		}
		return code
	}
	runtimeDir, err := fs.CreatePrivateTempDir(ctx.tempRoot, ctx.agent+"-review.")
	if err != nil {
		userError(config.Text("review.could_not_create_the_private_review_runtime", err.Error()))
		return finish(1, err.Error())
	}
	code := executeInRuntime(ctx, runtimeDir, abort)
	if cleanup := runtimeDir.Close(); cleanup != nil {
		userError(config.Text("review.could_not_safely_clean_the_private_review_runtime", cleanup.Error()))
		return finish(2, cleanup.Error())
	}
	return finish(code, "")
}

func existingDir(dir string) string {
	if info, err := os.Stat(dir); dir != "" && err == nil && info.IsDir() {
		return dir
	}
	return ""
}

func reviewReadGroups(agent string) []string {
	if goruntime.GOOS != "windows" {
		return nil
	}
	return config.ReviewWindowsReadGroups(agent)
}

func executeInRuntime(ctx reviewContext, runtimeDir *fs.TempDir, abort <-chan os.Signal) (exitCode int) {
	runtime := runtimeDir.Path
	outputRoot := runtime
	outputName := ctx.settings.outputName
	if ctx.archive != nil {
		outputRoot = ctx.archive.staging
		outputName = "output.raw"
	}
	outputFile := filepath.Join(outputRoot, outputName)
	stdoutFile := filepath.Join(outputRoot, "stdout.log")
	errorFile := filepath.Join(outputRoot, "error.log")
	evidenceFile := filepath.Join(runtime, "evidence.txt")
	promptFile := filepath.Join(runtime, "prompt.txt")
	contractFile := filepath.Join(runtime, config.ReviewContractFilename)
	stdinFile := filepath.Join(runtime, "stdin.txt")

	var lp *launchedProcess
	reviewStarted := false
	treeAttempted := false
	treeCollected := false
	var failure *gateError
	timedOut := false
	outputPrinted := false

	fail := func(err error) int {
		var ge *gateError
		if errors.As(err, &ge) {
			failure = ge
			exitCode = ge.code
			return exitCode
		}
		failure = newGate(2, "review.review_runtime_i_o_failed", runtime, err.Error())
		exitCode = 2
		return exitCode
	}

	collect := func(recheck bool) (processCollection, error) {
		treeAttempted = true
		var retainErr error
		collection, stopErr := stopProcessTree(lp, recheck, func(evidence *processEvidence) {
			if err := retainProcessEvidence(ctx, evidence); err != nil && retainErr == nil {
				retainErr = err
			}
		})
		if stopErr != nil {
			if retainErr != nil {
				userError(retainErr.Error())
			}
			return collection, stopErr
		}
		treeCollected = true
		return collection, retainErr
	}

	defer func() {
		if lp != nil && !treeAttempted {
			if _, err := collect(false); err != nil {
				fail(err)
			}
		}
		if failure != nil && failure.message != "" {
			if ctx.archive != nil {
				ctx.archive.reason = failure.message
			}
			userError(failure.message)
		}
		if reviewStarted && !treeCollected {
			if ctx.archive != nil {
				ctx.archive.reason = config.Text("review.archive_tree_incomplete")
			}
			exitCode = 2
		} else if reviewStarted && !targetIsUnchanged(ctx) {
			msg := config.Text("review.review_modified_the_target_worktree", ctx.settings.name, ctx.root)
			if ctx.archive != nil {
				ctx.archive.reason = msg
			}
			userError(msg)
			exitCode = 2
		}
		if ctx.archive != nil && exitCode != 0 && !outputPrinted {
			printFile(outputRoot, outputFile, reportStream())
		}
	}()

	readGroups := reviewReadGroups(ctx.agent)
	taskContext := ctx.taskContext
	if (ctx.archive != nil || ctx.settings.snapshotSpec || len(readGroups) > 0) && ctx.taskSpec != "" {
		snapshot := filepath.Join(runtime, "task-spec.md")
		var snapshotErr error
		if ctx.archive != nil {
			snapshotErr = fs.WriteTextAtomic(runtime, snapshot, string(ctx.archive.taskSnapshot), false)
			if snapshotErr == nil {
				snapshotErr = fs.MakeRegularFileReadOnly(runtime, snapshot)
			}
		} else {
			snapshotErr = copySpecSnapshot(ctx.taskSpec, runtime, snapshot)
		}
		if snapshotErr != nil {
			return fail(newGate(2, "review.could_not_snapshot_spec_file_for", ctx.settings.name, ctx.taskSpec))
		}
		taskContext = "Authoritative spec file: " + snapshot + ". Read it completely before reviewing."
	}
	largestEvidenceSection, err := writeEvidence(ctx, runtime, evidenceFile)
	if err != nil {
		return fail(err)
	}
	contract, err := buildReviewContract(ctx)
	if err != nil {
		return fail(err)
	}
	if err := fs.WriteTextAtomic(runtime, contractFile, contract, false); err != nil {
		return fail(err)
	}
	if err := fs.MakeRegularFileReadOnly(runtime, contractFile); err != nil {
		return fail(err)
	}
	promptBody, err := buildPrompt(ctx, evidenceFile, taskContext)
	if err != nil {
		return fail(err)
	}
	paths, err := config.CurrentInstallPaths()
	if err != nil {
		paths = config.InstallPaths{}
	}
	ctx.rulesDir = existingDir(paths.RulesDir)
	if err := process.WriteTaskFile(runtime, promptFile, promptBody, process.TaskFileTrailerFor(paths.RulesDir)); err != nil {
		return fail(err)
	}
	promptOnDisk, err := fs.ReadRegularFile(runtime, promptFile)
	if err != nil {
		return fail(err)
	}
	ctx.instruction, err = reviewInstruction(paths.RulesDir, ctx.role, promptFile)
	if err != nil {
		return fail(err)
	}
	if ctx.settings.stdin == config.ReviewStdinInstruction {
		if err := fs.WriteTextAtomic(runtime, stdinFile, ctx.instruction+"\n", false); err != nil {
			return fail(err)
		}
	}
	ctx.promptFilePaths = map[string]string{}
	for _, file := range ctx.settings.promptFiles {
		rendered, expErr := process.ExpandTemplate(file.Template, map[string]string{
			"inspection":      ctx.settings.inspectionRules,
			"prompt":          string(promptOnDisk),
			"role":            ctx.role,
			"report_language": ctx.reportLanguage,
			"root":            ctx.root,
			"runtime":         runtime,
			"output":          outputFile,
		}, config.ReviewPromptFilePlaceholders())
		if expErr != nil {
			return fail(newGateMsg(2, expErr.Error()))
		}
		dest := filepath.Join(runtime, filepath.FromSlash(file.Path))
		if err := fs.WriteTextAtomic(runtime, dest, rendered, false); err != nil {
			return fail(err)
		}
		abs, absErr := filepath.Abs(dest)
		if absErr != nil {
			return fail(absErr)
		}
		ctx.promptFilePaths[file.Name] = abs
	}
	if err := runtimeDir.GrantLocalGroupRead(readGroups); err != nil {
		return fail(err)
	}
	if ctx.archive == nil {
		for _, path := range []string{outputFile, stdoutFile, errorFile} {
			if err := fs.WriteTextAtomic(outputRoot, path, "", false); err != nil {
				return fail(err)
			}
		}
	}
	inv, processCWD, err := reviewerArguments(ctx, runtime, outputFile, promptFile)
	if err != nil {
		return fail(err)
	}

	var promptStream *os.File
	if ctx.settings.stdin == config.ReviewStdinInstruction {
		promptStream, err = fs.OpenRegularFileIfExists(runtime, stdinFile)
	} else {
		promptStream, err = os.OpenFile(os.DevNull, os.O_RDONLY, 0)
	}
	if err != nil {
		return fail(err)
	}
	defer promptStream.Close()
	stdoutStream, err := fs.OpenWritableRegularFile(outputRoot, stdoutFile)
	if err != nil {
		return fail(err)
	}
	defer stdoutStream.Close()
	errorStream, err := fs.OpenWritableRegularFile(outputRoot, errorFile)
	if err != nil {
		return fail(err)
	}
	defer errorStream.Close()

	reviewerStdout := stdoutStream
	if ctx.settings.output.Source == process.SourceStdout {
		out, openErr := fs.OpenWritableRegularFile(outputRoot, outputFile)
		if openErr != nil {
			return fail(openErr)
		}
		defer out.Close()
		reviewerStdout = out
	}

	if ctx.archive != nil {
		if err = ctx.archive.snapshotRuntime(runtime, largestEvidenceSection); err != nil {
			return fail(err)
		}
		if err = ctx.archive.phase("launching", "unknown"); err != nil {
			return fail(err)
		}
	}
	lp, err = launchProcess(inv, processCWD, promptStream, reviewerStdout, errorStream)
	if err != nil {
		if ctx.archive != nil {
			ctx.archive.run.LaunchStatus = "not_started"
		}
		return fail(newGate(127, "review.could_not_start_cli", ctx.settings.name, err.Error()))
	}
	reviewStarted = true
	if ctx.archive != nil {
		if err = ctx.archive.phase("running", "started"); err != nil {
			return fail(err)
		}
	}
	exitCode, timedOut = monitorProcess(ctx, outputRoot, lp, errorFile, abort)
	collection, collectErr := collect(exitCode == 0 && !timedOut)
	if collectErr != nil {
		return fail(collectErr)
	}
	if exitCode == 0 && collection.lingering {
		return fail(processRejection(ctx.settings.name, collection))
	}
	if timedOut || exitCode != 0 {
		outputPrinted = true
		printFile(outputRoot, errorFile, remarkStream())
		printFile(outputRoot, stdoutFile, reportStream())
		printFile(outputRoot, outputFile, reportStream())
		return exitCode
	}
	errorOutput, readErr := fs.ReadRegularFile(outputRoot, errorFile)
	if readErr != nil {
		return fail(readErr)
	}
	if len(errorOutput) > 0 {
		_, _ = remarkStream().Write(errorOutput)
		syncStream(remarkStream())
	}
	outputPrinted = true
	if err := parseReviewOutput(ctx, outputRoot, outputFile, stdoutFile); err != nil {
		return fail(err)
	}
	exitCode = 0
	return exitCode
}

func monitorProcess(ctx reviewContext, runtime string, lp *launchedProcess, errorFile string, abort <-chan os.Signal) (int, bool) {
	started := time.Now()
	nextCheck := started.Add(time.Duration(ctx.settings.checkInterval) * time.Second)
	attachTracker(ctx, lp)
	if abort == nil {
		abort = make(chan os.Signal)
	}
	for {
		observeTracker(lp)
		select {
		case <-lp.waitDone:
			observeTracker(lp)
			return waitExitCode(lp.waitErr, lp), false
		case sig := <-abort:
			return signalExitCode(sig), true
		default:
		}
		if time.Since(started) >= time.Duration(ctx.settings.maxRuntime)*time.Second {
			userError(config.Text("review.review_exceeded_seconds", ctx.settings.name, itoa(ctx.settings.maxRuntime)))
			return 124, true
		}
		now := time.Now()
		if !now.Before(nextCheck) {
			elapsed := int(now.Sub(started).Seconds())
			msg := config.Text("review.review_is_still_running_after_s", ctx.settings.name, itoa(elapsed))
			_, _ = io.WriteString(remarkStream(), msg+"\n")
			printErrorTail(runtime, errorFile)
			nextCheck = nextCheck.Add(time.Duration(ctx.settings.checkInterval) * time.Second)
		}
		remaining := max(time.Duration(ctx.settings.maxRuntime)*time.Second-time.Since(started), 10*time.Millisecond)
		timer := time.NewTimer(monitorSlice(ctx, remaining))
		select {
		case <-lp.waitDone:
			timer.Stop()
			observeTracker(lp)
			return waitExitCode(lp.waitErr, lp), false
		case sig := <-abort:
			timer.Stop()
			return signalExitCode(sig), true
		case <-timer.C:
			observeTracker(lp)
		}
	}
}

func signalExitCode(sig os.Signal) int {
	if s, ok := sig.(syscall.Signal); ok {
		return 128 + int(s)
	}
	return 130
}

func reviewInstruction(rulesDir, role, promptFile string) (string, error) {
	return process.TaskFileInstruction(rulesDir, "Perform the "+role+" review.", promptFile)
}
