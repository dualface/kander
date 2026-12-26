package check

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/liveness"
)

func init() { cli.Register(NewCommand) }

type options struct {
	base   string
	commit string
	source string
	head   string
}

func (opt options) validate(mode string) *CheckError {
	switch {
	case mode == checkDelivery && strings.TrimSpace(opt.base) == "":
		return usageErr(t("check.missing_base"))
	case mode == checkOverlap && strings.TrimSpace(opt.source) == "":
		return usageErr(t("check.missing_source"))
	case mode == checkDelivery && strings.TrimSpace(opt.commit) == "":
		return usageErr(t("check.missing_flag_value", "--commit"))
	case mode == checkOverlap && strings.TrimSpace(opt.head) == "":
		return usageErr(t("check.missing_flag_value", "--head"))
	}
	return nil
}

func usageErr(message string) *CheckError {
	return &CheckError{Code: errCodeUsage, Message: message}
}

func NewCommand() *cobra.Command {
	var all bool
	c := command.RequireProject(&cobra.Command{
		Use:  "check [task-id...]",
		Args: cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, tasks []string) error { return command.Exit(liveness.RunCheckRemote(tasks, all)) },
	})
	c.Flags().BoolVar(&all, "all", false, "")
	c.AddCommand(newModeCommand(checkDelivery), newModeCommand(checkOverlap))
	return c
}

func newModeCommand(mode string) *cobra.Command {
	opt := options{commit: "HEAD", head: "HEAD"}
	c := &cobra.Command{
		Use:  mode,
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error {
			if parseErr := opt.validate(mode); parseErr != nil {
				return command.UsageText(escapeText(parseErr.Message))
			}
			return command.Exit(runMode(mode, opt))
		},
	}
	if mode == checkDelivery {
		command.Once(c.Flags(), &opt.base, "base", "")
		command.Once(c.Flags(), &opt.commit, "commit", "")
	} else {
		command.Once(c.Flags(), &opt.source, "source", "")
		command.Once(c.Flags(), &opt.head, "head", "")
	}
	return c
}

func runMode(mode string, opt options) int {
	ctx, cancel := context.WithTimeout(context.Background(), gitOverallLimit)
	defer cancel()
	git := newGitRunner(nil)
	switch mode {
	case checkDelivery:
		result, code := runDelivery(ctx, git, opt.base, opt.commit)
		return writeResult(result, result.Status, result.Error, func() string { return humanDelivery(result) }, code)
	default:
		result, code := runOverlap(ctx, git, opt.source, opt.head)
		return writeResult(result, result.Status, result.Error, func() string { return humanOverlap(result) }, code)
	}
}

func failure(info *CheckError) error {
	code := "check_" + strings.ReplaceAll(info.Code, "-", "_")
	return command.Coded(code, errors.New(info.Message))
}

func writeResult(result any, status string, checkErr *CheckError, human func() string, code int) int {
	if command.JSON() {
		if status == statusError {
			return command.FailStatus(code, failure(checkErr))
		}
		return command.ResultStatus(result, code)
	}
	text := human()
	if status == statusError {
		fmt.Fprint(os.Stderr, text)
		return code
	}
	fmt.Fprint(os.Stdout, text)
	return code
}
