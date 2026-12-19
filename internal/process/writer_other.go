//go:build !linux

package process

import (
	"context"
	"os/exec"
)

func SuperviseWriter(context.Context, *exec.Cmd, WriterSink, func() error) (bool, bool, error) {
	return false, false, ErrProcessUnsupported
}
