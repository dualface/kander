package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/projectbinding"
	"github.com/dualface/kander/v2/internal/statemachine/projectrename"
	"github.com/dualface/kander/v2/internal/testassert"
)

type registryWriteRow struct {
	attempt, void string
	revision      uint64
}

type registryWriteOp struct {
	name      string
	eventType string
	fixture   func(t *testing.T) *policyFixture
	write     func(t *testing.T, f *policyFixture, key string) error
	rows      func(t *testing.T, p *project) []registryWriteRow
	revision  func(reg registry, id string) uint64
	applied   func(info api.Project) bool
	broken    func(p *project) bool
	settled   func(t *testing.T, f *policyFixture) (committed, voided func() int)
}

func registryWriteOps() []registryWriteOp {
	const nextRemote = "https://example.invalid/new"
	return []registryWriteOp{
		{
			name:      "rebind",
			eventType: api.EventTypeProjectRebound,
			fixture:   newRebindFixture,
			write: func(t *testing.T, f *policyFixture, key string) error {
				_, err := f.project.Rebind(t.Context(), key, api.ProjectBindingUpdate{ExpectedRemote: rebindOldRemote, Remote: nextRemote})
				return err
			},
			rows: func(t *testing.T, p *project) []registryWriteRow {
				var rows []registryWriteRow
				for _, r := range bindingRecords(t, p) {
					rows = append(rows, registryWriteRow{r.Attempt, r.Void, r.Revision})
				}
				return rows
			},
			revision: func(reg registry, id string) uint64 { return reg.BindingRevisions[id] },
			applied:  func(info api.Project) bool { return info.Remote == nextRemote },
			broken:   func(p *project) bool { return p.bindingBroken },
			settled: func(t *testing.T, f *policyFixture) (func() int, func() int) {
				steps, mu := attachBindingObserver(f.srv)
				count := func(match func(projectbinding.Event) bool) func() int {
					return func() int {
						mu.Lock()
						defer mu.Unlock()
						n := 0
						for _, s := range *steps {
							if s.ok && match(s.event) {
								n++
							}
						}
						return n
					}
				}
				return count(func(ev projectbinding.Event) bool { _, ok := ev.(projectbinding.RebindCommit); return ok }),
					count(func(ev projectbinding.Event) bool {
						switch ev.(type) {
						case projectbinding.RebindVoid, projectbinding.RebindVoidFailed:
							return true
						}
						return false
					})
			},
		},
		{
			name:      "rename",
			eventType: api.EventTypeProjectRenamed,
			fixture:   newRebindFixture,
			write: func(t *testing.T, f *policyFixture, key string) error {
				_, err := f.project.Rename(t.Context(), key, api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"})
				return err
			},
			rows: func(t *testing.T, p *project) []registryWriteRow {
				t.Helper()
				records, err := p.readRenameAudit()
				testassert.NoErr(t, err)
				var rows []registryWriteRow
				for _, r := range records {
					rows = append(rows, registryWriteRow{r.Attempt, r.Void, r.Revision})
				}
				return rows
			},
			revision: func(reg registry, id string) uint64 { return reg.RenameRevisions[id] },
			applied:  func(info api.Project) bool { return info.Name == "golf-v2" },
			broken:   func(p *project) bool { return p.renameBroken },
			settled: func(t *testing.T, f *policyFixture) (func() int, func() int) {
				steps, mu := attachRenameObserver(f.srv)
				count := func(match func(projectrename.Event) bool) func() int {
					return func() int {
						mu.Lock()
						defer mu.Unlock()
						n := 0
						for _, s := range *steps {
							if s.ok && match(s.event) {
								n++
							}
						}
						return n
					}
				}
				return count(func(ev projectrename.Event) bool { _, ok := ev.(projectrename.RenameCommit); return ok }),
					count(func(ev projectrename.Event) bool {
						switch ev.(type) {
						case projectrename.RenameVoid, projectrename.RenameVoidFailed:
							return true
						}
						return false
					})
			},
		},
	}
}

func registryEvents(t *testing.T, f *policyFixture, eventType string) int {
	t.Helper()
	hist, err := f.project.EventsHistory(t.Context(), api.EventHistoryOptions{Types: []string{eventType}})
	testassert.NoErr(t, err)
	return len(hist.Events)
}

func pendingControlEvents(t *testing.T, p *project) int {
	t.Helper()
	count := 0
	testassert.NoErr(t, p.readTx(context.Background(), func(r *board.ReadTx) error {
		rows, err := r.ListPendingControlEvents()
		count = len(rows)
		return err
	}))
	return count
}

func diskRegistryRevision(t *testing.T, f *policyFixture, op registryWriteOp) uint64 {
	t.Helper()
	reg, _, err := readRegistryState(f.data)
	testassert.NoErr(t, err)
	return op.revision(reg, f.info.ID)
}

func requireProject(t *testing.T, f *policyFixture, op registryWriteOp, applied bool) {
	t.Helper()
	info, err := f.project.Info(t.Context())
	testassert.NoErr(t, err)
	testassert.Eq(t, op.applied(info), applied, "project = %+v", info)
}

func TestFailedRegistryWriteSettlesFromDisk(t *testing.T) {
	t.Parallel()
	injected := errors.New("injected registry failure")
	for _, op := range registryWriteOps() {
		t.Run(op.name+" committed when the replacement reached the disk", func(t *testing.T) {
			t.Parallel()
			f := op.fixture(t)
			events := registryEvents(t, f, op.eventType)
			commits, voids := op.settled(t, f)
			f.srv.registryReplacedFault = func() error { return injected }
			testassert.NoErr(t, op.write(t, f, "k-replaced"), "a replaced registry must be answered as committed")
			f.srv.registryReplacedFault = nil

			testassert.Eq(t, diskRegistryRevision(t, f, op), uint64(1))
			testassert.Eq(t, commits(), 1)
			testassert.Eq(t, voids(), 0)
			testassert.False(t, op.broken(f.policyProject()))
			rows := op.rows(t, f.policyProject())
			testassert.Eq(t, len(rows), 1, "rows: %+v", rows)
			requireProject(t, f, op, true)
			testassert.Eq(t, registryEvents(t, f, op.eventType), events+1)

			restartFixtureByID(t, f, f.info.ID)
			requireProject(t, f, op, true)
			testassert.Eq(t, len(op.rows(t, f.policyProject())), 1, "restart must not void a committed write")
			testassert.NoErr(t, op.write(t, f, "k-replaced"))
			testassert.Eq(t, len(op.rows(t, f.policyProject())), 1, "the retry must replay the committed write")
			testassert.Eq(t, diskRegistryRevision(t, f, op), uint64(1))
			testassert.Eq(t, registryEvents(t, f, op.eventType), events+1)
		})

		t.Run(op.name+" voided when the disk keeps the old revision", func(t *testing.T) {
			t.Parallel()
			f := op.fixture(t)
			events := registryEvents(t, f, op.eventType)
			commits, voids := op.settled(t, f)
			f.srv.registryFault = func() error { return injected }
			testassert.Err(t, op.write(t, f, "k-kept"))
			f.srv.registryFault = nil

			testassert.Eq(t, diskRegistryRevision(t, f, op), uint64(0))
			testassert.Eq(t, commits(), 0)
			testassert.Eq(t, voids(), 1)
			testassert.False(t, op.broken(f.policyProject()))
			rows := op.rows(t, f.policyProject())
			testassert.True(t, len(rows) == 2 && rows[1].void == rows[0].attempt, "rows: %+v", rows)
			requireProject(t, f, op, false)
			testassert.Eq(t, pendingControlEvents(t, f.policyProject()), 0)

			restartFixtureByID(t, f, f.info.ID)
			requireProject(t, f, op, false)
			testassert.Eq(t, len(op.rows(t, f.policyProject())), 2)
			testassert.NoErr(t, op.write(t, f, "k-kept"))
			requireProject(t, f, op, true)
			testassert.Eq(t, len(op.rows(t, f.policyProject())), 3)
			testassert.Eq(t, registryEvents(t, f, op.eventType), events+1)
		})

		for _, replaced := range []bool{true, false} {
			name := " undecided while the disk is unreadable, kept"
			if replaced {
				name = " undecided while the disk is unreadable, replaced"
			}
			t.Run(op.name+name, func(t *testing.T) {
				t.Parallel()
				f := op.fixture(t)
				events := registryEvents(t, f, op.eventType)
				commits, voids := op.settled(t, f)
				if replaced {
					f.srv.registryReplacedFault = func() error { return injected }
				} else {
					f.srv.registryFault = func() error { return injected }
				}
				f.srv.registryReadFault = func() error { return errors.New("injected registry read failure") }
				err := op.write(t, f, "k-undecided")
				var failure *api.Error
				testassert.True(t, errors.As(err, &failure), "want an API error, got %v", err)
				testassert.Eq(t, failure.Code, api.CodeInternal)
				testassert.Eq(t, failure.Message, registryUndecidedMessage)
				f.srv.registryFault, f.srv.registryReplacedFault, f.srv.registryReadFault = nil, nil, nil

				p := f.policyProject()
				testassert.Eq(t, commits(), 0)
				testassert.Eq(t, voids(), 0, "an undecided write must not step a void")
				rows := op.rows(t, p)
				testassert.True(t, len(rows) == 1 && rows[0].void == "", "an undecided write must not append a void row: %+v", rows)
				testassert.Eq(t, pendingControlEvents(t, p), 1, "the pending event waits for the restart")
				testassert.Eq(t, registryEvents(t, f, op.eventType), events)
				requireProject(t, f, op, false)
				for _, other := range registryWriteOps() {
					testassert.True(t, other.broken(p), "%s must wait for the restart", other.name)
					requireAPICode(t, other.write(t, f, "k-while-undecided"), api.CodeNotReady, http.StatusServiceUnavailable)
				}
				testassert.Eq(t, len(op.rows(t, p)), 1)

				restartFixtureByID(t, f, f.info.ID)
				requireProject(t, f, op, replaced)
				rows = op.rows(t, f.policyProject())
				if replaced {
					testassert.Eq(t, len(rows), 1, "restart must not void a replaced write: %+v", rows)
					testassert.Eq(t, registryEvents(t, f, op.eventType), events+1)
				} else {
					testassert.True(t, len(rows) == 2 && rows[1].void == rows[0].attempt, "restart must void the kept write: %+v", rows)
					testassert.Eq(t, registryEvents(t, f, op.eventType), events)
				}
				testassert.NoErr(t, op.write(t, f, "k-undecided"))
				requireProject(t, f, op, true)
				testassert.Eq(t, diskRegistryRevision(t, f, op), uint64(1), "the write must commit exactly once")
				testassert.Eq(t, registryEvents(t, f, op.eventType), events+1)
			})
		}

		t.Run(op.name+" undecided write followed by another project's registry write", func(t *testing.T) {
			t.Parallel()
			f := op.fixture(t)
			f.srv.registryReplacedFault = func() error { return injected }
			f.srv.registryReadFault = func() error { return injected }
			testassert.Err(t, op.write(t, f, "k-undecided"))
			f.srv.registryReplacedFault, f.srv.registryReadFault = nil, nil
			testassert.Eq(t, diskRegistryRevision(t, f, op), uint64(1))
			testassert.NoErr(t, testassert.ErrOf(f.client.Register(t.Context(), "hotel", "https://example.invalid/hotel")))
			testassert.Eq(t, diskRegistryRevision(t, f, op), uint64(0), "the running server writes the revision it serves")

			restartFixtureByID(t, f, f.info.ID)
			requireProject(t, f, op, false)
			rows := op.rows(t, f.policyProject())
			testassert.True(t, len(rows) == 2 && rows[1].void == rows[0].attempt, "rows: %+v", rows)
			testassert.NoErr(t, op.write(t, f, "k-undecided"))
			requireProject(t, f, op, true)
		})
	}
}

func TestFailedRegistryOutcomeClassification(t *testing.T) {
	t.Parallel()
	id := api.ProjectID("golf")
	revisions := func(reg registry) map[string]uint64 { return reg.RenameRevisions }
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, data string)
		want  registryOutcome
		fails bool
	}{
		{"new revision", func(t *testing.T, data string) { writeOutcomeRegistry(t, data, id, 5) }, registryReplaced, false},
		{"old revision", func(t *testing.T, data string) { writeOutcomeRegistry(t, data, id, 4) }, registryKept, false},
		{"other revision", func(t *testing.T, data string) { writeOutcomeRegistry(t, data, id, 6) }, registryUndecided, true},
		{"project not listed", func(t *testing.T, data string) { writeOutcomeRegistry(t, data, api.ProjectID("hotel"), 5) }, registryUndecided, true},
		{"no registry file", func(*testing.T, string) {}, registryUndecided, true},
		{"damaged registry", func(t *testing.T, data string) {
			testassert.NoErr(t, os.WriteFile(filepath.Join(data, "projects.json"), []byte("{"), 0o600))
		}, registryUndecided, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := &Server{data: FastTempDir(t)}
			tc.setup(t, s.data)
			got, err := s.failedRegistryOutcome(id, revisions, 4, 5)
			testassert.Eq(t, got, tc.want)
			testassert.Eq(t, err != nil, tc.fails, "err = %v", err)
		})
	}
}

func writeOutcomeRegistry(t *testing.T, data, id string, revision uint64) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"projects":         map[string]any{"format": retiredFormat, "entries": []registryProject{{ID: id, Name: "golf", Dir: "golf"}}},
		"rename_revisions": map[string]uint64{id: revision},
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(data, "projects.json"), raw, 0o600))
}
