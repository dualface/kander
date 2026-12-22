package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestValidateBindingRecords(t *testing.T) {
	t.Parallel()
	complete := []bindingAudit{
		{Attempt: "a1", Revision: 1, Receipt: "r1"},
		{Void: "a1"},
		{Attempt: "a2", Revision: 1, Receipt: "r1"},
		{Attempt: "a3", Revision: 2, Receipt: "r2"},
	}
	testassert.NoErr(t, validateBindingRecords(true, 2, complete))
	testassert.NoErr(t, validateBindingRecords(true, 1, complete[2:]), "a pending write must stay valid until it is voided")
	testassert.NoErr(t, validateBindingRecords(true, 1, []bindingAudit{{Attempt: "a1", Revision: 1}}), "one applied write without a receipt")
	testassert.NoErr(t, validateBindingRecords(false, 0, nil))

	for _, tc := range []struct {
		name    string
		bound   bool
		rev     uint64
		records []bindingAudit
		want    string
	}{
		{"duplicate attempt", true, 1, []bindingAudit{{Attempt: "a1", Revision: 1, Receipt: "r1"}, {Attempt: "a1", Revision: 2, Receipt: "r2"}}, "duplicate attempt a1"},
		{"duplicate receipt", true, 2, []bindingAudit{{Attempt: "a1", Revision: 1, Receipt: "r1"}, {Attempt: "a2", Revision: 2, Receipt: "r1"}}, "duplicate receipt r1"},
		{"pending write reuses an applied receipt", true, 1, []bindingAudit{{Attempt: "a1", Revision: 1, Receipt: "r1"}, {Attempt: "a2", Revision: 2, Receipt: "r1"}}, "duplicate receipt r1"},
		{"two pending writes share a receipt", true, 0, []bindingAudit{{Attempt: "a1", Revision: 1, Receipt: "r1"}, {Attempt: "a2", Revision: 1, Receipt: "r1"}}, "duplicate receipt r1"},
		{"duplicate revision", true, 1, []bindingAudit{{Attempt: "a1", Revision: 1, Receipt: "r1"}, {Attempt: "a2", Revision: 1, Receipt: "r2"}}, "duplicate applied revision 1"},
		{"missing revision", true, 2, []bindingAudit{{Attempt: "a2", Revision: 2, Receipt: "r2"}}, "expected 2 applied revisions, found 1"},
		{"voided applied write", true, 1, []bindingAudit{{Attempt: "a1", Revision: 1, Receipt: "r1"}, {Void: "a1"}}, "expected 1 applied revisions, found 0"},
		{"attempt and void", true, 0, []bindingAudit{{Attempt: "a1", Void: "a1"}}, "both attempt and void"},
		{"missing attempt", true, 0, []bindingAudit{{Revision: 1}}, "missing attempt"},
		{"unbound with revision", false, 1, complete, "unbound project at revision 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateBindingRecords(tc.bound, tc.rev, tc.records)
			testassert.True(t, err != nil && strings.Contains(err.Error(), tc.want), "validate = %v, want %q", err, tc.want)
		})
	}
}

func storedBindingRows(t *testing.T, data, name string, change func(tx *board.Tx) error) []board.StoredBindingAudit {
	t.Helper()
	store, err := board.OpenStore(filepath.Join(projectRoot(data, name), board.ProjectStoreFilename))
	testassert.NoErr(t, err)
	defer store.Close()
	if change != nil {
		testassert.NoErr(t, store.Write(context.Background(), change))
	}
	var rows []board.StoredBindingAudit
	testassert.NoErr(t, store.Read(context.Background(), func(r *board.ReadTx) error {
		var err error
		rows, err = r.ListBindingAudit()
		return err
	}))
	return rows
}

func TestCorruptBindingAuditKeepsOnlyThatProjectClosed(t *testing.T) {
	t.Parallel()
	const moved = "https://example.com/alpha-moved.git"
	for _, tc := range []struct {
		name, want string
		payload    func(first bindingAudit) any
	}{
		{"duplicate attempt", "duplicate attempt", func(r bindingAudit) any {
			r.Revision, r.Receipt = 2, "another-receipt"
			return r
		}},
		{"duplicate receipt", "duplicate receipt", func(r bindingAudit) any {
			r.Attempt = "another-attempt"
			return r
		}},
		{"pending write reuses an applied receipt", "duplicate receipt", func(r bindingAudit) any {
			r.Attempt, r.Revision = "another-attempt", 2
			return r
		}},
		{"duplicate revision", "duplicate applied revision", func(r bindingAudit) any {
			r.Attempt, r.Receipt = "another-attempt", "another-receipt"
			return r
		}},
		{"undecodable row", "corrupt repository binding audit row", func(bindingAudit) any { return []int{1} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			log := &reopenLog{}
			options := Options{DataDir: FastTempDir(t), Logger: slog.New(slog.NewJSONHandler(log, nil))}
			s, err := Open(options)
			testassert.NoErr(t, err)
			h := httptest.NewServer(s.Handler())
			c, err := client.New(h.URL, "policy-client")
			testassert.NoErr(t, err)
			c.Retries = 0
			alpha, err := c.Register(t.Context(), "alpha", "https://example.com/alpha.git")
			testassert.NoErr(t, err)
			beta, err := c.Register(t.Context(), "beta", "https://example.com/beta.git")
			testassert.NoErr(t, err)
			_, err = c.Project(alpha.ID).Rebind(t.Context(), "k-first", api.ProjectBindingUpdate{ExpectedRemote: alpha.Remote, Remote: moved})
			testassert.NoErr(t, err)
			h.Close()
			testassert.NoErr(t, s.Close())

			before := storedBindingRows(t, options.DataDir, "alpha", func(tx *board.Tx) error {
				rows, err := tx.ListBindingAudit()
				if err != nil {
					return err
				}
				var first bindingAudit
				if err := json.Unmarshal(rows[0].Payload, &first); err != nil {
					return err
				}
				payload, err := json.Marshal(tc.payload(first))
				if err != nil {
					return err
				}
				_, err = tx.AppendBindingAudit(board.StoredBindingAudit{Attempt: "seeded", Revision: 1, Payload: payload})
				return err
			})
			testassert.Eq(t, len(before), 2)

			s, err = Open(options)
			testassert.NoErr(t, err)
			h = httptest.NewServer(s.Handler())
			c, err = client.New(h.URL, "policy-client")
			testassert.NoErr(t, err)
			c.Retries = 0
			requireAPICode(t, testassert.ErrOf(c.Project(alpha.ID).Info(t.Context())), api.CodeNotReady, http.StatusServiceUnavailable)
			requireAPICode(t, testassert.ErrOf(c.Project(alpha.ID).Rebind(t.Context(), "k-first", api.ProjectBindingUpdate{ExpectedRemote: alpha.Remote, Remote: moved})), api.CodeNotReady, http.StatusServiceUnavailable)
			_, err = c.Project(beta.ID).Rebind(t.Context(), "k-beta", api.ProjectBindingUpdate{ExpectedRemote: beta.Remote, Remote: "https://example.com/beta-moved.git"})
			testassert.NoErr(t, err)
			h.Close()
			testassert.NoErr(t, s.Close())

			logged := false
			for _, r := range log.records(t) {
				text, _ := json.Marshal(r)
				logged = logged || strings.Contains(string(text), tc.want)
			}
			testassert.True(t, logged, "the log does not name the cause %q", tc.want)
			testassert.True(t, reflect.DeepEqual(storedBindingRows(t, options.DataDir, "alpha", nil), before), "refusal changed the stored binding rows")
			reg, _, err := readRegistryState(options.DataDir)
			testassert.NoErr(t, err)
			testassert.Eq(t, reg.BindingRevisions[alpha.ID], uint64(1))
			testassert.Eq(t, registeredAlpha(t, reg).Remote, moved)
		})
	}
}

func TestWriteBindingRefusesUntrustedRecords(t *testing.T) {
	t.Parallel()
	const next = "https://example.invalid/next"
	f := newRebindFixture(t)
	_, err := f.project.Rebind(t.Context(), "k-once", api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: "https://example.invalid/new"})
	testassert.NoErr(t, err)
	p := f.policyProject()
	write := func(key string) error {
		p.server.mu.Lock()
		defer p.server.mu.Unlock()
		return p.writeBinding(receiptScope{key: key}, "https://example.invalid/new", next, "policy-client").err
	}
	requireAPICode(t, write("k-once"), api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)

	records, err := p.readBindingAudit()
	testassert.NoErr(t, err)
	testassert.Eq(t, len(records), 1)
	dup := records[0]
	dup.Revision, dup.Receipt = 2, "another-receipt"
	testassert.NoErr(t, p.appendBindingAudit(dup))
	requireAPICode(t, write("k-new"), api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)
	requireAPICode(t, testassert.ErrOf(f.project.Rebind(t.Context(), "k-other", api.ProjectBindingUpdate{ExpectedRemote: "https://example.invalid/new", Remote: next})), api.CodeEvidenceIncomplete, http.StatusUnprocessableEntity)
	testassert.Err(t, p.openBindingAudit(), "openBindingAudit must refuse a duplicate attempt")

	after, err := p.readBindingAudit()
	testassert.NoErr(t, err)
	testassert.Eq(t, len(after), 2, "a corrupt log must not get void or write rows")
	testassert.Eq(t, p.server.bindingRevisions[p.info.ID], uint64(1))
}
