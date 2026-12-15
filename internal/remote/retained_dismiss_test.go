package remote

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
)

const (
	dismissGroup       = "20261118-dismiss-group"
	dismissMember      = "20261118-dismiss-member-task"
	dismissMemberExec  = "member-exec"
	dismissCoordinator = "coordinator-exec"
	dismissToken       = "private-group-token"
)

type dismissFixture struct {
	session *Session
	task    api.Task
}

// bindProcess sets both execution variables explicitly so the test never
// inherits the bindings of the agent that runs it; an empty value is unset.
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

// useLanguage selects the language config.Text renders in: en, cn or ja.
func useLanguage(t *testing.T, lang string) {
	t.Helper()
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	t.Setenv(config.EnvLang, lang)
	t.Setenv(config.EnvLangCLI, "1")
	config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
}

func TestUseLanguageRestoresTheSelection(t *testing.T) {
	// Start from a known empty override, whatever ran before this test.
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	config.ApplyLanguageArgument(nil)
	t.Run("select", func(t *testing.T) { useLanguage(t, "ja") })
	if got := config.CLILanguage(); got != "" {
		t.Fatalf("CLILanguage() = %q after the subtest, want empty", got)
	}
}

// wantRefusal renders the whole refusal the way LocalExecutionRefused must,
// from the catalog of lang alone.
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
	task := api.Task{TaskID: dismissMember, State: "done", Text: "# Member\n\n- TASK_GROUP: " + dismissGroup + "\n- OWNER: claude\n- SESSION: claude session-1\n- WINDOW: herdr:w1:t8:w1:p8\n", Claim: &api.ClaimView{ClientID: "host-a", ExecutionID: dismissMemberExec, Generation: 3, Status: api.ClaimReleased}}
	member := Credential{ServerURL: session.ServerURL, ClientID: "host-a", ProjectID: session.Info.ID, TaskID: dismissMember, ExecutionID: dismissMemberExec, Generation: 3, Token: "member-token", Session: "claude session-1", Window: "herdr:w1:t8:w1:p8"}
	if err := session.SaveCredential(member); err != nil {
		t.Fatal(err)
	}
	if err := RemoveCredential(session.Home, member); err != nil {
		t.Fatal(err)
	}
	return dismissFixture{session: session, task: task}
}

func (f dismissFixture) groupCredential() Credential {
	return Credential{ResourceKind: "group", ServerURL: f.session.ServerURL, ClientID: "host-a", ProjectID: f.session.Info.ID, TaskID: dismissGroup, ExecutionID: dismissCoordinator, Generation: 1, Token: dismissToken}
}

func (f dismissFixture) saveGroup(t *testing.T, change func(*Credential)) Credential {
	t.Helper()
	c := f.groupCredential()
	if change != nil {
		change(&c)
	}
	if err := f.session.SaveCredential(c); err != nil {
		t.Fatal(err)
	}
	return c
}

func (f dismissFixture) groupPath() string {
	return filepath.Join(credentialDir(f.session.Home, f.session.ServerURL, f.session.Info.ID, dismissGroup), dismissCoordinator+".json")
}

func (f dismissFixture) standaloneTask() api.Task {
	task := f.task
	task.Text = strings.Replace(task.Text, "- TASK_GROUP: "+dismissGroup, "- TASK_GROUP:", 1)
	return task
}

func (f dismissFixture) sessionContext() ExecutionContext {
	return ExecutionContext{
		ServerURL:   f.session.ServerURL,
		ClientID:    "host-a",
		ProjectID:   f.session.Info.ID,
		ExecutionID: dismissCoordinator,
		Tasks:       []string{dismissMember},
	}
}

func (f dismissFixture) saveSession(t *testing.T, change func(*ExecutionContext)) ExecutionContext {
	t.Helper()
	ctx := f.sessionContext()
	if change != nil {
		change(&ctx)
	}
	if err := SaveExecutionContext(f.session.Home, ctx); err != nil {
		t.Fatal(err)
	}
	return ctx
}

func (f dismissFixture) sessionPath() string {
	return executionContextPath(f.session.Home, f.session.ServerURL, f.session.Info.ID, dismissCoordinator)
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
	if strings.Contains(text, dismissToken) || strings.Contains(text, "member-token") {
		t.Fatalf("refusal leaks a token: %s", text)
	}
}

func TestRetainedForDismissAcceptsTheCoordinatorOfTheMembersGroup(t *testing.T) {
	f := newDismissFixture(t)
	f.saveGroup(t, nil)
	bindProcess(t, dismissCoordinator, dismissCoordinator)
	got, err := f.session.RetainedForDismiss(f.task)
	if err != nil || got.ExecutionID != dismissMemberExec || got.Generation != 3 || got.Window != "herdr:w1:t8:w1:p8" || got.Session != "claude session-1" {
		t.Fatalf("coordinator was refused: %+v %v", got, err)
	}
	if _, err := f.session.Retained(f.task); err == nil {
		t.Fatal("Retained accepted a coordinator process")
	}
	if f.session.SceneIsLocal(f.task.TaskID, f.task.Claim, got.Window, got.Session) {
		t.Fatal("a coordinator process sees the member scene as local")
	}
}

func TestRetainedForDismissRefusesBindingsThatAreNotTheMembersCoordinator(t *testing.T) {
	f := newDismissFixture(t)
	f.saveGroup(t, nil)
	empty := config.Text("remote.local_execution.value_empty")
	cases := []struct {
		name                   string
		execution, coordinator string
		want                   []string
	}{
		{"task executor", "predecessor-exec", "", []string{"predecessor-exec", dismissMemberExec, empty}},
		{"differing variables", dismissCoordinator, "other-coordinator", []string{dismissCoordinator, dismissMemberExec, "other-coordinator"}},
		{"claim execution with another coordinator", dismissMemberExec, "other-coordinator", []string{dismissMemberExec, "other-coordinator"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bindProcess(t, tc.execution, tc.coordinator)
			_, err := f.session.RetainedForDismiss(f.task)
			requireRefusal(t, err, tc.want...)
		})
	}
	t.Run("coordinator variable alone", func(t *testing.T) {
		// Without KANDER_EXECUTION_ID the process is unbound and keeps the
		// unchanged lookup of the retained record.
		bindProcess(t, "", dismissCoordinator)
		if _, err := f.session.RetainedForDismiss(f.task); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("Retained", func(t *testing.T) {
		bindProcess(t, dismissCoordinator, dismissCoordinator)
		_, err := f.session.Retained(f.task)
		requireRefusal(t, err, dismissCoordinator, dismissMemberExec)
	})
}

func TestRetainedForDismissAcceptsCoordinatorForPlannedStandaloneTask(t *testing.T) {
	f := newDismissFixture(t)
	standalone := f.standaloneTask()
	f.saveSession(t, nil)
	bindProcess(t, dismissCoordinator, dismissCoordinator)
	got, err := f.session.RetainedForDismiss(standalone)
	if err != nil || got.ExecutionID != dismissMemberExec || got.Generation != 3 || got.Window != "herdr:w1:t8:w1:p8" || got.Session != "claude session-1" {
		t.Fatalf("coordinator was refused for planned standalone task: %+v %v", got, err)
	}
	if _, err := f.session.Retained(standalone); err == nil {
		t.Fatal("Retained accepted a coordinator process for a standalone task")
	}
	if f.session.SceneIsLocal(standalone.TaskID, standalone.Claim, got.Window, got.Session) {
		t.Fatal("a coordinator process sees a standalone task scene as local")
	}
}

func TestRetainedForDismissRefusesInvalidStandaloneCoordinatorContext(t *testing.T) {
	cases := []struct {
		name      string
		bound     string
		arrange   func(t *testing.T, f dismissFixture)
		reasonKey string
		absent    []string
	}{
		{
			name:      "invalid execution id",
			bound:     "../escape",
			arrange:   func(*testing.T, dismissFixture) {},
			reasonKey: reasonSessionInvalidID,
			absent:    []string{"sessions", "no such file"},
		},
		{
			name:  "unreadable",
			bound: dismissCoordinator,
			arrange: func(t *testing.T, f dismissFixture) {
				if err := os.MkdirAll(f.sessionPath(), 0o700); err != nil {
					t.Fatal(err)
				}
			},
			reasonKey: reasonSessionUnreadable,
			absent:    []string{"is a directory", "sessions"},
		},
		{
			name:  "missing even with group credential",
			bound: dismissCoordinator,
			arrange: func(t *testing.T, f dismissFixture) {
				f.saveGroup(t, nil)
			},
			reasonKey: reasonSessionMissing,
		},
		{
			name:  "damaged",
			bound: dismissCoordinator,
			arrange: func(t *testing.T, f dismissFixture) {
				writeSessionFile(t, f, "not json "+dismissToken)
			},
			reasonKey: reasonSessionDamaged,
			absent:    []string{"not json", dismissToken, "invalid character"},
		},
		{
			name:  "mismatch server url",
			bound: dismissCoordinator,
			arrange: func(t *testing.T, f dismissFixture) {
				writeSessionFile(t, f, `{"server_url":"http://other.invalid","client_id":"host-a","project_id":"dismiss-project","execution_id":"`+dismissCoordinator+`","tasks":["`+dismissMember+`"]}`)
			},
			reasonKey: reasonSessionMismatch,
		},
		{
			name:  "mismatch client id",
			bound: dismissCoordinator,
			arrange: func(t *testing.T, f dismissFixture) {
				writeSessionFile(t, f, `{"server_url":"http://example.invalid","client_id":"host-b","project_id":"dismiss-project","execution_id":"`+dismissCoordinator+`","tasks":["`+dismissMember+`"]}`)
			},
			reasonKey: reasonSessionMismatch,
		},
		{
			name:  "mismatch project id",
			bound: dismissCoordinator,
			arrange: func(t *testing.T, f dismissFixture) {
				writeSessionFile(t, f, `{"server_url":"http://example.invalid","client_id":"host-a","project_id":"other-project","execution_id":"`+dismissCoordinator+`","tasks":["`+dismissMember+`"]}`)
			},
			reasonKey: reasonSessionMismatch,
		},
		{
			name:  "mismatch execution id",
			bound: dismissCoordinator,
			arrange: func(t *testing.T, f dismissFixture) {
				writeSessionFile(t, f, `{"server_url":"http://example.invalid","client_id":"host-a","project_id":"dismiss-project","execution_id":"other-coordinator","tasks":["`+dismissMember+`"]}`)
			},
			reasonKey: reasonSessionMismatch,
		},
		{
			name:  "not in plan",
			bound: dismissCoordinator,
			arrange: func(t *testing.T, f dismissFixture) {
				f.saveSession(t, func(ctx *ExecutionContext) { ctx.Tasks = []string{"20261118-other-task"} })
			},
			reasonKey: reasonNotInPlan,
		},
		{
			name:  "empty legacy tasks",
			bound: dismissCoordinator,
			arrange: func(t *testing.T, f dismissFixture) {
				f.saveSession(t, func(ctx *ExecutionContext) { ctx.Tasks = nil })
			},
			reasonKey: reasonNotInPlan,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDismissFixture(t)
			standalone := f.standaloneTask()
			tc.arrange(t, f)
			bindProcess(t, tc.bound, tc.bound)
			_, err := f.session.RetainedForDismiss(standalone)
			want := wantRefusal("en", RefusalCoordinatorStandalone, dismissMember, tc.bound, i18n.Text("en", "remote.local_execution.reason_"+tc.reasonKey))
			if err == nil || err.Error() != want {
				t.Fatalf("refusal %v, want %q", err, want)
			}
			for _, bad := range tc.absent {
				if strings.Contains(err.Error(), bad) {
					t.Fatalf("refusal leaked %q: %v", bad, err)
				}
			}
		})
	}
}

func TestRetainedForDismissNeverFallsBackToExecutionContextForGroupedCard(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(t *testing.T, f dismissFixture)
		reason  string
	}{
		{"missing group credential", func(*testing.T, dismissFixture) {}, "missing or was released"},
		{"released group credential", func(t *testing.T, f dismissFixture) {
			RemoveCredentialOrFail(t, f, f.saveGroup(t, nil))
		}, "missing or was released"},
		{"lost group credential", func(t *testing.T, f dismissFixture) {
			f.saveGroup(t, func(c *Credential) { c.Lost, c.LostReason = true, "taken_over" })
		}, "lost: taken_over"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDismissFixture(t)
			// Even when the grouped task ID is listed in ExecutionContext.Tasks,
			// grouped cards must validate the group credential and never fall back.
			f.saveSession(t, nil)
			tc.arrange(t, f)
			bindProcess(t, dismissCoordinator, dismissCoordinator)
			_, err := f.session.RetainedForDismiss(f.task)
			requireRefusal(t, err, dismissGroup, dismissCoordinator, tc.reason)
		})
	}
}

func TestSaveExecutionContextRejectsInvalidTaskIDs(t *testing.T) {
	f := newDismissFixture(t)
	for _, bad := range []string{"", "../escape", "bad task"} {
		ctx := f.sessionContext()
		ctx.Tasks = []string{dismissMember, bad}
		if err := SaveExecutionContext(f.session.Home, ctx); err == nil {
			t.Fatalf("SaveExecutionContext accepted invalid task ID %q", bad)
		}
		if _, err := os.Stat(f.sessionPath()); !os.IsNotExist(err) {
			t.Fatalf("invalid SaveExecutionContext left file behind for %q: %v", bad, err)
		}
	}
	// RefreshExecutionContext remains compatible with ExecutionContext carrying Tasks.
	f.saveSession(t, func(ctx *ExecutionContext) {
		ctx.Window = "herdr:w1:t9:w1:p9"
		ctx.Session = "claude orch-1"
	})
	groupCred := f.groupCredential()
	if err := RefreshExecutionContext(f.session.Home, &groupCred); err != nil {
		t.Fatalf("RefreshExecutionContext failed with Tasks: %v", err)
	}
	if groupCred.Window != "herdr:w1:t9:w1:p9" || groupCred.Session != "claude orch-1" {
		t.Fatalf("RefreshExecutionContext did not copy routing fields: %+v", groupCred)
	}
}

func TestRetainedForDismissRefusesAnInvalidGroupCredential(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(t *testing.T, f dismissFixture)
		reason  string
		absent  string
	}{
		{"missing", func(*testing.T, dismissFixture) {}, "missing or was released", ""},
		{"only under another execution", func(t *testing.T, f dismissFixture) {
			f.saveGroup(t, func(c *Credential) { c.ExecutionID = "other-coordinator" })
		}, "missing or was released", ""},
		{"another server", func(t *testing.T, f dismissFixture) {
			f.saveGroup(t, func(c *Credential) { c.ServerURL = "http://other.invalid" })
		}, "missing or was released", ""},
		{"another project", func(t *testing.T, f dismissFixture) {
			f.saveGroup(t, func(c *Credential) { c.ProjectID = "other-project" })
		}, "missing or was released", ""},
		{"released", func(t *testing.T, f dismissFixture) {
			RemoveCredentialOrFail(t, f, f.saveGroup(t, nil))
		}, "missing or was released", ""},
		{"tombstone beside a valid credential", func(t *testing.T, f dismissFixture) {
			f.saveGroup(t, nil)
			if err := os.WriteFile(strings.TrimSuffix(f.groupPath(), ".json")+".released", []byte("released\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "missing or was released", ""},
		{"unreadable", func(t *testing.T, f dismissFixture) {
			if err := os.MkdirAll(f.groupPath(), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "could not be read", "is a directory"},
		{"lost", func(t *testing.T, f dismissFixture) {
			f.saveGroup(t, func(c *Credential) { c.Lost, c.LostReason = true, "taken_over" })
		}, "lost: taken_over", ""},
		{"not a group credential", func(t *testing.T, f dismissFixture) {
			f.saveGroup(t, func(c *Credential) { c.ResourceKind = "" })
		}, "not a group credential", ""},
		{"execution differs from path", func(t *testing.T, f dismissFixture) {
			writeGroupFile(t, f, `{"resource_kind":"group","server_url":"http://example.invalid","client_id":"host-a","project_id":"dismiss-project","task_id":"`+dismissGroup+`","execution_id":"someone-else","generation":1,"token":"`+dismissToken+`"}`)
		}, "does not match its private location", "identity does not match"},
		{"client differs", func(t *testing.T, f dismissFixture) {
			writeGroupFile(t, f, `{"resource_kind":"group","server_url":"http://example.invalid","client_id":"host-b","project_id":"dismiss-project","task_id":"`+dismissGroup+`","execution_id":"`+dismissCoordinator+`","generation":1,"token":"`+dismissToken+`"}`)
		}, "does not match its private location", "identity does not match"},
		{"damaged", func(t *testing.T, f dismissFixture) {
			writeGroupFile(t, f, "not json "+dismissToken)
		}, "damaged", "execution credential of"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDismissFixture(t)
			tc.arrange(t, f)
			bindProcess(t, dismissCoordinator, dismissCoordinator)
			_, err := f.session.RetainedForDismiss(f.task)
			requireRefusal(t, err, tc.reason, dismissCoordinator)
			if tc.absent != "" && strings.Contains(err.Error(), tc.absent) {
				t.Fatalf("raw error leaked: %v", err)
			}
			if tc.name == "unreadable" {
				// Nothing but the common sentence, the identities and the
				// localized reason: no path and no file system error.
				if want := wantRefusal("en", RefusalCoordinatorHolder, dismissGroup, dismissCoordinator, i18n.Text("en", "remote.local_execution.reason_unreadable")); err.Error() != want {
					t.Fatalf("refusal %q, want %q", err, want)
				}
			}
		})
	}
}

func RemoveCredentialOrFail(t *testing.T, f dismissFixture, c Credential) {
	t.Helper()
	if err := RemoveCredential(f.session.Home, c); err != nil {
		t.Fatal(err)
	}
}

func writeGroupFile(t *testing.T, f dismissFixture, content string) {
	t.Helper()
	path := f.groupPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeSessionFile(t *testing.T, f dismissFixture, content string) {
	t.Helper()
	path := f.sessionPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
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

// Every refusal condition has a catalog entry in all three languages that
// renders each value it is given, so no condition prints a bare key.
func TestRefusalConditionsRenderTheirValuesInEveryLanguage(t *testing.T) {
	conditions := map[string]int{
		RefusalNoClaim: 1, RefusalInvalidIdentity: 2, RefusalForeignClient: 2, RefusalBoundExecution: 3,
		RefusalCoordinatorStandalone: 3, RefusalCoordinatorHolder: 3, RefusalRetainedMismatch: 3,
		RefusalSceneMismatch: 4, RefusalSelfClaimed: 2, RefusalRecordMismatch: 1, RefusalSessionInvalid: 1,
		RefusalTaskChanged: 2, RefusalPaneStale: 2,
	}
	if len(conditions) != 13 {
		t.Fatalf("expected 13 conditions, have %d", len(conditions))
	}
	reasons := map[string]int{
		reasonMissing: 0, reasonNotGroup: 0, reasonLost: 1, reasonMismatch: 0, reasonDamaged: 0, reasonUnreadable: 0,
		reasonSessionInvalidID: 0, reasonSessionUnreadable: 0, reasonSessionMissing: 0,
		reasonSessionDamaged: 0, reasonSessionMismatch: 0, reasonNotInPlan: 0,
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
		for reason, count := range reasons {
			check("remote.local_execution.reason_"+reason, count)
		}
		for fragment, count := range fragments {
			check("remote.local_execution."+fragment, count)
		}
		check("remote.local_execution.value_empty", 0)
		check("remote.local_execution_refused", 2)
		check("remote.execution_target_gone", 2)
	}
}
