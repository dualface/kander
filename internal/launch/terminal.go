package launch

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/terminal/builtin"
)

func autoUnresolvedError() error {
	if runtimeWindows() {
		if backend, ok := terminal.Lookup(builtin.HerdrCore); ok && !terminal.SupportsPlatform(backend, true) {
			return launchError("launch.auto_cannot_be_resolved_only_herdr_on_windows")
		}
		return launchError(
			"launch.auto_cannot_be_resolved_not_in_herdr_on_windows",
		)
	}
	return launchError(
		"launch.auto_cannot_be_resolved_not_currently_in_herdr_or",
	)
}

func resolveBackgroundStartLauncher() (string, error) {
	if backend, ok := terminal.ResolveBackground(runtimeWindows(), process.Getenv, lookPath); ok {
		return backend.Name(), nil
	}
	return "", autoUnresolvedError()
}

func resolveStartLauncher(launcher string, allowBackground bool) (string, error) {
	if launcher != terminal.Auto {
		return launcher, nil
	}
	if backend, ok := terminal.ResolveAuto(runtimeWindows(), process.Getenv); ok {
		return backend.Name(), nil
	}
	if allowBackground {
		if backend, ok := terminal.ResolveBackground(runtimeWindows(), process.Getenv, lookPath); ok {
			return backend.Name(), nil
		}
	}
	return "", autoUnresolvedError()
}

func prepareLaunch(launcher, project, command string) (LaunchPlan, error) {
	return prepareLaunchFor(launcher, project, command, false)
}

func prepareLaunchFor(launcher, project, command string, allowBackground bool) (LaunchPlan, error) {
	return prepareLaunchWithOptions(launcher, project, command, launchPrepareOptions{AllowBackground: allowBackground})
}

func prepareLaunchWithOptions(launcher, project, command string, opts launchPrepareOptions) (LaunchPlan, error) {
	if runtimeWindows() && terminal.HasCapability(launcher, func(c terminal.Capabilities) bool { return c.POSIXOnly }) {
		if launcher == builtin.HerdrCore {
			return LaunchPlan{}, launchError("terminal.platform_unsupported_posix", launcher)
		}
		return LaunchPlan{}, launchError(
			"launch.windows_does_not_support_the_launcher_use_console_or", launcher,
		)
	}
	if launcher == terminal.Auto && opts.OriginAuthID != "" && opts.OriginHome != "" {
		if plan, ok := tryPrepareOriginAffinity(opts, project, command); ok {
			return plan, nil
		}
		resolved, err := resolveBackgroundStartLauncher()
		if err != nil {
			return LaunchPlan{}, err
		}
		return prepareResolvedLaunch(resolved, project, command)
	}
	resolved, err := resolveStartLauncher(launcher, opts.AllowBackground)
	if err != nil {
		return LaunchPlan{}, err
	}
	return prepareResolvedLaunch(resolved, project, command)
}

func prepareResolvedLaunch(resolved, project, command string) (LaunchPlan, error) {
	plan := LaunchPlan{Launcher: resolved}
	if err := refuseTerminalLauncher(plan); err != nil {
		return LaunchPlan{}, err
	}
	target, err := plan.backend().Prepare(terminal.PrepareRequest{
		Project:  project,
		Command:  command,
		Windows:  runtimeWindows(),
		LookPath: lookPath,
		Getenv:   process.Getenv,
		TTY:      func() bool { return stdinIsTTY() && stdoutIsTTY() && stderrIsTTY() },
	})
	if err != nil {
		return LaunchPlan{}, err
	}
	plan.Target = target
	return plan, nil
}

func orNA(v string) string {
	if v == "" {
		return "N/A"
	}
	return v
}

func launchInvocation(plan LaunchPlan, program process.AgentProgram, arguments []string) (process.ProcessInvocation, error) {
	if plan.capabilities().Container {
		return newShellInvocation(program, arguments, nil)
	}
	return newInvocation(program, arguments, nil)
}

func paneCommand(inv process.ProcessInvocation) (string, error) {
	reject := rejectPaneControlChars
	if runtimeWindows() {
		reject = rejectTypedControlChars
	}
	for _, value := range inv.Argv {
		if err := reject(value); err != nil {
			return "", err
		}
	}
	for _, value := range inv.ShellEnv {
		if err := reject(value); err != nil {
			return "", err
		}
	}
	if !runtimeWindows() {
		argv := inv.Argv
		if len(inv.ShellEnv) > 0 {
			prefix := make([]string, 0, 1+len(inv.ShellEnv)+len(inv.Argv))
			prefix = append(prefix, "env")
			for _, name := range slices.Sorted(maps.Keys(inv.ShellEnv)) {
				prefix = append(prefix, name+"="+inv.ShellEnv[name])
			}
			argv = append(prefix, inv.Argv...)
		}
		return posixJoin(argv), nil
	}
	for _, name := range terminal.ForwardedEnv() {
		if err := reject(os.Getenv(name)); err != nil {
			return "", err
		}
	}
	return powershellJoin(inv.Argv, inv.ShellEnv), nil
}

func rejectPaneControlChars(value string) error {
	if strings.ContainsAny(value, "\r\n\x00") {
		return launchError("launch.agent_command_contains_a_control_character")
	}
	return nil
}

func rejectTypedControlChars(value string) error {
	if err := rejectPaneControlChars(value); err != nil {
		return err
	}
	if strings.ContainsFunc(value, unicode.IsControl) {
		return launchError("launch.agent_command_contains_a_typed_control_character")
	}
	return nil
}

func powershellJoin(argv []string, shellEnv map[string]string) string {
	if len(argv) == 0 {
		return ""
	}
	parts := make([]string, 0, len(shellEnv)+len(argv)+1)
	for _, name := range slices.Sorted(maps.Keys(shellEnv)) {
		parts = append(parts, "$env:"+name+"="+terminal.PowerShellQuote(shellEnv[name])+";")
	}
	parts = append(parts, "&")
	for _, a := range argv {
		parts = append(parts, terminal.PowerShellQuote(a))
	}
	return strings.Join(parts, " ")
}

func posixJoin(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = posixQuote(a)
	}
	return strings.Join(parts, " ")
}

func posixQuote(s string) string {
	if s == "" {
		return "''"
	}
	if regexp.MustCompile(`^[A-Za-z0-9_./:=+-]+$`).MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}
