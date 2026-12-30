package process

import (
	"slices"
	"testing"
)

func TestDaemonEnvironmentDropsOnlyTheExecutionAndManagedVariables(t *testing.T) {
	env := []string{"PATH=/bin", EnvExecutionID + "=exec-1", EnvAutoDismiss + "=exec-1", "KANDER_CLIENT_HOME=/home/c", EnvCoordinatorExecutionID + "=exec-2", EnvStartOrder + "=so-1", EnvStartAuth + "=sa-1", EnvManaged + "=1", EnvMSIXOwner + "=Kander.LocalTest_abc", "EMPTY=", "kander_execution_id=lower", "kander_start_auth=lower-sa", "kander_msix_owner=lower-owner"}
	got := daemonEnvironment(env, false, []string{"KANDER_CLIENT_HOME=/other"})
	want := []string{"PATH=/bin", "KANDER_CLIENT_HOME=/home/c", "EMPTY=", "kander_execution_id=lower", "kander_start_auth=lower-sa", "kander_msix_owner=lower-owner", "KANDER_CLIENT_HOME=/other"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	folded := daemonEnvironment(env, true, nil)
	if slices.Contains(folded, "kander_execution_id=lower") || slices.Contains(folded, "kander_start_auth=lower-sa") || slices.Contains(folded, "kander_msix_owner=lower-owner") || len(folded) != 3 {
		t.Fatalf("Windows ignores the case of a name: %v", folded)
	}
}

func TestDaemonEnvironmentReadsTheProcessEnvironment(t *testing.T) {
	t.Setenv(EnvExecutionID, "exec-1")
	t.Setenv(EnvCoordinatorExecutionID, "exec-2")
	t.Setenv(EnvStartAuth, "sa-1")
	t.Setenv(EnvMSIXOwner, "Kander.LocalTest_abc")
	t.Setenv("KANDER_KEEP_ME", "yes")
	got := DaemonEnvironment("EXTRA=1")
	for _, entry := range got {
		if entry == EnvExecutionID+"=exec-1" || entry == EnvCoordinatorExecutionID+"=exec-2" || entry == EnvStartAuth+"=sa-1" || entry == EnvMSIXOwner+"=Kander.LocalTest_abc" {
			t.Fatalf("an execution or managed variable leaked: %q", entry)
		}
	}
	if !slices.Contains(got, "KANDER_KEEP_ME=yes") || got[len(got)-1] != "EXTRA=1" {
		t.Fatalf("other variables stay and extra comes last: %v", got)
	}
}
