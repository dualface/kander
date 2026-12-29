package remote

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/version"
)

// GitVersionWarning is advisory. Keep the probe independent of the caller's
// operation budget and never include subprocess diagnostics in the notice.
func GitVersionWarning() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return checkGitVersion(ctx)
}

func checkGitVersion(ctx context.Context) string {
	git, err := process.LookPath("git")
	if errors.Is(err, exec.ErrNotFound) {
		return config.Text("remote.git_missing", minimalGit)
	}
	if err != nil {
		return config.Text("remote.git_version_unknown")
	}
	result, err := probe.CaptureWithEnvDirLimit(ctx, git, []string{"--version"}, process.Environ(), "", 4096)
	if err != nil || result.Code != 0 || result.Overflow {
		return config.Text("remote.git_version_unknown")
	}
	return gitVersionWarning(strings.TrimSpace(result.Stdout))
}

// Compare only the upstream version, without the Git for Windows build
// number or the Apple Git build identifier.
var gitVersionLine = regexp.MustCompile(`^git version ([0-9]+\.[0-9]+(?:\.[0-9]+)?)(?:\.windows\.[0-9]+| \(Apple Git-[0-9.]+\))?$`)

func gitVersionWarning(line string) string {
	match := gitVersionLine.FindStringSubmatch(line)
	if match == nil {
		return config.Text("remote.git_version_unknown")
	}
	base := match[1]
	if strings.Count(base, ".") == 1 {
		base += ".0"
	}
	if !version.Valid(base) {
		return config.Text("remote.git_version_unknown")
	}
	switch {
	case version.Compare(base, "2.31.0") < 0:
		return config.Text("remote.git_legacy_paths", match[1], minimalGit)
	case version.Compare(base, minimalGit+".0") < 0:
		return config.Text("remote.git_legacy_merge", match[1], minimalGit)
	default:
		return ""
	}
}
