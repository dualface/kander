package eventcmd

import (
	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
)

func NewCommand() *cobra.Command {
	return command.Group("events", newListCommand(), newTailCommand())
}
