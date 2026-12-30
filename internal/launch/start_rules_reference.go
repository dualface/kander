package launch

import (
	"context"
	"os/exec"
	"strings"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/process"
)

const CodeRulesReferenceMissing = "rules_reference_missing"

const noticeRulesCheckSkipped = "project_rules_check_skipped"

type startReferenceCheck struct {
	cwd     string
	agent   string
	local   bool
	skipped bool
}

func (c *startReferenceCheck) check(ctx context.Context, commit, branch string) error {
	if c.skipped {
		return nil
	}
	main, err := config.MainWorktree(c.cwd)
	if err != nil {
		return err
	}
	if main == "" {
		return nil
	}
	paths, err := config.GlobalInstallPaths()
	if err != nil {
		return err
	}
	if _, applicable := install.ProjectRulesApplicable(c.agent); !applicable {
		c.skipped = true
		reason := config.Text("projectrules.start_skip_no_rules_file")
		command.Notify(noticeRulesCheckSkipped, config.Text("projectrules.start_check_skipped", c.agent, reason))
		return nil
	}
	if commit == "" {
		head, err := gitTreeOutput(ctx, c.cwd, "rev-parse", "--verify", "HEAD^{commit}")
		if err != nil {
			return err
		}
		commit, branch = strings.TrimSpace(string(head)), "HEAD"
	}
	gap, err := install.MissingProjectReferenceInTree(c.agent, paths, main, commitTreeReader(ctx, c.cwd, commit))
	if err != nil {
		return err
	}
	if gap.File == "" {
		return nil
	}
	suffix := ""
	if c.local {
		suffix = "_local"
	}
	if gap.Absent {
		return command.Coded(CodeRulesReferenceMissing, launchError("projectrules.start_reference_files_missing"+suffix, gap.File, branch, commit, gap.Fallback))
	}
	return command.Coded(CodeRulesReferenceMissing, launchError("projectrules.start_reference_missing"+suffix, gap.File, branch, commit))
}

func commitTreeReader(ctx context.Context, dir, commit string) install.TreeReader {
	return func(rel string) (install.TreeFile, error) {
		out, err := gitTreeOutput(ctx, dir, "ls-tree", "--full-tree", "-z", commit, "--", rel)
		if err != nil {
			return install.TreeFile{}, err
		}
		meta, name, ok := strings.Cut(strings.TrimSuffix(string(out), "\x00"), "\t")
		fields := strings.Fields(meta)
		if !ok || name != rel || len(fields) != 3 {
			return install.TreeFile{}, nil
		}
		if fields[1] == "tree" || fields[1] == "commit" {
			return install.TreeFile{NotFile: true}, nil
		}
		if fields[1] != "blob" {
			return install.TreeFile{}, nil
		}
		data, err := gitTreeOutput(ctx, dir, "cat-file", "blob", fields[2])
		if err != nil {
			return install.TreeFile{}, err
		}
		return install.TreeFile{Data: data, Symlink: fields[0] == "120000", Found: true}, nil
	}
}

func gitTreeOutput(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := process.CommandContext(ctx, "git", append([]string{"--literal-pathspecs", "-C", dir}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok && len(exit.Stderr) > 0 {
			return nil, launchError("launch.value", strings.Join(args[:1], " "), strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, err
	}
	return out, nil
}
