package commands

import (
	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/hookcmd"
)

func init() {
	cli.Register(hookcmd.NewCommand)
}
