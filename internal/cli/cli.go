package cli

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/dualface/kander/v2/internal/agentcmd"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/next"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicecmd"
	"github.com/dualface/kander/v2/internal/terminalcheck"
	"github.com/dualface/kander/v2/internal/version"
)

var builders []func() *cobra.Command

func Register(build func() *cobra.Command) { builders = append(builders, build) }

var DefaultRunner func() int

var (
	isMSIXStartupActivation = servicecmd.IsMSIXStartupActivation
	runMSIXStartup          = servicecmd.RunMSIXStartup
)

func init() {
	Register(menu.NewDoctorCommand)
	Register(menu.NewConfigCommand)
	Register(newVersionCommand)
	Register(menu.NewInstallCommand)
	Register(servicecmd.NewCommand)
	Register(install.NewUninstallCommand)
	Register(terminalcheck.NewCommand)
	Register(agentcmd.NewCommand)
	Register(remote.NewInitCommand)
	Register(remote.NewShowCommand)
	Register(next.NewCommand)
	Register(remote.NewNewCommand)
	Register(remote.NewAssignCommand)
	Register(remote.NewDecisionCommand)
	Register(remote.NewResidualCommand)
	Register(remote.NewUpdateCommand)
	Register(remote.NewMoveCommand)
	Register(remote.NewPickCommand)
	Register(remote.NewConfirmCommand)
	Register(remote.NewGuardWriteCommand)
	Register(remote.NewRequestCommand)
	Register(remote.NewHostCommand)
	Register(remote.NewOrderCommand)
}

func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:  "version",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error {
			if command.JSON() {
				return command.Exit(command.Result(struct {
					Version string `json:"version"`
				}{version.String()}))
			}
			fmt.Fprintln(os.Stdout, "kander "+version.String())
			return nil
		},
	}
}

type RootOptions struct{ NoWeb bool }

func NewRoot() *cobra.Command { return NewRootWithOptions(RootOptions{}) }

func NewRootWithOptions(options RootOptions) *cobra.Command {
	root := command.NewRoot()
	root.PersistentFlags().Var(languageValue{}, "lang", "")
	root.RunE = func(*cobra.Command, []string) error {
		if err := command.NoJSON(); err != nil {
			return err
		}
		if isMSIXStartupActivation() {
			return command.Exit(runMSIXStartup())
		}
		if DefaultRunner == nil {
			return command.UsageText("")
		}
		return command.Exit(DefaultRunner())
	}
	seen := map[string]bool{}
	for _, build := range builders {
		c := build()
		if options.NoWeb && c.Name() == "web" {
			continue
		}
		if seen[c.Name()] {
			panic("cli: command registered twice: " + c.Name())
		}
		seen[c.Name()] = true
		root.AddCommand(c)
	}
	command.GateProject(root, remote.CheckProject)
	command.BeforeRun(root, startupMaintenance)
	preserveEmptyOverlayForReadOnlyCommands(root)
	return root
}

type languageValue struct{}

func (languageValue) String() string { return "" }
func (languageValue) Type() string   { return "lang" }
func (languageValue) Set(raw string) error {
	if !slices.Contains(config.Languages, raw) {
		return command.Usage("cli.error_lang_must_be_cn_or_en", strings.Join(config.Languages, ", "))
	}
	return nil
}

func Run(arguments []string) int {
	return Execute(NewRoot(), arguments)
}

func Execute(root *cobra.Command, arguments []string) int {
	args := arguments
	if len(args) > 0 {
		args = args[1:]
	}
	config.ApplyLanguageArgument(languageArguments(root, args))
	return command.Execute(root, args)
}

func languageArguments(root *cobra.Command, args []string) []string {
	target, _, err := root.Find(args)
	if err != nil || target.DisableFlagParsing {
		target = root
	}
	var selected string
	var flags pflag.FlagSet
	flags.Init("lang", pflag.ContinueOnError)
	flags.SetInterspersed(true)
	flags.SetOutput(io.Discard)
	flags.ParseErrorsAllowlist.UnknownFlags = true
	add := func(f *pflag.Flag) {
		if flags.Lookup(f.Name) != nil {
			return
		}
		flags.AddFlag(&pflag.Flag{
			Name:        f.Name,
			Shorthand:   f.Shorthand,
			NoOptDefVal: f.NoOptDefVal,
			Value:       &scanValue{kind: f.Value.Type(), selected: &selected, record: f.Name == "lang"},
		})
	}
	target.LocalFlags().VisitAll(add)
	target.InheritedFlags().VisitAll(add)

	if flags.Lookup("help") == nil {
		flags.BoolP("help", "h", false, "")
	}
	_ = flags.Parse(args)
	if selected == "" {
		return nil
	}
	return []string{"kander", "--lang", selected}
}

type scanValue struct {
	kind     string
	selected *string
	record   bool
}

func (v *scanValue) String() string { return "" }
func (v *scanValue) Type() string   { return v.kind }
func (v *scanValue) Set(raw string) error {
	if v.record {
		*v.selected = raw
	}
	return nil
}
