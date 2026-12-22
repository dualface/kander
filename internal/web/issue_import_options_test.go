package web

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
)

type issueImportOptionsFile struct {
	Types        []string `json:"types"`
	Difficulties []string `json:"difficulties"`
	Risks        []string `json:"risks"`
	Scales       []string `json:"scales"`
}

func TestIssueImportOptionsMatchBoard(t *testing.T) {
	path := filepath.Join("..", "..", "web", "src", "components", "issues", "importOptions.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var got issueImportOptionsFile
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal %s: %v", path, err)
	}
	if want := board.TaskTypes(); !slices.Equal(got.Types, want) {
		t.Errorf("types mismatch: got %v, want %v", got.Types, want)
	}
	if !slices.Equal(got.Difficulties, board.Difficulties) {
		t.Errorf("difficulties mismatch: got %v, want %v", got.Difficulties, board.Difficulties)
	}
	if !slices.Equal(got.Risks, board.Risks) {
		t.Errorf("risks mismatch: got %v, want %v", got.Risks, board.Risks)
	}
	if !slices.Equal(got.Scales, board.Scales) {
		t.Errorf("scales mismatch: got %v, want %v", got.Scales, board.Scales)
	}
}
