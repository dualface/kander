//go:build !windows

package svcinstall

import "context"

type unsupportedMSIXStartupAPI struct{}

func defaultMSIXStartupAPI() MSIXStartupAPI {
	return unsupportedMSIXStartupAPI{}
}

func (unsupportedMSIXStartupAPI) State(context.Context, string) (MSIXStartupState, error) {
	return MSIXStartupUnknown, &MSIXNotPackagedError{}
}

func (unsupportedMSIXStartupAPI) Enable(context.Context, string) (MSIXStartupState, error) {
	return MSIXStartupUnknown, &MSIXNotPackagedError{}
}

func (unsupportedMSIXStartupAPI) Disable(context.Context, string) error {
	return &MSIXNotPackagedError{}
}

func MSIXStartupActivationTaskID() (string, bool) {
	return "", false
}
