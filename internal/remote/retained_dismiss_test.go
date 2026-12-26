package remote

import (
	"os"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
)

const (
	dismissMember      = "20261118-dismiss-member-task"
	dismissMemberExec  = "member-exec"
	dismissCoordinator = "coordinator-exec"
)

type dismissFixture struct {
	session *Session
	task    api.Task
}

func bindProcess(t *testing.T, execution, coordinator string) {
	t.Helper()
	for name, value := range map[string]string{EnvExecutionID: execution, EnvCoordinatorExecutionID: coordinator} {
		t.Setenv(name, value)
		if value == "" {
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func useLanguage(t *testing.T, lang string) {
	t.Helper()
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	t.Setenv(config.EnvLang, lang)
	t.Setenv(config.EnvLangCLI, "1")
	config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
}

func TestUseLanguageRestoresTheSelection(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument(nil)
	t.Run("select", func(t *testing.T) { useLanguage(t, "ja") })
	if got := config.CLILanguage(); got != "" {
		t.Fatalf("CLILanguage() = %q after the subtest, want empty", got)
	}
}

func wantRefusal(lang, condition string, args ...any) string {
	return i18n.Text(lang, "remote.local_execution_refused", i18n.Text(lang, "remote.local_execution_required"), i18n.Text(lang, "remote.local_execution."+condition, args...))
}

func newDismissFixture(t *testing.T) dismissFixture {
	t.Helper()
	useLanguage(t, "en")
	connection, err := client.New("http://example.invalid", "host-a")
	if err != nil {
		t.Fatal(err)
	}
	session := &Session{Client: connection, ServerURL: "http://example.invalid", Info: api.Project{ID: "dismiss-project", Name: "dismiss"}, Home: t.TempDir()}
	task := api.Task{TaskID: dismissMember, State: "done", Text: "# Task\n\n- OWNER: claude\n- SESSION: claude session-1\n- WINDOW: herdr:w1:t8:w1:p8\n", Claim: &api.ClaimView{ClientID: "host-a", ExecutionID: dismissMemberExec, Generation: 3, Status: api.ClaimReleased}}
	member := Credential{ServerURL: session.ServerURL, ClientID: "host-a", ProjectID: session.Info.ID, TaskID: dismissMember, ExecutionID: dismissMemberExec, Generation: 3, Token: "member-token", Session: "claude session-1", Window: "herdr:w1:t8:w1:p8"}
	if err := session.SaveCredential(member); err != nil {
		t.Fatal(err)
	}
	if err := RemoveCredential(session.Home, member); err != nil {
		t.Fatal(err)
	}
	return dismissFixture{session: session, task: task}
}

func requireRefusal(t *testing.T, err error, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("the resolution was accepted")
	}
	text := err.Error()
	if !strings.HasPrefix(text, config.Text("remote.local_execution_required")) {
		t.Fatalf("refusal does not start with the common sentence: %s", text)
	}
	for _, fragment := range want {
		if !strings.Contains(text, fragment) {
			t.Fatalf("refusal lacks %q: %s", fragment, text)
		}
	}
	if strings.Contains(text, "member-token") {
		t.Fatalf("refusal leaks a token: %s", text)
	}
}

func TestRetainedForDismissRequiresTaskExecution(t *testing.T) {
	f := newDismissFixture(t)
	for _, exec := range []string{"", dismissMemberExec} {
		bindProcess(t, exec, "")
		got, err := f.session.RetainedForDismiss(f.task)
		if err != nil || got.ExecutionID != dismissMemberExec || got.Generation != f.task.Claim.Generation {
			t.Fatalf("retained execution %v: %v", got, err)
		}
		bindProcess(t, exec, dismissCoordinator)
		_, err = f.session.RetainedForDismiss(f.task)
		requireRefusal(t, err, RefusalText(RefusalBoundExecution, RefusalValue(exec), dismissMemberExec))
	}
	bindProcess(t, "another-execution", "")
	_, err := f.session.RetainedForDismiss(f.task)
	requireRefusal(t, err, "another-execution", dismissMemberExec)
}

func TestRetainedRefusesClaimsThatAreNotThisHosts(t *testing.T) {
	f := newDismissFixture(t)
	bindProcess(t, "", "")
	noClaim := f.task
	noClaim.Claim = nil
	_, err := f.session.Retained(noClaim)
	requireRefusal(t, err, dismissMember)
	for _, lang := range []string{"en", "cn", "ja"} {
		useLanguage(t, lang)
		badTask := f.task
		badTask.TaskID = "bad task"
		_, err = f.session.Retained(badTask)
		if want := wantRefusal(lang, RefusalInvalidIdentity, i18n.Text(lang, "remote.local_execution.label_task_id"), `"bad task"`); err == nil || err.Error() != want {
			t.Fatalf("%s: refusal %v, want %q", lang, err, want)
		}
		badExecution := f.task
		badExecution.Claim = &api.ClaimView{ClientID: "host-a", ExecutionID: "bad execution", Generation: 3}
		_, err = f.session.Retained(badExecution)
		if want := wantRefusal(lang, RefusalInvalidIdentity, i18n.Text(lang, "remote.local_execution.label_claim_execution_id"), `"bad execution"`); err == nil || err.Error() != want {
			t.Fatalf("%s: refusal %v, want %q", lang, err, want)
		}
	}
	useLanguage(t, "en")
	foreign := f.task
	foreign.Claim = &api.ClaimView{ClientID: "host-z", ExecutionID: dismissMemberExec, Generation: 3}
	_, err = f.session.Retained(foreign)
	requireRefusal(t, err, "host-z", "host-a")
	mismatch := f.task
	mismatch.Claim = &api.ClaimView{ClientID: "host-a", ExecutionID: dismissMemberExec, Generation: 9}
	_, err = f.session.RetainedForDismiss(mismatch)
	requireRefusal(t, err, ".json", dismissMemberExec, "generation 9")
}

func TestRefusalConditionsRenderTheirValuesInEveryLanguage(t *testing.T) {
	conditions := map[string]int{
		RefusalNoClaim: 1, RefusalInvalidIdentity: 2, RefusalForeignClient: 2, RefusalBoundExecution: 2,
		RefusalRetainedMismatch: 3,
		RefusalSceneMismatch:    4, RefusalSelfClaimed: 2, RefusalRecordMismatch: 1, RefusalSessionInvalid: 1,
		RefusalTaskChanged: 2, RefusalPaneStale: 2,
	}
	if len(conditions) != 11 {
		t.Fatalf("expected 11 conditions, have %d", len(conditions))
	}
	fragments := map[string]int{"label_task_id": 0, "label_claim_execution_id": 0, "record_owner": 2, "record_session": 2, "change_revision": 2, "change_state": 2, "change_claim_removed": 0, "change_claim_execution": 2, "change_claim_generation": 2}
	for _, lang := range []string{"en", "cn", "ja"} {
		check := func(key string, count int) {
			t.Helper()
			args := make([]any, count)
			for i := range args {
				args[i] = "sentinel-" + string(rune('a'+i))
			}
			text := i18n.Text(lang, key, args...)
			if text == key {
				t.Fatalf("%s has no %s entry", lang, key)
			}
			for _, arg := range args {
				if !strings.Contains(text, arg.(string)) {
					t.Fatalf("%s %s drops %v: %s", lang, key, arg, text)
				}
			}
		}
		for condition, count := range conditions {
			check("remote.local_execution."+condition, count)
		}
		for fragment, count := range fragments {
			check("remote.local_execution."+fragment, count)
		}
		check("remote.local_execution.value_empty", 0)
		check("remote.local_execution_refused", 2)
		check("remote.execution_target_gone", 2)
	}
}
