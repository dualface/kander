package process

import (
	"context"
	"encoding/gob"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

const writerSupervisor = "KANDER_INTERNAL_WRITER_SUPERVISOR"

type writerCommand struct {
	Args, Env []string
	Dir       string
}

type writerResult struct {
	Started bool
	Drained bool
	Error   string
}

func init() {
	if os.Getenv(writerSupervisor) != strconv.Itoa(os.Getppid()) {
		return
	}
	peer, err := unix.GetsockoptUcred(3, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil || int(peer.Pid) != os.Getppid() || int(peer.Uid) != os.Getuid() {
		os.Exit(1)
	}
	unix.CloseOnExec(3)
	conn := os.NewFile(3, "writer")
	enc := gob.NewEncoder(conn)
	var req writerCommand
	if err := gob.NewDecoder(conn).Decode(&req); err != nil || len(req.Args) == 0 {
		os.Exit(1)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		var b [1]byte
		_, _ = conn.Read(b[:])
		cancel()
	}()
	started, drained, err := runWriter(ctx, req, enc)
	result := writerResult{Started: started, Drained: drained}
	if err != nil {
		result.Error = err.Error()
	}
	if enc.Encode(result) != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func runWriter(ctx context.Context, req writerCommand, enc *gob.Encoder) (bool, bool, error) {
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		return false, true, err
	}
	cmd := exec.CommandContext(ctx, req.Args[0], req.Args[1:]...)
	cmd.Env, cmd.Dir = req.Env, req.Dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return false, true, err
	}
	if err := enc.Encode(writerResult{Started: true}); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return true, false, err
	}
	waitErr := cmd.Wait()
	for {
		pid, wait := unix.Wait4(-1, nil, unix.WALL|unix.WNOHANG, nil)
		switch {
		case errors.Is(wait, unix.ECHILD):
			return true, true, waitErr
		case errors.Is(wait, unix.EINTR):
			continue
		case wait != nil:
			return true, false, errors.Join(waitErr, wait)
		case pid == 0:
			select {
			case <-ctx.Done():
				return true, false, errors.Join(waitErr, ctx.Err())
			case <-time.After(25 * time.Millisecond):
			}
		}
	}
}

func SuperviseWriter(ctx context.Context, cmd *exec.Cmd, started func() error) (launched, drained bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, true, err
	}
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return false, true, err
	}
	conn, child := os.NewFile(uintptr(pair[0]), "writer-host"), os.NewFile(uintptr(pair[1]), "writer-child")
	defer conn.Close()
	helper := exec.Command("/proc/self/exe")
	helper.Env = []string{writerSupervisor + "=" + strconv.Itoa(os.Getpid())}
	helper.Stdin, helper.Stdout, helper.Stderr = cmd.Stdin, cmd.Stdout, cmd.Stderr
	helper.ExtraFiles = []*os.File{child}
	err = helper.Start()
	_ = child.Close()
	if err != nil {
		return false, true, err
	}
	defer func() {
		_ = conn.Close()
		if wait := helper.Wait(); wait != nil {
			launched, drained, err = true, false, errors.Join(err, wait)
		}
	}()
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = unix.Shutdown(pair[0], unix.SHUT_WR)
		close(done)
	})
	defer func() {
		if !stop() {
			<-done
		}
	}()
	if err := gob.NewEncoder(conn).Encode(writerCommand{cmd.Args, cmd.Env, cmd.Dir}); err != nil {
		return true, false, err
	}
	decoder := gob.NewDecoder(conn)
	var result writerResult
	if err := decoder.Decode(&result); err != nil {
		return true, false, err
	}
	if result.Started {
		err = started()
		result = writerResult{}
		if recv := decoder.Decode(&result); recv != nil || !result.Started {
			return true, false, errors.Join(err, recv)
		}
	}
	if result.Error != "" {
		err = errors.Join(err, errors.New(result.Error))
	}
	return result.Started, result.Drained, errors.Join(err, ctx.Err())
}
