package servicecmd

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	procenv "github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

var serviceRunExecutable = os.Executable

func newRunCommand() *cobra.Command {
	var login string
	var check bool
	var logPath string
	var clientHome string
	c := &cobra.Command{
		Use:    "run",
		Hidden: true,
		Args: func(_ *cobra.Command, args []string) error {
			if err := command.NoJSON(); err != nil {
				return err
			}
			if login != "" {
				if _, ok := svcinstall.ParseKind(login); !ok || len(args) != 0 || logPath != "" || clientHome != "" {
					return command.UsageText("invalid service login invocation")
				}
				return nil
			}
			if check || !isValidLogPath(logPath) {
				return command.UsageText("kander service run requires an absolute --log path")
			}
			if clientHome != "" && !isValidAbsPath(clientHome) {
				return command.UsageText("kander service run requires an absolute --client-home path")
			}
			if !validServiceTargetArgs(args) {
				return command.UsageText("kander service run accepts only worker or server start --foreground")
			}
			return nil
		},
		RunE: func(c *cobra.Command, args []string) error {
			if login != "" {
				k := svcinstall.Kind(login)
				inst, found, err := svcinstall.Lookup(c.Context(), k)
				if err != nil {
					return command.Exit(command.Fail(err))
				}
				if !found {
					return command.Exit(command.Fail(&svcinstall.ForeignError{Location: svcinstall.Location(k)}))
				}
				return command.Exit(runLogin(k, inst, check))
			}
			return command.Exit(runService(logPath, clientHome, args))
		},
	}
	flags := c.Flags()
	if runtime.GOOS == "windows" {
		flags.StringVar(&login, "login", "", "")
		flags.BoolVar(&check, "check", false, "")
	}
	flags.StringVar(&logPath, "log", "", "")
	flags.StringVar(&clientHome, "client-home", "", "")
	const description = "kander service run is a command Kander runs internally."
	c.SetHelpFunc(func(c *cobra.Command, _ []string) { fmt.Fprintln(c.OutOrStdout(), description) })
	c.SetUsageFunc(func(c *cobra.Command) error {
		_, err := fmt.Fprint(c.ErrOrStderr(), description)
		return err
	})
	return c
}

func hasControlRune(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

func isValidAbsPath(path string) bool {
	if path == "" || hasControlRune(path) {
		return false
	}
	return filepath.IsAbs(path)
}

func isValidLogPath(path string) bool {
	if !isValidAbsPath(path) {
		return false
	}
	if strings.HasSuffix(path, "/") || strings.HasSuffix(path, `\`) {
		return false
	}
	clean := filepath.Clean(path)
	return filepath.Dir(clean) != clean
}

func validServiceTargetArgs(args []string) bool {
	if len(args) == 0 {
		return false
	}
	for _, arg := range args {
		if hasControlRune(arg) {
			return false
		}
	}
	if len(args) == 1 && args[0] == "worker" {
		return true
	}
	if len(args) < 3 || args[0] != "server" || args[1] != "start" || args[2] != "--foreground" {
		return false
	}
	for i := 3; i < len(args); i++ {
		arg := args[i]
		if name, _, hasEq := strings.Cut(arg, "="); hasEq {
			switch name {
			case "--data", "--listen", "--ttl", "--renew":
				continue
			default:
				return false
			}
		}
		switch arg {
		case "--data", "--listen", "--ttl", "--renew":
			if i+1 >= len(args) {
				return false
			}
			i++
		default:
			return false
		}
	}
	return true
}

func sameEnvName(a, b string, foldCase bool) bool {
	if foldCase {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func serviceRunEnv(env []string, foldCase bool, clientHome string) []string {
	filtered := env
	if clientHome != "" {
		filtered = make([]string, 0, len(env))
		for _, entry := range env {
			name, _, _ := strings.Cut(entry, "=")
			if sameEnvName(name, config.EnvClientHome, foldCase) {
				continue
			}
			filtered = append(filtered, entry)
		}
	}
	extra := []string{procenv.EnvManaged + "=1"}
	if clientHome != "" {
		extra = append(extra, config.EnvClientHome+"="+clientHome)
	}
	return procenv.DaemonEnvironmentOf(filtered, extra...)
}

func runService(logPath, clientHome string, targetArgs []string) int {
	exe, err := serviceRunExecutable()
	if err != nil {
		return command.Fail(err)
	}
	return launchService(exe, logPath, clientHome, targetArgs, false)
}

func launchService(exe, logPath, clientHome string, targetArgs []string, detach bool) int {
	workDir := filepath.Dir(logPath)
	if err := os.MkdirAll(filepath.Dir(workDir), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, "kander service run:", err)
		return 1
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(workDir), workDir, true); err != nil {
		fmt.Fprintln(os.Stderr, "kander service run:", err)
		return 1
	}
	log, err := fs.OpenAppendFile(workDir, logPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "kander service run:", err)
		return 1
	}
	cmd := procenv.Command(exe, targetArgs...)
	cmd.Dir = workDir
	cmd.Stdout = log.File
	cmd.Stderr = log.File
	cmd.Env = serviceRunEnv(os.Environ(), runtime.GOOS == "windows", clientHome)
	if detach {
		procenv.Detach(cmd)
	}
	if err := cmd.Start(); err != nil {
		_ = log.Close()
		fmt.Fprintln(os.Stderr, "kander service run:", err)
		return 1
	}
	_ = log.Close()
	if detach {
		_ = cmd.Process.Release()
		return 0
	}
	if err := cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if code := exitErr.ExitCode(); code > 0 {
				return code
			}
		}
		fmt.Fprintln(os.Stderr, "kander service run:", err)
		return 1
	}
	return 0
}

func runLogin(k svcinstall.Kind, inst svcinstall.Installed, check bool) int {
	s := inst.Spec
	exe, err := serviceRunExecutable()
	if err != nil {
		return command.Fail(err)
	}
	if !sameLoginExecutable(exe, s.Executable) {
		entry, entryErr := globalEntry()
		if entryErr != nil {
			return command.Fail(entryErr)
		}
		if !sameLoginExecutable(entry, s.Executable) {
			return command.Fail(errors.New(config.Text("service.executable_not_entry", s.Executable, entry, k)))
		}
		exe = entry
	}
	if inst.Manager != svcinstall.LoginManager || !inst.Managed ||
		!isValidLogPath(s.LogPath) || (s.ClientHome != "" && !isValidAbsPath(s.ClientHome)) || !validServiceTargetArgs(s.Args) || s.Args[0] != string(k) {
		return command.Fail(&svcinstall.ForeignError{Location: inst.Location})
	}
	if check {
		return 0
	}
	return launchService(exe, s.LogPath, s.ClientHome, s.Args, true)
}

func sameLoginExecutable(a, b string) bool {
	if samePath(a, b) {
		return true
	}
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}
