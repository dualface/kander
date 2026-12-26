package process

import "strings"

// excludedVariables is the one list of the variables that never enter the base environment of
// the worker from the resolved user environment: the variables of one terminal session and of
// one project. Everything else of the user environment stays, credentials included; the user
// chose exclusion over a list of allowed names. A trailing `*` matches a prefix. Names compare
// exactly, except on Windows where they ignore case.
var excludedVariables = []string{
	// Session: terminal and shell state.
	"TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "TERM_BG", "COLORTERM", "COLORFGBG", "VTE_VERSION", "WT_SESSION",
	"PWD", "OLDPWD", "SHLVL", "_", "COLUMNS", "LINES",
	// Session: the terminal multiplexers and launchers of one pane.
	"TMUX", "TMUX_PANE", "HC_*", "HERDR_*", "LUVUS_*",
	// Session: the desktop session.
	"DISPLAY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS", "XDG_SESSION_*", "QT_ACCESSIBILITY",
	// Session: the agents of one login.
	"SSH_*", "GPG_AGENT_INFO",
	"STARSHIP_*",
	// Session: the agent and Kander process that runs in the session.
	"CLAUDECODE", "CLAUDE_CODE_*", "CLAUDE_PID", "AI_AGENT", "KANDER_*",
	// Project: an activated environment of one project.
	"VIRTUAL_ENV", "CONDA_*", "DIRENV_*", "NVM_BIN", "PYENV_VERSION",
}

// excludedExceptions match a prefix of excludedVariables and still stay: they name the server a
// terminal CLI talks to, which is a setting of the user, not of one session.
var excludedExceptions = []string{"HC_SOCKET", "HC_SESSION", "HERDR_SOCKET_PATH"}

// managedServiceKept are the excluded variables a managed worker keeps from its service
// environment: the service manager provides them, so they are stable for the user, and a fixed
// SSH agent socket of the service manager is how a worker's Git reaches an SSH agent.
var managedServiceKept = []string{
	"DISPLAY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS", "XDG_SESSION_*", "QT_ACCESSIBILITY",
	"SSH_AUTH_SOCK", "GPG_AGENT_INFO", "KANDER_*",
}

// unmanagedServiceKept are the excluded variables a worker no service manager started keeps
// from its environment, which is the environment of a terminal session: only the variables that
// locate the terminal server it delivers to, besides Kander's own.
var unmanagedServiceKept = []string{"HC_SOCKET", "HC_SESSION", "HERDR_SOCKET_PATH", "TMUX", "KANDER_*"}

// ExcludedVariable reports whether name is in the exclusion table and not one of its exceptions.
func ExcludedVariable(name string, foldCase bool) bool {
	return matchesAny(name, excludedVariables, foldCase) && !matchesAny(name, excludedExceptions, foldCase)
}

// SessionOrServiceVariable reports whether name is in the exclusion table or in a set a worker
// keeps from its service environment. The value of such a name in the worker's base environment
// comes from the service environment or from no environment, never from the user's, so a
// comparison of a terminal environment with a worker's ignores it.
func SessionOrServiceVariable(name string, foldCase bool) bool {
	return ExcludedVariable(name, foldCase) || matchesAny(name, managedServiceKept, foldCase) || matchesAny(name, unmanagedServiceKept, foldCase)
}

// FilterResolvedEnvironment returns the entries of a resolved user environment that are not
// excluded. Entries without a name, and on Windows the hidden `=X:` entries, are dropped too.
func FilterResolvedEnvironment(env []string, foldCase bool) []string {
	return filterEnvironment(env, nil, foldCase)
}

// FilterServiceEnvironment returns the entries of the worker's own environment that may enter
// its base environment: the excluded ones are dropped unless the worker kind keeps them.
func FilterServiceEnvironment(env []string, managed, foldCase bool) []string {
	return filterEnvironment(env, serviceKept(managed), foldCase)
}

// KeptServiceEntries returns the entries of the worker's own environment whose names the worker
// kind keeps although the exclusion table names them, plus the exceptions it keeps: the entries a
// resolved environment is completed with.
func KeptServiceEntries(env []string, managed, foldCase bool) []string {
	kept := serviceKept(managed)
	out := make([]string, 0, len(kept))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if name != "" && matchesAny(name, kept, foldCase) {
			out = append(out, entry)
		}
	}
	return out
}

func serviceKept(managed bool) []string {
	if managed {
		return managedServiceKept
	}
	return unmanagedServiceKept
}

func filterEnvironment(env, kept []string, foldCase bool) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if name == "" || (ExcludedVariable(name, foldCase) && !matchesAny(name, kept, foldCase)) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func matchesAny(name string, patterns []string, foldCase bool) bool {
	if foldCase {
		name = strings.ToUpper(name)
	}
	for _, pattern := range patterns {
		if foldCase {
			pattern = strings.ToUpper(pattern)
		}
		if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
			if strings.HasPrefix(name, prefix) {
				return true
			}
		} else if name == pattern {
			return true
		}
	}
	return false
}
