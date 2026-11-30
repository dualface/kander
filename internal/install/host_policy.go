package install

import (
	"sync/atomic"
	"testing"
)

// HostInstallPolicy limits the install behavior owned by an embedding host.
// Production code only enables fields, before executing commands.
type HostInstallPolicy struct {
	IgnoreHomebrewKander bool
	NoServer             bool
	NoWorkerService      bool
}

var hostInstallPolicy atomic.Pointer[HostInstallPolicy]

// CurrentHostInstallPolicy returns a copy of the process-wide install policy.
func CurrentHostInstallPolicy() HostInstallPolicy {
	if p := hostInstallPolicy.Load(); p != nil {
		return *p
	}
	return HostInstallPolicy{}
}

// SetHostInstallPolicy enables the true fields of p for the rest of the process.
// False fields leave the existing policy unchanged. Only cli.NewRoot calls it
// in production, after validating the host's commands.
func SetHostInstallPolicy(p HostInstallPolicy) {
	for {
		previous := hostInstallPolicy.Load()
		next := p
		if previous != nil {
			next.IgnoreHomebrewKander = next.IgnoreHomebrewKander || previous.IgnoreHomebrewKander
			next.NoServer = next.NoServer || previous.NoServer
			next.NoWorkerService = next.NoWorkerService || previous.NoWorkerService
		}
		if hostInstallPolicy.CompareAndSwap(previous, &next) {
			return
		}
	}
}

// RestoreHostInstallPolicyForTest restores the current policy when t finishes.
// Tests that change the process policy must not run in parallel.
func RestoreHostInstallPolicyForTest(t testing.TB) {
	t.Helper()
	previous := hostInstallPolicy.Load()
	t.Cleanup(func() { hostInstallPolicy.Store(previous) })
}
