// Package cli builds and runs the same command tree as the Kander executable.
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

// Options let the host extend the command tree and install a process-wide
// transport for newly created Kander clients.
type Options struct {
	// Transport, when non-nil, becomes the default for subsequent client.New
	// calls. A nil transport leaves the process default unchanged.
	Transport http.RoundTripper
	// Commands contains new top-level commands not attached to another tree.
	Commands []*cobra.Command
	// Install limits the installation behavior for this embedding host.
	Install InstallOptions
}

// InstallOptions lets an embedding host disable installation behavior.
// The zero value preserves the standard Kander behavior. These controls do not
// restrict explicit kander service commands.
type InstallOptions struct {
	// IgnoreHomebrewKander disables all Homebrew kander lookups, other-binary
	// warnings and refusals, and Homebrew entry selection for install, doctor,
	// startup, uninstall, service definitions and detached workers. It applies
	// process-wide when NewRoot returns a nil error; false leaves the process
	// state unchanged. The host must build the tree with the same controls at
	// every process entry, including this executable's worker and server commands.
	IgnoreHomebrewKander bool
	// NoServer disables server installation, start, stop and probes in the install
	// steps, server.url writes there, server questions and connection tests in the
	// wizard, and server probes in startup checks and pending-upgrade detection.
	// It applies process-wide when NewRoot returns a nil error; false leaves the
	// process state unchanged. The host must build the tree with the same controls
	// at every process entry, including this executable's worker and server commands.
	NoServer bool
	// NoWorkerService disables worker service installation, start and restart in
	// the install steps and worker inclusion in pending upgrades. Doctor reports
	// the background worker instead. Existing definitions remain installed and
	// EnsureWorker may still start them. It applies process-wide when NewRoot
	// returns a nil error; false leaves the process state unchanged. The host must
	// build the tree with the same controls at every process entry, including this
	// executable's worker and server commands.
	NoWorkerService bool
}

// NewRoot builds the complete Kander command tree and adds the host's
// commands. Duplicate command names or aliases return an error before any
// extension is attached, a transport installed, or install controls enabled.
func NewRoot(options Options) (*cobra.Command, error) {
	root := core.NewRoot()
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

// Execute runs a root from NewRoot with os.Args-shaped arguments. It applies
// the CLI's language and output handling and returns the exit code.
func Execute(root *cobra.Command, arguments []string) int { return core.Execute(root, arguments) }

// Run builds and executes the standard Kander tree using os.Args-shaped
// arguments. It returns the exit code without exiting the host process.
func Run(arguments []string) int { return core.Run(arguments) }
