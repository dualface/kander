package server

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

func TestLocalAutomaticBindingDefersUncertainBoard(t *testing.T) {
	for _, damage := range []string{"miscellaneous", "duplicate", "missing-spec", "unreadable-document"} {
		t.Run(damage, func(t *testing.T) {
			s := openIdentityServer(t, t.TempDir(), nil)
			defer s.Close()
			info := registerName(t, s, "golf")
			h := httptest.NewServer(s.Handler())
			defer h.Close()
			c, err := client.New(h.URL, "client")
			if err != nil {
				t.Fatal(err)
			}
			c.Retries = 0
			root := info.BoardPath
			if damage == "miscellaneous" {
				if err := os.WriteFile(filepath.Join(root, "todo", "notes.md"), []byte("unrelated notes\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				task, err := c.Project(info.ID).NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "damaged", Title: "Damaged fixture", Language: "en"})
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(root, "backlog", task.TaskID, "spec.md")
				switch damage {
				case "duplicate":
					data, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					duplicate := filepath.Join(root, "todo", task.TaskID)
					if err := os.Mkdir(duplicate, 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(duplicate, "spec.md"), data, 0o600); err != nil {
						t.Fatal(err)
					}
				case "missing-spec":
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				case "unreadable-document":
					if err := os.WriteFile(path, []byte{0xff}, 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			// Board reads may create lock files; prime those before comparing
			// durable contents written by the registration itself.
			if _, err := board.Scan(root); err != nil {
				t.Fatal(err)
			}
			if _, err := board.ListCoordinatorCheckpoints(t.Context(), root); err != nil {
				t.Fatal(err)
			}
			before := treeSnapshot(t, filepath.Join(s.data, "projects"))
			request := api.RegisterProject{Name: "golf", Local: api.LocalRemote("client", strings.Repeat("a", 64))}
			got, err := c.RegisterBinding(t.Context(), request)
			if err != nil || got.Remote != "" {
				t.Fatalf("automatic registration must defer: %+v %v", got, err)
			}
			request.Mode = "local"
			if _, err := c.RegisterBinding(t.Context(), request); err == nil {
				t.Fatal("explicit binding accepted an incomplete scan")
			}
			after := treeSnapshot(t, filepath.Join(s.data, "projects"))
			if len(before) != len(after) {
				t.Fatal("uncertain registration wrote project records")
			}
			for path, data := range before {
				if after[path] != data {
					t.Fatalf("uncertain registration changed %s", path)
				}
			}
		})
	}
}

func TestLocalBindingCheckpointReadFailureRemainsFatal(t *testing.T) {
	for _, damage := range []string{"missing-spec", "unreadable-document"} {
		t.Run(damage, func(t *testing.T) {
			f := newPolicyFixture(t, Hooks{})
			p := f.policyProject()
			const group = "20261130-binding-group"
			task, err := f.project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "member", Title: "Member", Language: "en"})
			if err != nil {
				t.Fatal(err)
			}
			text := strings.Replace(task.Text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
			if _, err := f.project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := board.ClaimCoordinator(t.Context(), p.board, board.CoordinatorClaim{GroupID: group, Owner: "codex", Token: "coordinator-test", Basis: "test", Members: []string{task.TaskID}}); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(p.board, "backlog", task.TaskID, "spec.md")
			if damage == "missing-spec" {
				err = os.Remove(path)
			} else {
				err = os.WriteFile(path, []byte{0xff}, 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, mode := range []string{"", "local"} {
				_, _, err := f.srv.register(api.RegisterProject{Name: "golf", Local: api.LocalRemote("client", strings.Repeat("a", 64)), Mode: mode})
				if err == nil {
					t.Fatalf("mode %q ignored unreadable checkpoint member", mode)
				}
				if !strings.Contains(err.Error(), group) || !strings.Contains(err.Error(), task.TaskID) {
					t.Fatalf("member failure lost its identity: %v", err)
				}
				if p.info.Remote != "" {
					t.Fatal("failed member inspection changed binding")
				}
			}
		})
	}
}
