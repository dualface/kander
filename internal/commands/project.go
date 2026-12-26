package commands

import (
	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
)

func init() {
	cli.Register(func() *cobra.Command { return remote.NewProjectCommand(server.ListProjectsOffline) })
}
