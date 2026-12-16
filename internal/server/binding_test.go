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
	"github.com/dualface/kander/v2/internal/testassert"
)

const rebindOldRemote = "https://example.invalid/old"

func newRebindFixture(t *testing.T) *policyFixture {
	t.Helper()
	f := newPolicyFixture(t, Hooks{})
	testassert.NoErr(t, testassert.ErrOf(f.client.Register(t.Context(), "golf", rebindOldRemote)))

	return f
}

func rebindRecordSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	lockPath := filepath.Join(root, "server.lock")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == lockPath || strings.HasSuffix(path, ".sqlite-shm") {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	testassert.NoErr(t, err)

	return files
}

func TestRebindRecordSnapshot(t *testing.T) {
	t.Parallel()
	f := newRebindFixture(t)

	records := map[string]string{filepath.Join(f.root(), "server.lock"): "nested lock", filepath.Join(f.data, "other.lock"): "other lock"}

	for path, data := range records {
		testassert.NoErr(t, os.WriteFile(path, []byte(data), 0600))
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
		testassert.NoErr(t, os.WriteFile(path, []byte("changed"), 0600))
		testassert.False(t, reflect.DeepEqual(before, rebindRecordSnapshot(t, f.data)), "snapshot missed a change to %s", path)
		testassert.NoErr(t, os.WriteFile(path, []byte(data), 0600))
	}
}

func TestRebindValidationAndRoute(t *testing.T) {
	t.Parallel()
	found := false
	for _, route := range Routes() {
		if route.Pattern == "POST /api/v1/projects/{project}/binding" {
			found = route.Authorized
		}
	}
	testassert.True(t, found, "binding route must be authorized")

	f := newRebindFixture(t)
	before := rebindRecordSnapshot(t, f.data)
	for _, tc := range []struct{ expected, target, code string }{
		{"wrong", "https://example.invalid/new", api.CodeRevisionConflict},
		{"", "", api.CodeInvalidRequest},
		{"", "kander-local://bad", api.CodeInvalidRequest},
		{"", "https://user:secret@example.invalid/repo", api.CodeInvalidRequest},
	} {
		_, err := f.project.Rebind(t.Context(), "validation-key", api.ProjectBindingUpdate{ExpectedRemote: tc.expected, Remote: tc.target})
		expectCode(t, err, tc.code)
	}

	if after := rebindRecordSnapshot(t, f.data); !reflect.DeepEqual(before, after) {
		t.Fatal("refused rebind changed server records")
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, f.http.URL+"/api/v1/projects/"+f.info.ID+"/binding", strings.NewReader(`{"expected_remote":"","remote":"https://example.invalid/new"}`))
	req.Header.Set(api.HeaderClientID, "policy-client")
	req.Header.Set(api.HeaderProtocol, "6")
	response, err := http.DefaultClient.Do(req)
	testassert.NoErr(t, err)

	defer response.Body.Close()
	testassert.Eq(t, response.StatusCode, http.StatusBadRequest, "missing key: %d", response.StatusCode)

	if after := rebindRecordSnapshot(t, f.data); !reflect.DeepEqual(before, after) {
		t.Fatal("missing key wrote records")
	}
}

func TestRebindBusyCategories(t *testing.T) {
	t.Parallel()
	for _, category := range []string{"card", "integration", "lease", "order", "group"} {
		t.Run(category, func(t *testing.T) {
			f := newRebindFixture(t)
			p := f.policyProject()
			var id string
			switch category {
			case "card":
				id = f.todo("busy")
				testassert.NoErr(t, testassert.ErrOf(f.project.Claim(t.Context(), "", id, api.ClaimRequest{ClientID: "policy-client", ExecutionID: "binding-exec", Owner: "codex", BranchMode: "main-only"})))

			case "integration":
				id = "i-" + strings.Repeat("a", 64)
				testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
					return p.putServiceJSON(tx, integrationName(id), integrationRecord{Value: api.Integration{ID: id, Phase: "pushing", Status: api.ClaimActive}})
				}))

			case "lease":
				id = "20261130-binding-group"
				testassert.NoErr(t, stageGroupClaimFile(p, claimRecord{TaskID: id, Generation: 1, Status: api.ClaimActive, ExpiresAt: p.server.now().Add(time.Hour)}))

			case "order":
				id = "so-binding"
				testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
					so, err := storedStartOrderFromAPI(api.StartOrder{ID: id, State: api.StartOrderPending})
					if err != nil {
						return err
					}
					return tx.PutStartOrder(so)
				}))

			case "group":
				id = "20261130-binding-group"
				task, err := f.project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "member", Title: "Member", Language: "en"})
				testassert.NoErr(t, err)

				text := strings.Replace(task.Text, "- TASK_GROUP:", "- TASK_GROUP: "+id, 1)
				testassert.NoErr(t, testassert.ErrOf(f.project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)))
				testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
					_, err := tx.ClaimCoordinatorFull(board.CoordinatorClaim{GroupID: id, Owner: "codex", Token: "binding-coordinator", Basis: "test", Members: []string{task.TaskID}})
					return err
				}))
			}
			before := rebindRecordSnapshot(t, f.data)
			_, err := f.project.Rebind(t.Context(), "busy-key", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.invalid/new"})
			var failure *api.Error
			testassert.False(t, !errors.As(err, &failure) || failure.Code != api.CodeBindingBusy || failure.Status != http.StatusConflict || !strings.Contains(failure.Message, id), "busy %s: %v", category, err)

			if after := rebindRecordSnapshot(t, f.data); !reflect.DeepEqual(before, after) {
				t.Error("refused rebind changed server records")
				for path, data := range before {
					testassert.CheckEq(t, after[path], data, "changed %s", path)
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
	testassert.NoErr(t, err)

	return records
}

func TestRebindPersistenceReplayAndPreservedRecords(t *testing.T) {
	t.Parallel()
	f := newRebindFixture(t)
	p := f.policyProject()
	f.todo("preserved")
	testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
		so, err := storedStartOrderFromAPI(api.StartOrder{ID: "so-finished", State: api.StartOrderStarted})
		if err != nil {
			return err
		}
		return tx.PutStartOrder(so)
	}))
	testassert.NoErr(t, testassert.ErrOf(f.put("preserved-policy", 0, policyValues("main-only"))))
	testassert.NoErr(t, writeJSON(f.data, "hosts.json", hostRegistry{Hosts: []hostRecord{{HostHeartbeat: api.HostHeartbeat{ClientID: "preserved-host"}, LastHeartbeat: f.srv.now()}}}))

	before := rebindRecordSnapshot(t, f.data)
	local := api.LocalRemote("policy-client", strings.Repeat("a", 64))
	request := api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: local}
	first, err := f.project.Rebind(t.Context(), "rebind-key", request)
	testassert.False(t, err != nil || first.Remote != local, "rebind: %+v %v", first, err)

	records := bindingRecords(t, p)
	testassert.Eq(t, len(records), 1, "audit: %+v", records)

	r := records[0]
	testassert.False(t, r.ClientID != "policy-client" || r.OldRemote != rebindOldRemote || r.NewRemote != local || r.IdempotencyKey != "rebind-key" || !r.At.Equal(f.srv.now()), "audit: %+v", r)

	for path, data := range before {
		if path == filepath.Join(f.data, "projects.json") ||
			path == filepath.Join(f.data, "events.sqlite") ||
			path == filepath.Join(f.data, "events.sqlite-wal") ||
			path == filepath.Join(f.data, "events.sqlite-shm") ||
			strings.HasSuffix(path, board.ProjectStoreFilename) ||
			strings.HasSuffix(path, board.ProjectStoreFilename+"-wal") ||
			strings.HasSuffix(path, board.ProjectStoreFilename+"-shm") {
			continue
		}
		testassert.Eq(t, rebindRecordSnapshot(t, f.data)[path], data, "changed %s", path)
	}
	testassert.NoErr(t, testassert.ErrOf(f.project.Rebind(t.Context(), "other-key", api.ProjectBindingUpdate{ExpectedRemote: local, Remote: "https://example.invalid/new"})))

	replay, err := f.project.Rebind(t.Context(), "rebind-key", request)
	testassert.False(t, err != nil || !reflect.DeepEqual(first, replay) || len(bindingRecords(t, p)) != 2, "replay: %+v %v", replay, err)

	f.restart()
	info, err := f.client.ProjectByName(t.Context(), "golf")
	testassert.False(t, err != nil || info.Remote != "https://example.invalid/new", "restart: %+v %v", info, err)
	testassert.Eq(t, len(bindingRecords(t, f.policyProject())), 2, "restart voided an applied audit")
	testassert.NoErr(t, testassert.ErrOf(f.project.Rebind(t.Context(), "same-key", api.ProjectBindingUpdate{ExpectedRemote: info.Remote, Remote: info.Remote})))
	testassert.Eq(t, len(bindingRecords(t, f.policyProject())), 2, "no-op appended audit")
}

func TestRebindCrashRecovery(t *testing.T) {
	t.Parallel()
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
			testassert.Err(t, testassert.ErrOf(f.project.Rebind(t.Context(), "crash-key", request)), "fault did not interrupt response")

			f.restart()
			p = f.policyProject()
			records := bindingRecords(t, p)
			testassert.False(t, stage == "audit-appended" && (len(records) != 2 || records[1].Void != records[0].Attempt), "unapplied: %+v", records)

			if stage == "registry-replaced" {
				mismatchReq := api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.invalid/other"}
				_, mismatchErr := f.project.Rebind(t.Context(), "crash-key", mismatchReq)
				requireAPICode(t, mismatchErr, api.CodeIdempotencyMismatch, http.StatusUnprocessableEntity)
			}
			answer, err := f.project.Rebind(t.Context(), "crash-key", request)
			testassert.False(t, err != nil || answer.Remote != request.Remote, "retry: %+v %v", answer, err)

			count := 1
			if stage == "audit-appended" {
				count = 3
			}
			testassert.Eq(t, len(bindingRecords(t, p)), count, "duplicate applied audit: %+v", bindingRecords(t, p))
		})
	}
}

func TestRebindFailedRegistryVoidsAttempt(t *testing.T) {
	t.Parallel()
	f := newRebindFixture(t)
	p := f.policyProject()
	before, err := os.ReadFile(filepath.Join(f.data, "projects.json"))
	testassert.NoErr(t, err)

	f.srv.registryFault = func() error { return errors.New("registry unavailable") }
	request := api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.invalid/new"}
	testassert.Err(t, testassert.ErrOf(f.project.Rebind(t.Context(), "failed-key", request)), "registry failure hidden")

	after, _ := os.ReadFile(filepath.Join(f.data, "projects.json"))
	testassert.False(t, !bytes.Equal(before, after) || p.info.Remote != rebindOldRemote, "failed write changed binding")

	records := bindingRecords(t, p)
	testassert.False(t, len(records) != 2 || records[1].Void != records[0].Attempt, "failed attempt not voided: %+v", records)

	f.srv.registryFault = nil
	testassert.NoErr(t, testassert.ErrOf(f.project.Rebind(t.Context(), "failed-key", request)))
}

func TestRebindUnboundProjectUsesRegistration(t *testing.T) {
	t.Parallel()
	f := newPolicyFixture(t, Hooks{})
	before := rebindRecordSnapshot(t, f.data)
	_, err := f.project.Rebind(t.Context(), "unbound-key", api.ProjectBindingUpdate{Remote: "https://example.invalid/new"})
	expectCode(t, err, api.CodeInvalidRequest)
	testassert.DeepEq(t, before, rebindRecordSnapshot(t, f.data), "unbound rebind wrote records")
}

func TestRebindTornAuditTailSurvivesRepeatedRecovery(t *testing.T) {
	t.Parallel()
	f := newRebindFixture(t)
	req := api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.invalid/new"}
	first, err := f.project.Rebind(t.Context(), "torn-key", req)
	testassert.NoErr(t, err)

	for range 2 {
		f.restart()
		replay, err := f.project.Rebind(t.Context(), "torn-key", req)
		testassert.False(t, err != nil || !reflect.DeepEqual(first, replay), "replay: %+v %v", replay, err)
	}
}

func TestRebindHistoricalAuditWithoutDigestRefusesWithEvidenceIncomplete(t *testing.T) {
	t.Parallel()
	f := newRebindFixture(t)
	req := api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.invalid/new"}
	rebound, err := f.project.Rebind(t.Context(), "setup-key", req)
	testassert.NoErr(t, err)

	p := f.policyProject()
	scope := receiptScope{key: "hist-nodigest-key"}
	testassert.NoErr(t, p.appendBindingAudit(bindingAudit{Attempt: "hist-no-digest", Revision: 1, At: p.server.now(), ClientID: "policy-client", IdempotencyKey: scope.key, Receipt: scope.receipt(bindingOperation).name, OldRemote: rebindOldRemote, NewRemote: req.Remote, Project: rebound}))

	expectCode(t, testassert.ErrOf(f.project.Rebind(t.Context(), scope.key, req)), api.CodeEvidenceIncomplete)

	if _, found, rerr := p.readReceipt(scope.receipt(bindingOperation).key()); rerr != nil || found {
		t.Fatalf("evidence_incomplete poisoned receipt table: found=%v err=%v", found, rerr)
	}

	pendingRec := receipt{Schema: receiptSchema, Key: scope.key, Operation: bindingOperation, Digest: requestDigest(bindingOperation, req), Status: receiptPending, CreatedAt: p.server.now()}
	testassert.NoErr(t, p.writeReceipt(scope.receipt(bindingOperation), pendingRec))

	_, mismatchErr := f.project.Rebind(t.Context(), scope.key, api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.invalid/other"})
	requireAPICode(t, mismatchErr, api.CodeIdempotencyMismatch, http.StatusUnprocessableEntity)
	replayed, err := f.project.Rebind(t.Context(), scope.key, req)
	testassert.False(t, err != nil || replayed.Remote != req.Remote, "pending-backed historical binding audit replay = (%+v, %v), want remote %s", replayed, err, req.Remote)

	if saved, found, rerr := p.readReceipt(scope.receipt(bindingOperation).key()); rerr != nil || !found || saved.Status != receiptDone {
		t.Fatalf("pending-backed binding replay did not finalize receipt: found=%v status=%q err=%v", found, saved.Status, rerr)
	}
}
