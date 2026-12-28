//go:build windows

package svcinstall

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	roInitMultithreaded = 1
	hrSOk               = 0x00000000
	hrSFalse            = 0x00000001
	hrRPCChangedMode    = 0x80010106
	hrCOEServerStopping = 0x80080008
	asyncStatusStarted  = 0
	asyncStatusComplete = 1
	asyncStatusCanceled = 2
	asyncStatusError    = 3
	activationStartup   = 1020
)

var (
	combaseDLL                     = windows.NewLazySystemDLL("combase.dll")
	procRoInitialize               = combaseDLL.NewProc("RoInitialize")
	procRoUninitialize             = combaseDLL.NewProc("RoUninitialize")
	procRoGetActivationFactory     = combaseDLL.NewProc("RoGetActivationFactory")
	procWindowsCreateString        = combaseDLL.NewProc("WindowsCreateString")
	procWindowsDeleteString        = combaseDLL.NewProc("WindowsDeleteString")
	procWindowsGetStringRawBuffer  = combaseDLL.NewProc("WindowsGetStringRawBuffer")
	kernel32MemDLL                 = windows.NewLazySystemDLL("kernel32.dll")
	procRtlMoveMemory              = kernel32MemDLL.NewProc("RtlMoveMemory")
	iidIStartupTaskStatics         = windows.GUID{Data1: 0xEE5B60BD, Data2: 0xA148, Data3: 0x41A7, Data4: [8]byte{0xB2, 0x6E, 0xE8, 0xB8, 0x8A, 0x1E, 0x62, 0xF8}}
	iidIAsyncInfo                  = windows.GUID{Data1: 0x00000036, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIAppInstanceStatics         = windows.GUID{Data1: 0x9D11E77F, Data2: 0x9EA6, Data3: 0x47AF, Data4: [8]byte{0xA6, 0xEC, 0x46, 0x78, 0x4C, 0x5B, 0xA2, 0x54}}
	iidIStartupTaskActivatedEvents = windows.GUID{Data1: 0x03B11A58, Data2: 0x5276, Data3: 0x4D91, Data4: [8]byte{0x86, 0x21, 0x54, 0x61, 0x18, 0x64, 0xD5, 0xFA}}
)

type iUnknownVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
}

type iInspectableVtbl struct {
	iUnknownVtbl
	GetIids             uintptr
	GetRuntimeClassName uintptr
	GetTrustLevel       uintptr
}

type iAsyncInfoVtbl struct {
	iInspectableVtbl
	GetId        uintptr
	GetStatus    uintptr
	GetErrorCode uintptr
	Cancel       uintptr
	Close        uintptr
}

type iAsyncInfo struct {
	vtbl *iAsyncInfoVtbl
}

type iAsyncOperationVtbl struct {
	iInspectableVtbl
	PutCompleted uintptr
	GetCompleted uintptr
	GetResults   uintptr
}

type iAsyncOperation struct {
	vtbl *iAsyncOperationVtbl
}

type iStartupTaskStaticsVtbl struct {
	iInspectableVtbl
	GetForCurrentPackageAsync uintptr
	GetAsync                  uintptr
}

type iStartupTaskStatics struct {
	vtbl *iStartupTaskStaticsVtbl
}

type iStartupTaskVtbl struct {
	iInspectableVtbl
	RequestEnableAsync uintptr
	Disable            uintptr
	GetState           uintptr
	GetTaskId          uintptr
}

type iStartupTask struct {
	vtbl *iStartupTaskVtbl
}

type iAppInstanceStaticsVtbl struct {
	iInspectableVtbl
	GetRecommendedInstance       uintptr
	GetActivatedEventArgs        uintptr
	FindOrRegisterInstanceForKey uintptr
	Unregister                   uintptr
	GetInstances                 uintptr
}

type iAppInstanceStatics struct {
	vtbl *iAppInstanceStaticsVtbl
}

type iActivatedEventArgsVtbl struct {
	iInspectableVtbl
	GetKind                   uintptr
	GetPreviousExecutionState uintptr
	GetSplashScreen           uintptr
}

type iActivatedEventArgs struct {
	vtbl *iActivatedEventArgsVtbl
}

type iStartupTaskActivatedEventArgsVtbl struct {
	iInspectableVtbl
	GetTaskId uintptr
}

type iStartupTaskActivatedEventArgs struct {
	vtbl *iStartupTaskActivatedEventArgsVtbl
}

func defaultMSIXStartupAPI() MSIXStartupAPI {
	return winRTStartupAPI{}
}

type winRTStartupAPI struct{}

func hresultError(op string, hr uintptr) error {
	code := uint32(hr)
	return fmt.Errorf("winrt %s failed: HRESULT 0x%08X", op, code)
}

func hrFailed(hr uintptr) bool {
	return int32(uint32(hr)) < 0
}

type winRTJob struct {
	ctx  context.Context
	fn   func() error
	done chan error
}

var (
	winRTWorkerOnce sync.Once
	winRTJobs       chan winRTJob
	winRTInitErr    error
)

func startWinRTWorker() {
	winRTWorkerOnce.Do(func() {
		ready := make(chan error, 1)
		ch := make(chan winRTJob)
		go func() {
			runtime.LockOSThread()
			if err := procRoInitialize.Find(); err != nil {
				ready <- fmt.Errorf("winrt unavailable: %w", err)
				return
			}
			hr, _, _ := procRoInitialize.Call(roInitMultithreaded)
			code := uint32(hr)
			switch code {
			case hrSOk, hrSFalse, hrRPCChangedMode:
			default:
				if hrFailed(hr) {
					ready <- hresultError("RoInitialize", hr)
					return
				}
			}
			ready <- nil
			for job := range ch {
				if err := job.ctx.Err(); err != nil {
					job.done <- err
					continue
				}
				job.done <- job.fn()
			}
		}()
		if err := <-ready; err != nil {
			winRTInitErr = err
			return
		}
		winRTJobs = ch
	})
}

func runWinRT(ctx context.Context, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	startWinRTWorker()
	if winRTInitErr != nil {
		return winRTInitErr
	}
	done := make(chan error, 1)
	select {
	case winRTJobs <- winRTJob{ctx: ctx, fn: fn, done: done}:
	case <-ctx.Done():
		return ctx.Err()
	}
	return <-done
}

func newHString(s string) (uintptr, error) {
	u16 := utf16.Encode([]rune(s))
	var ptr *uint16
	if len(u16) > 0 {
		ptr = &u16[0]
	}
	var hstr uintptr
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(ptr)), uintptr(len(u16)), uintptr(unsafe.Pointer(&hstr)))
	if hrFailed(hr) {
		return 0, hresultError("WindowsCreateString", hr)
	}
	return hstr, nil
}

func deleteHString(hstr uintptr) {
	if hstr != 0 {
		_, _, _ = procWindowsDeleteString.Call(hstr)
	}
}

func readHString(hstr uintptr) string {
	if hstr == 0 {
		return ""
	}
	var length uint32
	ptr, _, _ := procWindowsGetStringRawBuffer.Call(hstr, uintptr(unsafe.Pointer(&length)))
	if ptr == 0 || length == 0 {
		return ""
	}
	buf := make([]uint16, length)
	_, _, _ = procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), ptr, uintptr(length)*2)
	return syscall.UTF16ToString(buf)
}

func releaseCOM(obj uintptr, releaseFn uintptr) {
	if obj != 0 && releaseFn != 0 {
		_, _, _ = syscall.SyscallN(releaseFn, obj)
	}
}

func awaitAsyncOperation(ctx context.Context, op *iAsyncOperation) (func(), error) {
	var info *iAsyncInfo
	hr, _, _ := syscall.SyscallN(op.vtbl.QueryInterface, uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(&iidIAsyncInfo)), uintptr(unsafe.Pointer(&info)))
	if hrFailed(hr) || info == nil {
		return nil, hresultError("QueryInterface(IAsyncInfo)", hr)
	}
	cleanup := func() {
		_, _, _ = syscall.SyscallN(info.vtbl.Close, uintptr(unsafe.Pointer(info)))
		releaseCOM(uintptr(unsafe.Pointer(info)), info.vtbl.Release)
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var status int32
		hr, _, _ := syscall.SyscallN(info.vtbl.GetStatus, uintptr(unsafe.Pointer(info)), uintptr(unsafe.Pointer(&status)))
		if hrFailed(hr) {
			cleanup()
			return nil, hresultError("IAsyncInfo.get_Status", hr)
		}
		switch status {
		case asyncStatusComplete:
			return cleanup, nil
		case asyncStatusCanceled:
			cleanup()
			return nil, context.Canceled
		case asyncStatusError:
			var errCode uint32
			_, _, _ = syscall.SyscallN(info.vtbl.GetErrorCode, uintptr(unsafe.Pointer(info)), uintptr(unsafe.Pointer(&errCode)))
			cleanup()
			return nil, hresultError("IAsyncInfo.ErrorCode", uintptr(errCode))
		}
		select {
		case <-ctx.Done():
			_, _, _ = syscall.SyscallN(info.vtbl.Cancel, uintptr(unsafe.Pointer(info)))
			cleanup()
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func getActivationFactory(ctx context.Context, className uintptr, iid *windows.GUID, factory unsafe.Pointer) (uintptr, error) {
	const maxAttempts = 6
	var hr uintptr
	for attempt := range maxAttempts {
		hr, _, _ = procRoGetActivationFactory.Call(className, uintptr(unsafe.Pointer(iid)), uintptr(factory))
		if !hrFailed(hr) {
			return hr, nil
		}
		if uint32(hr) != hrCOEServerStopping || attempt+1 == maxAttempts {
			return hr, nil
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return hr, ctx.Err()
		case <-timer.C:
		}
	}
	return hr, nil
}

func getStartupTask(ctx context.Context, taskID string) (*iStartupTask, error) {
	className, err := newHString("Windows.ApplicationModel.StartupTask")
	if err != nil {
		return nil, err
	}
	defer deleteHString(className)

	var statics *iStartupTaskStatics
	hr, ctxErr := getActivationFactory(ctx, className, &iidIStartupTaskStatics, unsafe.Pointer(&statics))
	if ctxErr != nil {
		return nil, ctxErr
	}
	if hrFailed(hr) || statics == nil {
		return nil, hresultError("RoGetActivationFactory(StartupTask)", hr)
	}
	defer releaseCOM(uintptr(unsafe.Pointer(statics)), statics.vtbl.Release)

	idHStr, err := newHString(taskID)
	if err != nil {
		return nil, err
	}
	defer deleteHString(idHStr)

	var op *iAsyncOperation
	hr, _, _ = syscall.SyscallN(statics.vtbl.GetAsync, uintptr(unsafe.Pointer(statics)), idHStr, uintptr(unsafe.Pointer(&op)))
	if hrFailed(hr) || op == nil {
		return nil, hresultError("IStartupTaskStatics.GetAsync", hr)
	}
	defer releaseCOM(uintptr(unsafe.Pointer(op)), op.vtbl.Release)

	cleanup, err := awaitAsyncOperation(ctx, op)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	var task *iStartupTask
	hr, _, _ = syscall.SyscallN(op.vtbl.GetResults, uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(&task)))
	if hrFailed(hr) || task == nil {
		return nil, hresultError("IAsyncOperation<StartupTask>.GetResults", hr)
	}
	return task, nil
}

func mapWinRTStartupState(raw int32) MSIXStartupState {
	switch raw {
	case 0:
		return MSIXStartupDisabled
	case 1:
		return MSIXStartupDisabledByUser
	case 2:
		return MSIXStartupEnabled
	case 3:
		return MSIXStartupDisabledByPolicy
	case 4:
		return MSIXStartupEnabledByPolicy
	default:
		return MSIXStartupUnknown
	}
}

func readStartupTaskState(task *iStartupTask) (MSIXStartupState, error) {
	var raw int32
	hr, _, _ := syscall.SyscallN(task.vtbl.GetState, uintptr(unsafe.Pointer(task)), uintptr(unsafe.Pointer(&raw)))
	if hrFailed(hr) {
		return MSIXStartupUnknown, hresultError("IStartupTask.get_State", hr)
	}
	return mapWinRTStartupState(raw), nil
}

func (winRTStartupAPI) State(ctx context.Context, taskID string) (MSIXStartupState, error) {
	state := MSIXStartupUnknown
	err := runWinRT(ctx, func() error {
		task, err := getStartupTask(ctx, taskID)
		if err != nil {
			return err
		}
		defer releaseCOM(uintptr(unsafe.Pointer(task)), task.vtbl.Release)
		state, err = readStartupTaskState(task)
		return err
	})
	return state, err
}

func (winRTStartupAPI) Enable(ctx context.Context, taskID string) (MSIXStartupState, error) {
	state := MSIXStartupUnknown
	err := runWinRT(ctx, func() error {
		task, err := getStartupTask(ctx, taskID)
		if err != nil {
			return err
		}
		defer releaseCOM(uintptr(unsafe.Pointer(task)), task.vtbl.Release)
		current, err := readStartupTaskState(task)
		if err != nil {
			return err
		}
		state = current
		if current.AllowsLoginStart() || current.DisabledBySystem() {
			return nil
		}
		var op *iAsyncOperation
		hr, _, _ := syscall.SyscallN(task.vtbl.RequestEnableAsync, uintptr(unsafe.Pointer(task)), uintptr(unsafe.Pointer(&op)))
		if hrFailed(hr) || op == nil {
			return hresultError("IStartupTask.RequestEnableAsync", hr)
		}
		defer releaseCOM(uintptr(unsafe.Pointer(op)), op.vtbl.Release)
		cleanup, err := awaitAsyncOperation(ctx, op)
		if err != nil {
			return err
		}
		defer cleanup()
		var raw int32
		hr, _, _ = syscall.SyscallN(op.vtbl.GetResults, uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(&raw)))
		if hrFailed(hr) {
			return hresultError("IAsyncOperation<StartupTaskState>.GetResults", hr)
		}
		state = mapWinRTStartupState(raw)
		return nil
	})
	return state, err
}

func (winRTStartupAPI) Disable(ctx context.Context, taskID string) error {
	return runWinRT(ctx, func() error {
		task, err := getStartupTask(ctx, taskID)
		if err != nil {
			return err
		}
		defer releaseCOM(uintptr(unsafe.Pointer(task)), task.vtbl.Release)
		current, err := readStartupTaskState(task)
		if err != nil {
			return err
		}
		switch current {
		case MSIXStartupDisabled, MSIXStartupDisabledByUser, MSIXStartupDisabledByPolicy:
			return nil
		case MSIXStartupEnabledByPolicy:
			return &MSIXStartupBlockedError{TaskID: taskID, State: current, Action: "disable"}
		}
		hr, _, _ := syscall.SyscallN(task.vtbl.Disable, uintptr(unsafe.Pointer(task)))
		if hrFailed(hr) {
			return hresultError("IStartupTask.Disable", hr)
		}
		after, err := readStartupTaskState(task)
		if err != nil {
			return err
		}
		if after.AllowsLoginStart() {
			return &MSIXStartupBlockedError{TaskID: taskID, State: after, Action: "disable"}
		}
		return nil
	})
}

func MSIXStartupActivationTaskID() (string, bool) {
	var (
		taskID string
		found  bool
	)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = runWinRT(ctx, func() error {
		className, err := newHString("Windows.ApplicationModel.AppInstance")
		if err != nil {
			return err
		}
		defer deleteHString(className)
		var statics *iAppInstanceStatics
		hr, ctxErr := getActivationFactory(ctx, className, &iidIAppInstanceStatics, unsafe.Pointer(&statics))
		if ctxErr != nil || hrFailed(hr) || statics == nil {
			return nil
		}
		defer releaseCOM(uintptr(unsafe.Pointer(statics)), statics.vtbl.Release)
		var args *iActivatedEventArgs
		hr, _, _ = syscall.SyscallN(statics.vtbl.GetActivatedEventArgs, uintptr(unsafe.Pointer(statics)), uintptr(unsafe.Pointer(&args)))
		if hrFailed(hr) || args == nil {
			return nil
		}
		defer releaseCOM(uintptr(unsafe.Pointer(args)), args.vtbl.Release)
		var kind int32
		hr, _, _ = syscall.SyscallN(args.vtbl.GetKind, uintptr(unsafe.Pointer(args)), uintptr(unsafe.Pointer(&kind)))
		if hrFailed(hr) || kind != activationStartup {
			return nil
		}
		var startupArgs *iStartupTaskActivatedEventArgs
		hr, _, _ = syscall.SyscallN(args.vtbl.QueryInterface, uintptr(unsafe.Pointer(args)), uintptr(unsafe.Pointer(&iidIStartupTaskActivatedEvents)), uintptr(unsafe.Pointer(&startupArgs)))
		if hrFailed(hr) || startupArgs == nil {
			return nil
		}
		defer releaseCOM(uintptr(unsafe.Pointer(startupArgs)), startupArgs.vtbl.Release)
		var hstr uintptr
		hr, _, _ = syscall.SyscallN(startupArgs.vtbl.GetTaskId, uintptr(unsafe.Pointer(startupArgs)), uintptr(unsafe.Pointer(&hstr)))
		if hrFailed(hr) || hstr == 0 {
			return nil
		}
		defer deleteHString(hstr)
		taskID = readHString(hstr)
		found = taskID != ""
		return nil
	})
	return taskID, found
}
