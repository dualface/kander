package process

import (
	"slices"
	"strings"
	"testing"
)

// exclusionCases names one variable per entry of the exclusion table: the entry itself, or for a
// prefix entry a name the prefix matches. The table must equal the user's list plus the
// additions of leader decision L-1130-1; its exceptions are checked separately.
var exclusionCases = map[string]string{
	"TERM": "TERM", "TERM_PROGRAM": "TERM_PROGRAM", "TERM_PROGRAM_VERSION": "TERM_PROGRAM_VERSION",
	"TERM_BG": "TERM_BG", "COLORTERM": "COLORTERM", "COLORFGBG": "COLORFGBG", "VTE_VERSION": "VTE_VERSION",
	"WT_SESSION": "WT_SESSION", "PWD": "PWD", "OLDPWD": "OLDPWD", "SHLVL": "SHLVL", "_": "_",
	"COLUMNS": "COLUMNS", "LINES": "LINES", "TMUX": "TMUX", "TMUX_PANE": "TMUX_PANE",
	"HC_*": "HC_TERMINAL_ID", "HERDR_*": "HERDR_PANE_ID", "LUVUS_*": "LUVUS_PANE_ID",
	"DISPLAY": "DISPLAY", "WAYLAND_DISPLAY": "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS": "DBUS_SESSION_BUS_ADDRESS",
	"XDG_SESSION_*": "XDG_SESSION_TYPE", "QT_ACCESSIBILITY": "QT_ACCESSIBILITY", "SSH_*": "SSH_AUTH_SOCK",
	"GPG_AGENT_INFO": "GPG_AGENT_INFO", "STARSHIP_*": "STARSHIP_SESSION_KEY", "CLAUDECODE": "CLAUDECODE",
	"CLAUDE_CODE_*": "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_PID": "CLAUDE_PID", "AI_AGENT": "AI_AGENT",
	"KANDER_*": "KANDER_ENV_MARK", "VIRTUAL_ENV": "VIRTUAL_ENV", "CONDA_*": "CONDA_PREFIX",
	"DIRENV_*": "DIRENV_DIR", "NVM_BIN": "NVM_BIN", "PYENV_VERSION": "PYENV_VERSION",
}

func TestExclusionTableEntries(t *testing.T) {
	if len(excludedVariables) != len(exclusionCases) {
		t.Fatalf("the table has %d entries, the cases %d", len(excludedVariables), len(exclusionCases))
	}
	for _, entry := range excludedVariables {
		name, ok := exclusionCases[entry]
		if !ok {
			t.Errorf("entry %s has no case", entry)
			continue
		}
		t.Run(entry, func(t *testing.T) {
			if !ExcludedVariable(name, false) {
				t.Errorf("%s is not excluded", name)
			}
			if !ExcludedVariable(strings.ToLower(name), true) {
				t.Errorf("%s is not excluded with case folding", strings.ToLower(name))
			}
			if got := FilterResolvedEnvironment([]string{name + "=x", "PATH=/bin"}, false); !slices.Equal(got, []string{"PATH=/bin"}) {
				t.Errorf("filter kept %v", got)
			}
		})
	}
}

func TestExclusionExceptionsAndUserVariablesStay(t *testing.T) {
	for _, name := range []string{"HC_SOCKET", "HC_SESSION", "HERDR_SOCKET_PATH", "DSH_HOME", "ANDROID_HOME", "PATH", "GITHUB_TOKEN", "TERMINFO", "SSHPASS_FILE"} {
		if ExcludedVariable(name, false) {
			t.Errorf("%s is excluded", name)
		}
	}
	// Case folding only applies when asked for: a lower-case name is another variable elsewhere.
	if ExcludedVariable("term", false) {
		t.Error("term is excluded without case folding")
	}
}

func TestFilterDropsUnnamedEntries(t *testing.T) {
	got := FilterResolvedEnvironment([]string{"=C:=C:\\x", "=", "Path=C:\\bin", "noequals"}, true)
	if !slices.Equal(got, []string{"Path=C:\\bin", "noequals"}) {
		t.Fatalf("got %v", got)
	}
}

func TestServiceFilterKeepsTheSetOfTheWorkerKind(t *testing.T) {
	service := []string{
		"PATH=/bin", "TMUX=/tmp/t", "TMUX_PANE=%1", "HC_TERMINAL_ID=t1", "HC_SOCKET=/s", "VIRTUAL_ENV=/v",
		"SSH_AUTH_SOCK=/a", "DISPLAY=:0", "KANDER_CLIENT_HOME=/h", "HERDR_SOCKET_PATH=/hs",
	}
	managed := FilterServiceEnvironment(service, true, false)
	if want := []string{"PATH=/bin", "HC_SOCKET=/s", "SSH_AUTH_SOCK=/a", "DISPLAY=:0", "KANDER_CLIENT_HOME=/h", "HERDR_SOCKET_PATH=/hs"}; !slices.Equal(managed, want) {
		t.Errorf("managed: got %v, want %v", managed, want)
	}
	unmanaged := FilterServiceEnvironment(service, false, false)
	if want := []string{"PATH=/bin", "TMUX=/tmp/t", "HC_SOCKET=/s", "KANDER_CLIENT_HOME=/h", "HERDR_SOCKET_PATH=/hs"}; !slices.Equal(unmanaged, want) {
		t.Errorf("unmanaged: got %v, want %v", unmanaged, want)
	}
	if got, want := KeptServiceEntries(service, false, false), []string{"TMUX=/tmp/t", "HC_SOCKET=/s", "KANDER_CLIENT_HOME=/h", "HERDR_SOCKET_PATH=/hs"}; !slices.Equal(got, want) {
		t.Errorf("unmanaged kept: got %v, want %v", got, want)
	}
	if got, want := KeptServiceEntries(service, true, false), []string{"SSH_AUTH_SOCK=/a", "DISPLAY=:0", "KANDER_CLIENT_HOME=/h"}; !slices.Equal(got, want) {
		t.Errorf("managed kept: got %v, want %v", got, want)
	}
}

// A comparison of a terminal environment with a worker's ignores the excluded names and every
// name a worker kind keeps from its service environment, exceptions of the table included.
func TestSessionOrServiceVariable(t *testing.T) {
	for _, name := range []string{"SSH_AUTH_SOCK", "DISPLAY", "TMUX", "HC_SOCKET", "HERDR_SOCKET_PATH", "KANDER_MANAGED", "VIRTUAL_ENV", "TERM"} {
		if !SessionOrServiceVariable(name, false) {
			t.Errorf("%s is compared", name)
		}
	}
	for _, name := range []string{"PATH", "HOME", "GITHUB_TOKEN", "ANDROID_HOME"} {
		if SessionOrServiceVariable(name, false) {
			t.Errorf("%s is not compared", name)
		}
	}
	if !SessionOrServiceVariable("ssh_auth_sock", true) || SessionOrServiceVariable("ssh_auth_sock", false) {
		t.Error("case folding")
	}
}
