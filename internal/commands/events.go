package commands

import (
	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/eventcmd"
)

func init() {
	cli.Register(eventcmd.NewCommand)
}
