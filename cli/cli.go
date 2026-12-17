package cli

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/client"
	core "github.com/dualface/kander/v2/internal/cli"
	_ "github.com/dualface/kander/v2/internal/commands"
	"github.com/dualface/kander/v2/internal/install"
)

type Options struct {
	Transport http.RoundTripper
	Commands  []*cobra.Command
	Install   InstallOptions
	NoWeb     bool
}

type InstallOptions struct {
	IgnoreHomebrewKander bool
	NoServer             bool
	NoWorkerService      bool
}

func NewRoot(options Options) (*cobra.Command, error) {
	root := core.NewRootWithOptions(core.RootOptions{NoWeb: options.NoWeb})
	root.InitDefaultHelpCmd()
	used := make(map[string]bool)
	for _, c := range root.Commands() {
		used[c.Name()] = true
		for _, alias := range c.Aliases {
			used[alias] = true
		}
	}
	for _, c := range options.Commands {
		if c == nil || c.Name() == "" || c.HasParent() {
			return nil, errors.New("each additional command must be named and unattached")
		}
		for _, name := range append([]string{c.Name()}, c.Aliases...) {
			if used[name] {
				return nil, fmt.Errorf("CLI command name or alias %q is already in use", name)
			}
			used[name] = true
		}
	}
	root.AddCommand(options.Commands...)
	if options.Transport != nil {
		client.SetDefaultTransport(options.Transport)
	}
	install.SetHostInstallPolicy(install.HostInstallPolicy(options.Install))
	return root, nil
}

func Execute(root *cobra.Command, arguments []string) int { return core.Execute(root, arguments) }

func Run(arguments []string) int { return core.Run(arguments) }
