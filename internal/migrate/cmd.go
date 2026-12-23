package migrate

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
)

func NewCommand() *cobra.Command {
	var guide bool
	var scanDir string
	var fromDir string
	c := &cobra.Command{
		Use:  "migrate",
		Args: command.Args(0, 0),
		RunE: func(c *cobra.Command, _ []string) error {
			scanSet := c.Flags().Changed("scan")
			fromSet := c.Flags().Changed("from")
			if guide && (scanSet || fromSet) {
				return command.Usage("migrate.flag_conflict_guide")
			}
			if scanSet && fromSet {
				return command.Usage("migrate.flag_conflict_scan_from")
			}
			if scanSet {
				if strings.TrimSpace(scanDir) == "" {
					return command.Usage("migrate.scan_dir_invalid")
				}
				if _, err := expandDir(scanDir); err != nil {
					return command.Usage("migrate.scan_dir_invalid")
				}
			}
			if fromSet {
				if strings.TrimSpace(fromDir) == "" {
					return command.Usage("migrate.scan_dir_invalid")
				}
				_, ok, err := InspectExplicitProjectDir(context.Background(), fromDir)
				if err != nil {
					return command.Usage("migrate.manual_path_not_v1", fromDir, err.Error())
				}
				if !ok {
					return command.Usage("migrate.manual_path_not_v1", fromDir, "kanban/")
				}
			}
			if guide {
				doc := BuildGuide()
				if command.JSON() {
					return command.Exit(command.Result(doc))
				}
				fmt.Fprintln(os.Stdout, FormatGuide(doc))
				return nil
			}
			if command.JSON() {
				return command.Interactive(config.Text("migrate.interactive_required"))
			}
			if err := install.RequireInteractive(); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return command.Exit(1)
			}
			res, err := Run(context.Background(), RunOptions{
				UI:      install.TerminalWizardUI{},
				ScanDir: scanDir,
				FromDir: fromDir,
				Out:     os.Stdout,
				Err:     os.Stderr,
				ErrTTY:  term.IsTerminal(int(os.Stderr.Fd())),
			})
			if err != nil {
				if res.GuideRecordErr == nil {
					fmt.Fprintln(os.Stderr, err)
				}
				return command.Exit(1)
			}
			if res.Cancelled || (fromSet && res.HasFailure()) {
				return command.Exit(1)
			}
			return nil
		},
	}
	c.Flags().BoolVar(&guide, "guide", false, "")
	c.Flags().StringVar(&scanDir, "scan", "", "")
	c.Flags().StringVar(&fromDir, "from", "", "")
	return c
}
