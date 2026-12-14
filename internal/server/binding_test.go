package server

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

const rebindOldRemote = "https://example.invalid/old"

func newRebindFixture(t *testing.T) *policyFixture {
	t.Helper()
	f := newPolicyFixture(t, Hooks{})
	if _, err := f.client.Register(t.Context(), "golf", rebindOldRemote); err != nil {
		t.Fatal(err)
	}
	return f
}

// rebindRecordSnapshot covers the registry, hosts, and every project file,
// including board data, control audits and receipts, and start orders.
// Only the root instance lock is excluded: Windows forbids reading it while serving.
func rebindRecordSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	lockPath := filepath.Join(root, "server.lock")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == lockPath {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestRebindRecordSnapshot(t *testing.T) {
	f := newRebindFixture(t)
	// Neither a nested instance-lock name nor another lock suffix is excluded.
	records := map[string]string{
		filepath.Join(f.root(), "server.lock"): "nested lock",
		filepath.Join(f.data, "other.lock"):    "other lock",
	}
	for path, data := range records {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	before := rebindRecordSnapshot(t, f.data)
	if _, ok := before[filepath.Join(f.data, "server.lock")]; ok {
		t.Fatal("snapshot includes the live server lock")
	}
	if _, ok := before[filepath.Join(f.data, "projects.json")]; !ok {
		t.Fatal("snapshot omits the project registry")
	}
	for path, data := range records {
		if got, ok := before[path]; !ok || got != data {
			t.Fatalf("snapshot lost %s: %q", path, got)
		}
		if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
			t.Fatal(err)
		}
		if reflect.DeepEqual(before, rebindRecordSnapshot(t, f.data)) {
			t.Fatalf("snapshot missed a change to %s", path)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRebindValidationAndRoute(t *testing.T) {
	found := false
	for _, route := range Routes() {
		if route.Pattern == "POST /api/v1/projects/{project}/binding" {
			found = route.Authorized
		}
	}
	if !found {
		t.Fatal("binding route must be authorized")
	}
	f := newRebindFixture(t)
	before := rebindRecordSnapshot(t, f.data)
	for _, tc := range []struct{ expected, target, code string }{
		{"wrong", "https://example.invalid/new", api.CodeRevisionConflict},
		{"", "", api.CodeInvalidRequest},
		{"", "kander-local://bad", api.CodeInvalidRequest},
		{"", "https://user:secret@example.invalid/repo", api.CodeInvalidRequest},
	} {
		_, err := f.project.Rebind(t.Context(), "validation-key", api.ProjectBindingUpdate{ExpectedRemote: tc.expected, Remote: tc.target})
		if !api.IsCode(err, tc.code) {
			t.Fatalf("%+v: %v", tc, err)
		}
	}
	// No receipt, audit, or registry write is allowed for a refused preflight.
	if after := rebindRecordSnapshot(t, f.data); !reflect.DeepEqual(before, after) {
		t.Fatal("refused rebind changed server records")
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, f.http.URL+"/api/v1/projects/"+f.info.ID+"/binding", strings.NewReader(`{"expected_remote":"","remote":"https://example.invalid/new"}`))
	req.Header.Set(api.HeaderClientID, "policy-client")
	req.Header.Set(api.HeaderProtocol, "6")
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing key: %d", response.StatusCode)
	}
	if after := rebindRecordSnapshot(t, f.data); !reflect.DeepEqual(before, after) {
		t.Fatal("missing key wrote records")
	}
}

func TestRebindBusyCategories(t *testing.T) {
	for _, category := range []string{"card", "integration", "lease", "order", "group"} {
		t.Run(category, func(t *testing.T) {
			f := newRebindFixture(t)
			p := f.policyProject()
			var id string
			switch category {
			case "card":
				id = f.todo("busy")
				if _, err := f.project.Claim(t.Context(), "", id, api.ClaimRequest{ClientID: "policy-client", ExecutionID: "binding-exec", Owner: "codex", BranchMode: "main-only"}); err != nil {
					t.Fatal(err)
				}
			case "integration":
				id = "i-" + strings.Repeat("a", 64)
				if err := writeJSON(p.root, servicePath(integrationName(id)), integrationRecord{Value: api.Integration{ID: id, Phase: "pushing", Status: api.ClaimActive}}); err != nil {
					t.Fatal(err)
				}
			case "lease":
				id = "20261130-binding-group"
				if err := stageGroupClaimFile(p, claimRecord{TaskID: id, Generation: 1, Status: api.ClaimActive, ExpiresAt: p.server.now().Add(time.Hour)}); err != nil {
					t.Fatal(err)
				}
			case "order":
				id = "so-binding"
				if err := writeJSON(p.root, servicePath(startOrderName(id)), api.StartOrder{ID: id, State: api.StartOrderPending}); err != nil {
					t.Fatal(err)
				}
			case "group":
				id = "20261130-binding-group"
				task, err := f.project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "member", Title: "Member", Language: "en"})
				if err != nil {
					t.Fatal(err)
				}
				text := strings.Replace(task.Text, "- TASK_GROUP:", "- TASK_GROUP: "+id, 1)
				if _, err := f.project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
					t.Fatal(err)
				}
				if _, err := board.ClaimCoordinator(t.Context(), p.board, board.CoordinatorClaim{GroupID: id, Owner: "codex", Token: "binding-coordinator", Basis: "test", Members: []string{task.TaskID}}); err != nil {
					t.Fatal(err)
				}
			}
			// Create the lazily opened service lock before measuring business writes.
			// The comparison can then reject every added file, including other locks.
			if err := board.WithTransaction(p.board, board.LockScope{Groups: []string{serviceGroup}}, func(*board.Transaction) error { return nil }); err != nil {
				t.Fatal(err)
			}
			before := rebindRecordSnapshot(t, f.data)
			_, err := f.project.Rebind(t.Context(), "busy-key", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.invalid/new"})
			var failure *api.Error
			if !errors.As(err, &failure) || failure.Code != api.CodeBindingBusy || failure.Status != http.StatusConflict || !strings.Contains(failure.Message, id) {
				t.Fatalf("busy %s: %v", category, err)
			}
			if after := rebindRecordSnapshot(t, f.data); !reflect.DeepEqual(before, after) {
				t.Error("refused rebind changed server records")
				for path, data := range before {
					if after[path] != data {
						t.Errorf("changed %s", path)
					}
				}
				for path := range after {
					if _, ok := before[path]; !ok {
						t.Errorf("added %s", path)
					}
				}
			}
		})
	}
}

func bindingRecords(t *testing.T, p *project) []bindingAudit {
	t.Helper()
	records, err := p.readBindingAudit()
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func TestRebindPersistenceReplayAndPreservedRecords(t *testing.T) {
	f := newRebindFixture(t)
	p := f.policyProject()
	f.todo("preserved")
	// Persistent records outside the binding and receipts are byte-for-byte stable.
	if err := writeJSON(p.root, servicePath(startOrderName("so-finished")), api.StartOrder{ID: "so-finished", State: api.StartOrderStarted}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.put("preserved-policy", 0, policyValues("main-only")); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(f.data, "hosts.json", hostRegistry{Hosts: []hostRecord{{HostHeartbeat: api.HostHeartbeat{ClientID: "preserved-host"}, LastHeartbeat: f.srv.now()}}}); err != nil {
		t.Fatal(err)
	}
	before := rebindRecordSnapshot(t, f.data)
	local := api.LocalRemote("policy-client", strings.Repeat("a", 64))
	request := api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: local}
	first, err := f.project.Rebind(t.Context(), "rebind-key", request)
	if err != nil || first.Remote != local {
		t.Fatalf("rebind: %+v %v", first, err)
	}
	records := bindingRecords(t, p)
	if len(records) != 1 {
		t.Fatalf("audit: %+v", records)
	}
	r := records[0]
	if r.ClientID != "policy-client" || r.OldRemote != rebindOldRemote || r.NewRemote != local || r.IdempotencyKey != "rebind-key" || !r.At.Equal(f.srv.now()) {
		t.Fatalf("audit: %+v", r)
	}
	for path, data := range before {
		if path == filepath.Join(f.data, "projects.json") ||
			path == filepath.Join(f.data, "events.sqlite") ||
			path == filepath.Join(f.data, "events.sqlite-wal") ||
			path == filepath.Join(f.data, "events.sqlite-shm") {
			continue
		}
		if after := rebindRecordSnapshot(t, f.data)[path]; after != data {
			t.Fatalf("changed %s", path)
		}
	}
	// Revisit the same value after another binding: the old result still replays.
	if _, err := f.project.Rebind(t.Context(), "other-key", api.ProjectBindingUpdate{ExpectedRemote: local, Remote: "https://example.invalid/new"}); err != nil {
		t.Fatal(err)
	}
	replay, err := f.project.Rebind(t.Context(), "rebind-key", request)
	if err != nil || !reflect.DeepEqual(first, replay) || len(bindingRecords(t, p)) != 2 {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	f.restart()
	info, err := f.client.ProjectByName(t.Context(), "golf")
	if err != nil || info.Remote != "https://example.invalid/new" {
		t.Fatalf("restart: %+v %v", info, err)
	}
	if len(bindingRecords(t, f.policyProject())) != 2 {
		t.Fatal("restart voided an applied audit")
	}
	// A same-target write is successful and leaves no new audit line.
	if _, err := f.project.Rebind(t.Context(), "same-key", api.ProjectBindingUpdate{ExpectedRemote: info.Remote, Remote: info.Remote}); err != nil {
		t.Fatal(err)
	}
	if len(bindingRecords(t, f.policyProject())) != 2 {
		t.Fatal("no-op appended audit")
	}
}

func TestRebindCrashRecovery(t *testing.T) {
	for _, stage := range []string{"audit-appended", "registry-replaced"} {
		t.Run(stage, func(t *testing.T) {
			f := newRebindFixture(t)
			p := f.policyProject()
			p.bindingFaultHook = func(at string) {
				if at == stage {
					panic("simulated crash")
				}
			}
			request := api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.invalid/new"}
			if _, err := f.project.Rebind(t.Context(), "crash-key", request); err == nil {
				t.Fatal("fault did not interrupt response")
			}
			f.restart()
			p = f.policyProject()
			records := bindingRecords(t, p)
			if stage == "audit-appended" && (len(records) != 2 || records[1].Void != records[0].Attempt) {
				t.Fatalf("unapplied: %+v", records)
			}
			answer, err := f.project.Rebind(t.Context(), "crash-key", request)
			if err != nil || answer.Remote != request.Remote {
				t.Fatalf("retry: %+v %v", answer, err)
			}
			count := 1
			if stage == "audit-appended" {
				count = 3
			}
			if len(bindingRecords(t, p)) != count {
				t.Fatalf("duplicate applied audit: %+v", bindingRecords(t, p))
			}
		})
	}
}

func TestRebindFailedRegistryVoidsAttempt(t *testing.T) {
	f := newRebindFixture(t)
	p := f.policyProject()
	before, err := os.ReadFile(filepath.Join(f.data, "projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	f.srv.registryFault = func() error { return errors.New("registry unavailable") }
	request := api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.invalid/new"}
	if _, err := f.project.Rebind(t.Context(), "failed-key", request); err == nil {
		t.Fatal("registry failure hidden")
	}
	after, _ := os.ReadFile(filepath.Join(f.data, "projects.json"))
	if !bytes.Equal(before, after) || p.info.Remote != rebindOldRemote {
		t.Fatal("failed write changed binding")
	}
	records := bindingRecords(t, p)
	if len(records) != 2 || records[1].Void != records[0].Attempt {
		t.Fatalf("failed attempt not voided: %+v", records)
	}
	f.srv.registryFault = nil
	if _, err := f.project.Rebind(t.Context(), "failed-key", request); err != nil {
		t.Fatal(err)
	}
}

func TestRebindUnboundProjectUsesRegistration(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	before := rebindRecordSnapshot(t, f.data)
	_, err := f.project.Rebind(t.Context(), "unbound-key", api.ProjectBindingUpdate{Remote: "https://example.invalid/new"})
	if !api.IsCode(err, api.CodeInvalidRequest) {
		t.Fatalf("unbound rebind: %v", err)
	}
	if !reflect.DeepEqual(before, rebindRecordSnapshot(t, f.data)) {
		t.Fatal("unbound rebind wrote records")
	}
}

func TestRebindTornAuditTailSurvivesRepeatedRecovery(t *testing.T) {
	f := newRebindFixture(t)
	req := api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.invalid/new"}
	first, err := f.project.Rebind(t.Context(), "torn-key", req)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(filepath.Join(f.root(), bindingAuditFile), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`{"attempt":"torn`); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		f.restart()
		replay, err := f.project.Rebind(t.Context(), "torn-key", req)
		if err != nil || !reflect.DeepEqual(first, replay) {
			t.Fatalf("replay: %+v %v", replay, err)
		}
	}
}
