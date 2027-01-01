//go:build windows

package install

import (
	"os"
	"os/exec"
	"os/signal"
)

var (
	handoffExit         = os.Exit
	handoffSignalNotify = signal.Notify
	handoffSignalStop   = signal.Stop
)

func defaultHandoff(dest string, argv, env []string) error {
	var args []string
	if len(argv) > 1 {
		args = argv[1:]
	}
	cmd := exec.Command(dest, args...)
	if len(argv) > 0 {
		cmd.Args = argv
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = env
	sigCh := make(chan os.Signal, 1)
	handoffSignalNotify(sigCh, os.Interrupt)
	defer handoffSignalStop(sigCh)
	err := cmd.Run()
	if err != nil && cmd.ProcessState == nil {
		return err
	}
	code := 1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	handoffExit(code)
	return nil
}
