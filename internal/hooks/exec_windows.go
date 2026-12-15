//go:build windows

package hooks

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"github.com/dualface/kander/v2/internal/process"
	"golang.org/x/sys/windows"
)

const windowsWaitGrace = 5 * time.Second

// runProcessGroup launches inv inside a Windows Job Object configured with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE. The child starts suspended and joins the
// job before resuming so descendants cannot escape termination on timeout.
func runProcessGroup(ctx context.Context, inv process.ProcessInvocation, cwd string, stdinData []byte, output io.Writer) (err error, timedOut bool) {
	if err := ctx.Err(); err != nil {
		return err, errors.Is(err, context.DeadlineExceeded)
	}

	job, err := createExecJobObject()
	if err != nil {
		return err, false
	}
	defer func() {
		_ = windows.CloseHandle(job)
	}()

	cmd := exec.Command(inv.Argv[0], inv.Argv[1:]...)
	cmd.Dir = cwd
	cmd.Env = flattenExecEnv(inv.Env)
	cmd.Stdin = bytes.NewReader(stdinData)
	cmd.Stdout = output
	cmd.Stderr = output
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_SUSPENDED | windows.CREATE_NEW_PROCESS_GROUP,
	}

	if err := cmd.Start(); err != nil {
		return err, false
	}

	if err := assignAndResumeInJob(ctx, job, uint32(cmd.Process.Pid)); err != nil {
		_ = windows.TerminateJobObject(job, 1)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err, errors.Is(err, context.DeadlineExceeded)
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	select {
	case waitErr := <-waitDone:
		return waitErr, false
	case <-ctx.Done():
		ctxErr := ctx.Err()
		_ = windows.TerminateJobObject(job, 1)
		select {
		case <-waitDone:
		case <-time.After(windowsWaitGrace):
		}
		return ctxErr, errors.Is(ctxErr, context.DeadlineExceeded)
	}
}

func createExecJobObject() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		return 0, errors.Join(err, windows.CloseHandle(job))
	}
	return job, nil
}

func assignAndResumeInJob(ctx context.Context, job windows.Handle, pid uint32) (retErr error) {
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return err
	}
	assignErr := windows.AssignProcessToJobObject(job, proc)
	closeErr := windows.CloseHandle(proc)
	if assignErr != nil || closeErr != nil {
		return errors.Join(assignErr, closeErr)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer func() {
		retErr = errors.Join(retErr, windows.CloseHandle(snapshot))
	}()
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.OwnerProcessID != pid {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			return err
		}
		_, resumeErr := windows.ResumeThread(thread)
		return errors.Join(resumeErr, windows.CloseHandle(thread))
	}
	return errors.Join(errors.New("exec hook process primary thread not found"), err)
}
