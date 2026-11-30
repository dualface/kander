package remote

import (
	"os"
	"testing"

	"github.com/dualface/kander/v2/internal/install"
)

func TestDetachedWorkerExecutableHonorsHostHomebrewPolicy(t *testing.T) {
	install.RestoreHostInstallPolicyForTest(t)
	brew := install.BrewKander{Link: "/test-brew/bin/kander"}
	install.SetBrewKanderForTest(t, brew, true)
	if got, err := detachedWorkerExecutable(); err != nil || got != brew.Link {
		t.Fatalf("default executable=%q %v", got, err)
	}
	install.SetHostInstallPolicy(install.HostInstallPolicy{IgnoreHomebrewKander: true})
	want, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := detachedWorkerExecutable(); err != nil || got != want {
		t.Fatalf("host executable=%q %v, want %s", got, err, want)
	}
}
