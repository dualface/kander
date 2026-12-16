package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

type policyFixture struct {
	t       *testing.T
	data    string
	hooks   Hooks
	srv     *Server
	http    *httptest.Server
	client  *client.Client
	project *client.Project
	info    api.Project
}

func newPolicyFixture(t *testing.T, hooks Hooks) *policyFixture {
	t.Helper()
	f := &policyFixture{t: t, data: t.TempDir(), hooks: hooks}
	f.open()
	t.Cleanup(f.close)
	return f
}

func (f *policyFixture) open() {
	f.t.Helper()
	srv, err := Open(Options{DataDir: f.data, Hooks: f.hooks, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now: func() time.Time { return time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC) }})
	if err != nil {
		f.t.Fatal(err)
	}
	f.srv = srv

	f.http = httptest.NewUnstartedServer(srv.IndexDifferentialHandler(f.t))
	f.http.Config.ErrorLog = log.New(io.Discard, "", 0)
	f.http.Config.SetKeepAlivesEnabled(false)
	f.http.Start()
	c, err := client.New(f.http.URL, "policy-client")
	if err != nil {
		f.t.Fatal(err)
	}
	c.Retries = 0
	f.client = c
	f.info, err = c.Register(f.t.Context(), "golf", "")
	if err != nil {
		f.t.Fatal(err)
	}
	f.project = c.Project(f.info.ID)
}

func (f *policyFixture) close() {
	if f.http != nil {
		f.http.Close()
		f.http = nil
	}
	if f.srv != nil {
		f.srv.Close()
		f.srv = nil
	}
}

func (f *policyFixture) restart() {
	f.t.Helper()
	f.close()
	f.open()
}

func (f *policyFixture) root() string { return projectRoot(f.data, "golf") }

func (f *policyFixture) policyProject() *project {
	f.t.Helper()
	p, err := f.srv.project(f.info.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *policyFixture) files() (policy, audit []byte) {
	f.t.Helper()
	var st *board.Store
	if f.srv != nil {
		st = f.policyProject().store
	} else {
		var err error
		st, err = board.OpenStore(projectBoardPath(f.data, "golf"))
		if err != nil {
			f.t.Fatal(err)
		}
		defer st.Close()
	}
	_ = st.Read(f.t.Context(), func(rd *board.ReadTx) error {
		if sp, ok, err := rd.GetPolicy(); err == nil && ok {
			var updatedAt time.Time
			if sp.UpdatedAt != "" {
				updatedAt, _ = time.Parse(time.RFC3339Nano, sp.UpdatedAt)
			}
			pol := api.ProjectPolicy{
				Epoch:     sp.Epoch,
				Revision:  sp.Revision,
				Values:    json.RawMessage(sp.ValuesJSON),
				UpdatedAt: updatedAt,
				UpdatedBy: sp.UpdatedBy,
			}
			policy, _ = json.Marshal(pol)
		}
		if rows, err := rd.ListPolicyAudit(); err == nil && len(rows) > 0 {
			var buf bytes.Buffer
			for _, row := range rows {
				buf.Write(row.Payload)
				buf.WriteByte('\n')
			}
			audit = buf.Bytes()
		}
		return nil
	})
	return policy, audit
}

func (f *policyFixture) auditRecords() []policyAuditRecord {
	f.t.Helper()
	_, audit := f.files()
	var records []policyAuditRecord
	scanner := bufio.NewScanner(bytes.NewReader(audit))
	for scanner.Scan() {
		var r policyAuditRecord
		if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
			f.t.Fatalf("audit line %q: %v", scanner.Text(), err)
		}
		records = append(records, r)
	}
	return records
}

func policyValues(mode string) json.RawMessage {
	return json.RawMessage(`{"git":{"branch_mode":"` + mode + `"},"review_stages":{"large":{"PMQA":"required","Security":"auto"},"small":{"PMQA":"auto","Security":"skip"}},` +
		`"agent_language":"zh-CN","issue":{"result_on_done":"ask"}}`)
}

func withRetiredRules(t *testing.T, values json.RawMessage) json.RawMessage {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(values, &doc); err != nil {
		t.Fatal(err)
	}
	doc["rules"] = map[string]any{"review": false, "task_groups": true}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func (f *policyFixture) put(key string, expected uint64, values json.RawMessage) (api.ProjectPolicy, error) {
	return f.project.PutPolicy(f.t.Context(), key, api.PolicyWrite{ExpectedRevision: expected, Values: values, Submitter: "Dev One"})
}

func requireAPICode(t *testing.T, err error, code string, status int) *api.Error {
	t.Helper()
	var e *api.Error
	if !errors.As(err, &e) || e.Code != code || e.Status != status {
		t.Fatalf("error %v, want %s (%d)", err, code, status)
	}
	return e
}

func TestPolicyStartsUnsetInEveryProjectAnswer(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	policy, err := f.project.Policy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if policy.Revision != 0 || policy.Epoch != "" || policy.Values != nil || !policy.UpdatedAt.IsZero() || policy.UpdatedBy != "" {
		t.Fatalf("unset policy %+v", policy)
	}
	byName, err := f.client.ProjectByName(t.Context(), "golf")
	if err != nil {
		t.Fatal(err)
	}
	byID, err := f.project.Info(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range []api.Project{f.info, byName, byID} {
		if info.Policy == nil || info.Policy.Revision != 0 {
			t.Fatalf("project answer without the unset policy: %+v", info)
		}
	}
	registry, err := os.ReadFile(filepath.Join(f.data, "projects.json"))
	if err != nil || strings.Contains(string(registry), "policy") {
		t.Fatalf("the registry stores the policy: %s %v", registry, err)
	}
}

func TestPolicyWritesCompareAndSwapAndKeepTheEpoch(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	first, err := f.put("k-first", 0, policyValues("main-only"))
	if err != nil {
		t.Fatal(err)
	}
	if first.Revision != 1 || len(first.Epoch) != 32 || first.UpdatedBy != "Dev One" || first.UpdatedAt.IsZero() {
		t.Fatalf("first write %+v", first)
	}
	second, err := f.put("k-second", 1, policyValues("main-develop"))
	if err != nil {
		t.Fatal(err)
	}
	if second.Revision != 2 || second.Epoch != first.Epoch {
		t.Fatalf("second write %+v after %+v", second, first)
	}
	got, err := f.project.Policy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != 2 || got.Epoch != first.Epoch || !strings.Contains(string(got.Values), `"main-develop"`) || got.UpdatedBy != "Dev One" {
		t.Fatalf("GET %+v", got)
	}
	info, err := f.client.Register(t.Context(), "golf", "")
	if err != nil || info.Policy == nil || info.Policy.Revision != 2 {
		t.Fatalf("registration answer %+v %v", info.Policy, err)
	}
	records := f.auditRecords()
	if len(records) != 2 {
		t.Fatalf("audit %+v", records)
	}
	r := records[1]
	if r.Epoch != first.Epoch || r.Revision != 2 || r.UpdatedBy != "Dev One" || r.ClientID != "policy-client" || r.IdempotencyKey != "k-second" ||
		!strings.Contains(string(r.OldValues), "main-only") || !strings.Contains(string(r.NewValues), "main-develop") || r.At.IsZero() {
		t.Fatalf("audit record %+v", r)
	}
	if string(records[0].OldValues) != "null" {
		t.Fatalf("the first record has old values: %s", records[0].OldValues)
	}
	_, audit := f.files()
	if !bytes.Contains(audit, []byte(`"old_values":null`)) {
		t.Fatalf("the first write does not record its missing old values explicitly:\n%s", audit)
	}

	policyBefore, auditBefore := f.files()
	_, err = f.put("k-stale", 1, policyValues("main-only"))
	requireAPICode(t, err, api.CodePolicyRevisionConflict, 409)
	if policyAfter, auditAfter := f.files(); !bytes.Equal(policyBefore, policyAfter) || !bytes.Equal(auditBefore, auditAfter) {
		t.Fatal("a conflicting write changed the policy or the audit log")
	}
}

func TestPolicyWriteRefusesBadValuesWithoutWriting(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	cases := map[string]string{
		"missing": `{"git":{"branch_mode":"main-only"},"review_stages":{"PMQA":"auto","Security":"auto"},"agent_language":"en"}`,
		"invalid": strings.Replace(string(policyValues("main-only")), `"ask"`, `"later"`, 1),
		"unknown": strings.Replace(string(policyValues("main-only")), `"agent_language"`, `"launcher":"tmux","agent_language"`, 1),
		"absent":  ``,
	}
	for name, values := range cases {
		var raw json.RawMessage
		if values != "" {
			raw = json.RawMessage(values)
		}
		_, err := f.put("k-"+name, 0, raw)
		e := requireAPICode(t, err, api.CodeInvalidRequest, 400)
		if name == "unknown" && !strings.Contains(e.Message, "launcher") {
			t.Errorf("unknown key not named: %s", e.Message)
		}
		if name == "missing" && !strings.Contains(e.Message, "issue") {
			t.Errorf("missing value not named: %s", e.Message)
		}
	}
	if policy, audit := f.files(); policy != nil || audit != nil {
		t.Fatalf("a refused write left files: %s %s", policy, audit)
	}
}

func TestPolicyRoutesPassTheAuthorizeHook(t *testing.T) {
	var seen []string
	f := newPolicyFixture(t, Hooks{Authorize: func(_ context.Context, r Request) error {
		seen = append(seen, r.Pattern)
		if strings.HasSuffix(r.Pattern, "/policy") && r.Method == "PUT" {
			return errors.New("no policy writes here")
		}
		return nil
	}})
	_, err := f.put("k-denied", 0, policyValues("main-only"))
	requireAPICode(t, err, api.CodeForbidden, 403)
	if policy, audit := f.files(); policy != nil || audit != nil {
		t.Fatal("a denied write left files")
	}
	if _, err := f.project.Policy(t.Context()); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(seen, "\n")
	if !strings.Contains(joined, "PUT /api/v1/projects/{project}/policy") || !strings.Contains(joined, "GET /api/v1/projects/{project}/policy") {
		t.Fatalf("authorized patterns %v", seen)
	}
}

func TestPolicyRetryAnswersTheFirstResultAfterACrashBeforeTheReceipt(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	f.policyProject().policyFaultHook = func(stage string) {
		if stage == "policy-replaced" {
			panic("injected crash after the policy was replaced")
		}
	}
	if _, err := f.put("k-crash", 0, policyValues("main-only")); err == nil {
		t.Fatal("the interrupted write answered")
	}
	f.restart()
	if got, _ := f.project.Policy(t.Context()); got.Revision != 1 {
		t.Fatalf("after restart the policy is %+v", got)
	}
	if _, err := f.put("k-later", 1, policyValues("main-develop")); err != nil {
		t.Fatal(err)
	}
	_, mismatchErr := f.put("k-crash", 0, policyValues("main-develop"))
	requireAPICode(t, mismatchErr, api.CodeIdempotencyMismatch, http.StatusUnprocessableEntity)
	retry, err := f.put("k-crash", 0, policyValues("main-only"))
	if err != nil {
		t.Fatalf("the retry failed: %v", err)
	}
	if retry.Revision != 1 || !strings.Contains(string(retry.Values), "main-only") {
		t.Fatalf("the retry answered %+v, not the first result", retry)
	}
	if records := f.auditRecords(); len(records) != 2 {
		t.Fatalf("audit %+v", records)
	}
	if got, _ := f.project.Policy(t.Context()); got.Revision != 2 {
		t.Fatalf("the retry changed the policy: %+v", got)
	}
}

func TestPolicyHistoricalAuditWithoutDigestRefusesWithEvidenceIncomplete(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	written, err := f.put("k-setup", 0, policyValues("main-only"))
	if err != nil {
		t.Fatal(err)
	}
	p := f.policyProject()
	scope := receiptScope{key: "k-hist-nodigest"}
	legacyRow := policyAuditWrite{
		Attempt:        "hist-no-digest",
		Epoch:          written.Epoch,
		Revision:       written.Revision,
		At:             written.UpdatedAt,
		UpdatedBy:      written.UpdatedBy,
		ClientID:       "policy-client",
		IdempotencyKey: scope.key,
		Receipt:        scope.receipt(policyOperation).name,
		NewValues:      written.Values,
	}
	payload, err := json.Marshal(legacyRow)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.writeTx(t.Context(), func(tx *board.Tx) error {
		_, err := tx.AppendPolicyAudit(board.StoredPolicyAudit{
			Attempt:   legacyRow.Attempt,
			Epoch:     legacyRow.Epoch,
			Revision:  legacyRow.Revision,
			Payload:   payload,
			CreatedAt: legacyRow.At.UTC().Format(time.RFC3339Nano),
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_, err = f.put(scope.key, 0, policyValues("main-only"))
	requireAPICode(t, err, api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)
	if _, found, rerr := p.readReceipt(scope.receipt(policyOperation).key()); rerr != nil || found {
		t.Fatalf("evidence_incomplete poisoned receipt table: found=%v err=%v", found, rerr)
	}

	req := api.PolicyWrite{ExpectedRevision: 0, Values: policyValues("main-only"), Submitter: "Dev One"}
	pendingRec := receipt{
		Schema:    receiptSchema,
		Key:       scope.key,
		Operation: policyOperation,
		Digest:    requestDigest(policyOperation, req),
		Status:    receiptPending,
		CreatedAt: written.UpdatedAt,
	}
	if err := p.writeReceipt(scope.receipt(policyOperation), pendingRec); err != nil {
		t.Fatal(err)
	}
	_, mismatchErr := f.put(scope.key, 0, policyValues("main-develop"))
	requireAPICode(t, mismatchErr, api.CodeIdempotencyMismatch, http.StatusUnprocessableEntity)
	replayed, err := f.put(scope.key, 0, policyValues("main-only"))
	if err != nil || replayed.Revision != written.Revision || !strings.Contains(string(replayed.Values), "main-only") {
		t.Fatalf("pending-backed historical audit replay = (%+v, %v), want rev %d main-only", replayed, err, written.Revision)
	}
	if saved, found, rerr := p.readReceipt(scope.receipt(policyOperation).key()); rerr != nil || !found || saved.Status != receiptDone {
		t.Fatalf("pending-backed replay did not finalize receipt: found=%v status=%q err=%v", found, saved.Status, rerr)
	}
}

func TestPolicyCrashBeforeTheReplacementIsVoidedAndRunsAgain(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	first, err := f.put("k-one", 0, policyValues("main-only"))
	if err != nil {
		t.Fatal(err)
	}
	policyBefore, _ := f.files()
	f.policyProject().policyFaultHook = func(stage string) {
		if stage == "audit-appended" {
			panic("injected crash after the audit append")
		}
	}
	if _, err := f.put("k-two", 1, policyValues("main-develop")); err == nil {
		t.Fatal("the interrupted write answered")
	}
	f.restart()
	if policyAfter, _ := f.files(); !bytes.Equal(policyBefore, policyAfter) {
		t.Fatal("the interrupted write changed policy.json")
	}
	records := f.auditRecords()
	if len(records) != 3 || records[2].Void == nil || *records[2].Void != (policyVoid{Attempt: records[1].Attempt, Epoch: first.Epoch, Revision: 2, IdempotencyKey: "k-two"}) || records[2].Reason != policyVoidReason {
		t.Fatalf("audit %+v", records)
	}

	f.restart()
	if again := f.auditRecords(); len(again) != 3 {
		t.Fatalf("a second restart changed the audit log: %+v", again)
	}

	retry, err := f.put("k-two", 1, policyValues("main-develop"))
	if err != nil || retry.Revision != 2 {
		t.Fatalf("retry %+v %v", retry, err)
	}
	if records := f.auditRecords(); len(records) != 4 || records[3].IdempotencyKey != "k-two" || records[3].Void != nil {
		t.Fatalf("audit %+v", records)
	}
}

func TestPolicyTornAuditTailIsEndedAtStartup(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	if _, err := f.put("k-one", 0, policyValues("main-only")); err != nil {
		t.Fatal(err)
	}
	f.restart()
	if _, err := f.put("k-two", 1, policyValues("main-develop")); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.project.Policy(t.Context()); got.Revision != 2 {
		t.Fatalf("policy %+v", got)
	}
}

func TestPolicySurvivesARestart(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	written, err := f.put("k-one", 0, policyValues("main-only"))
	if err != nil {
		t.Fatal(err)
	}
	f.restart()
	got, err := f.project.Policy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Epoch != written.Epoch || got.Revision != written.Revision || !bytes.Equal(got.Values, written.Values) || got.UpdatedBy != written.UpdatedBy {
		t.Fatalf("after restart %+v, want %+v", got, written)
	}
}

func TestPolicyDropsTheRetiredRulesKey(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	written, err := f.put("k-one", 0, withRetiredRules(t, policyValues("main-only")))
	if err != nil {
		t.Fatal(err)
	}
	policy, audit := f.files()
	for name, data := range map[string][]byte{"answer": written.Values, "policy file": policy, "audit log": audit} {
		if bytes.Contains(data, []byte(`"rules"`)) {
			t.Fatalf("the %s keeps rules: %s", name, data)
		}
	}

	p := f.policyProject()
	if err := p.writeTx(t.Context(), func(tx *board.Tx) error {
		sp, ok, err := tx.GetPolicy()
		if err != nil || !ok {
			return err
		}
		sp.ValuesJSON = string(withRetiredRules(t, written.Values))
		return tx.PutPolicy(sp)
	}); err != nil {
		t.Fatal(err)
	}
	f.restart()
	got, err := f.project.Policy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != written.Revision || bytes.Contains(got.Values, []byte(`"rules"`)) {
		t.Fatalf("after restart %+v", got)
	}
	if _, err := f.put("k-two", got.Revision, policyValues("main-develop")); err != nil {
		t.Fatal(err)
	}
	records := f.auditRecords()
	last := records[len(records)-1]
	if last.Revision != got.Revision+1 || bytes.Contains(last.OldValues, []byte(`"rules"`)) || bytes.Contains(last.NewValues, []byte(`"rules"`)) {
		t.Fatalf("the audit record of the next write: %+v", last)
	}
}

func rewriteJSONFile(t *testing.T, path string, edit func(map[string]any)) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	edit(doc)
	if data, err = json.Marshal(doc); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *policyFixture) rewritePolicyReceipt(key string, edit func(map[string]any)) {
	f.t.Helper()
	p := f.policyProject()
	if err := p.writeTx(f.t.Context(), func(tx *board.Tx) error {
		rows, err := tx.ListReceipts()
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.IdempotencyKey == key && row.Operation == policyOperation {
				var doc map[string]any
				if err := json.Unmarshal(row.Payload, &doc); err != nil {
					return err
				}
				edit(doc)
				updated, err := json.Marshal(doc)
				if err != nil {
					return err
				}
				var rec receipt
				if err := json.Unmarshal(updated, &rec); err != nil {
					return err
				}
				row.Body = rec.Body
				row.Payload = updated
				return tx.PutReceipt(row)
			}
		}
		f.t.Fatalf("no policy receipt for %s", key)
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
}

func TestPolicyRetryOfAnEarlierWriteDropsTheRetiredRulesKey(t *testing.T) {
	t.Run("completed receipt", func(t *testing.T) {
		f := newPolicyFixture(t, Hooks{})
		if _, err := f.put("k-done", 0, policyValues("main-only")); err != nil {
			t.Fatal(err)
		}
		f.rewritePolicyReceipt("k-done", func(r map[string]any) {
			body := r["body"].(map[string]any)
			values := body["values"].(map[string]any)
			values["rules"] = map[string]any{"review": false}
		})
		f.restart()
		retry, err := f.put("k-done", 0, policyValues("main-only"))
		if err != nil {
			t.Fatalf("the retry failed: %v", err)
		}
		if retry.Revision != 1 || bytes.Contains(retry.Values, []byte(`"rules"`)) || !strings.Contains(string(retry.Values), "main-only") {
			t.Fatalf("the retry answered %+v", retry)
		}
		if records := f.auditRecords(); len(records) != 1 {
			t.Fatalf("the retry wrote again: %+v", records)
		}
	})
}

func TestPolicyImportAndMaintainLeaveThePolicyAlone(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	if _, err := f.put("k-one", 0, policyValues("main-only")); err != nil {
		t.Fatal(err)
	}
	policyBefore, auditBefore := f.files()
	source := t.TempDir()
	v1NewTask(t, source, "chore", "imported", "Imported card", "en", false)
	if _, err := f.srv.Import("golf", "", source); err != nil {
		t.Fatal(err)
	}
	if policyAfter, auditAfter := f.files(); !bytes.Equal(policyBefore, policyAfter) || !bytes.Equal(auditBefore, auditAfter) {
		t.Fatal("an import into an existing project changed its policy")
	}
	if _, err := f.srv.Import("chess", "", source); err != nil {
		t.Fatal(err)
	}
	chess, err := f.srv.project(api.ProjectID("chess"))
	if err != nil {
		t.Fatal(err)
	}
	if got := chess.policyView(); got.Revision != 0 {
		t.Fatalf("an imported new project has a policy: %+v", got)
	}
	f.close()
	if _, err := Maintain(maintenanceOptions(f.data), "golf", true); err != nil {
		t.Fatal(err)
	}
	if policyAfter, auditAfter := f.files(); !bytes.Equal(policyBefore, policyAfter) || !bytes.Equal(auditBefore, auditAfter) {
		t.Fatal("maintain changed the policy files")
	}
}

func TestPolicyVoidedWriteIsNotAppliedWhenAnotherWriteTookItsRevision(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	if _, err := f.put("k-one", 0, policyValues("main-only")); err != nil {
		t.Fatal(err)
	}
	f.policyProject().policyFaultHook = func(stage string) {
		if stage == "audit-appended" {
			panic("injected crash after the audit append")
		}
	}
	if _, err := f.put("k-two", 1, policyValues("main-develop")); err == nil {
		t.Fatal("the interrupted write answered")
	}
	f.restart()
	if other, err := f.put("k-three", 1, policyValues("main-develop")); err != nil || other.Revision != 2 {
		t.Fatalf("k-three %+v %v", other, err)
	}
	_, err := f.put("k-two", 1, policyValues("main-develop"))
	requireAPICode(t, err, api.CodePolicyRevisionConflict, 409)
}

func TestPolicyChainedCrashesAnswerTheAttemptThatTookEffect(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	if _, err := f.put("k-one", 0, policyValues("main-only")); err != nil {
		t.Fatal(err)
	}
	f.policyProject().policyFaultHook = func(stage string) {
		if stage == "audit-appended" {
			panic("injected crash after the audit append")
		}
	}
	if _, err := f.put("k-two", 1, policyValues("main-develop")); err == nil {
		t.Fatal("the first interrupted attempt answered")
	}
	f.restart()
	f.policyProject().policyFaultHook = func(stage string) {
		if stage == "policy-replaced" {
			panic("injected crash after the replacement")
		}
	}
	if _, err := f.put("k-two", 1, policyValues("main-develop")); err == nil {
		t.Fatal("the second interrupted attempt answered")
	}
	f.restart()
	retry, err := f.put("k-two", 1, policyValues("main-develop"))
	if err != nil || retry.Revision != 2 || !strings.Contains(string(retry.Values), "main-develop") {
		t.Fatalf("retry %+v %v", retry, err)
	}
	if got, _ := f.project.Policy(t.Context()); got.Revision != 2 {
		t.Fatalf("policy %+v", got)
	}
}

func TestPolicyMaintainIgnoresPolicyTable(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	f.close()
	if _, err := Maintain(maintenanceOptions(f.data), "golf", true); err != nil {
		t.Fatalf("maintain failed: %v", err)
	}
}

func putPolicyRaw(t *testing.T, f *policyFixture, key, clientID, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, f.http.URL+"/api/v1/projects/"+f.info.ID+"/policy", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	req.Header.Set(api.HeaderIdempotencyKey, key)
	if clientID != "" {
		req.Header.Set(api.HeaderClientID, clientID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func TestPolicyWriteRequiresTheExpectedRevisionAndTheClientID(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	values := string(policyValues("main-only"))
	for name, body := range map[string]string{
		"missing": `{"values":` + values + `}`,
		"null":    `{"expected_revision":null,"values":` + values + `}`,
	} {
		if status, answer := putPolicyRaw(t, f, "k-"+name, "policy-client", body); status != 400 || !strings.Contains(answer, "expected_revision") {
			t.Errorf("%s: %d %s", name, status, answer)
		}
	}
	if status, answer := putPolicyRaw(t, f, "k-no-client", "", `{"expected_revision":0,"values":`+values+`}`); status != 400 || !strings.Contains(answer, api.HeaderClientID) {
		t.Errorf("no client ID: %d %s", status, answer)
	}
	if policy, audit := f.files(); policy != nil || audit != nil {
		t.Fatal("a refused write left files")
	}
	if status, answer := putPolicyRaw(t, f, "k-zero", "policy-client", `{"expected_revision":0,"values":`+values+`}`); status != 200 || !strings.Contains(answer, `"updated_by":""`) {
		t.Fatalf("explicit 0 without a submitter: %d %s", status, answer)
	}
	unset, err := json.Marshal(api.ProjectPolicy{})
	if err != nil || string(unset) != `{"revision":0}` {
		t.Fatalf("the unset policy encodes as %s %v", unset, err)
	}
}

func TestPolicyRefusedValuesLeaveNoReceipt(t *testing.T) {
	f := newPolicyFixture(t, Hooks{})
	bad := json.RawMessage(strings.Replace(string(policyValues("main-only")), `"ask"`, `"later"`, 1))
	_, err := f.put("k-fix", 0, bad)
	requireAPICode(t, err, api.CodeInvalidRequest, 400)
	if _, found, err := f.policyProject().readReceipt(scopedReceiptPath(policyOperation, "k-fix", "")); err != nil || found {
		t.Fatalf("a refused request left a receipt: found=%t err=%v", found, err)
	}
	written, err := f.put("k-fix", 0, policyValues("main-only"))
	if err != nil || written.Revision != 1 {
		t.Fatalf("the corrected request with the same key: %+v %v", written, err)
	}
	replayed, err := f.put("k-fix", 0, policyValues("main-only"))
	if err != nil || replayed.Epoch != written.Epoch || replayed.Revision != 1 {
		t.Fatalf("the replay: %+v %v", replayed, err)
	}
}

func TestPolicyRetryReplaysWithinTheAttributedCallerScope(t *testing.T) {
	var name atomic.Value
	name.Store("Dev One")
	f := newPolicyFixture(t, Hooks{Attribution: func(context.Context) (string, bool) { return name.Load().(string), true }})
	first, err := f.put("k-one", 0, policyValues("main-only"))
	if err != nil || first.UpdatedBy != "Dev One" {
		t.Fatalf("first %+v %v", first, err)
	}
	retry, err := f.put("k-one", 0, policyValues("main-only"))
	if err != nil || retry.Epoch != first.Epoch || retry.Revision != 1 || retry.UpdatedBy != "Dev One" {
		t.Fatalf("retry %+v %v", retry, err)
	}
	long := strings.Repeat("x", 300)
	name.Store(long)
	_, err = f.put("k-one", 0, policyValues("main-only"))
	requireAPICode(t, err, api.CodeInvalidRequest, 400)
	if _, found, err := f.policyProject().readReceipt(receiptScope{key: "k-one", caller: long}.receipt(policyOperation).key()); err != nil || found {
		t.Fatalf("the refused request left a receipt: found=%t err=%v", found, err)
	}
	name.Store("Dev One")
	again, err := f.put("k-one", 0, policyValues("main-only"))
	if err != nil || again.Epoch != first.Epoch || again.Revision != 1 || again.UpdatedBy != "Dev One" {
		t.Fatalf("the first caller's retry %+v %v", again, err)
	}
}
