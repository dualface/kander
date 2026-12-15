package issue

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
)

const (
	TriageJSONName     = "issue.json"
	TriageMarkdownName = "issue.md"
)

type TriageEvidence struct {
	JSONPath     string
	MarkdownPath string
}

type TriageOptions struct {
	OperationID string
	CardID      string
	Agent       string
	Launcher    string
}

type TriageLaunch struct {
	Action       *remote.ActionJournal
	ProjectDir   string
	CardSnapshot *board.TaskSummary
	RefineCard   bool
	ResultSync   bool
	Root         string
	Repository   Repository
	Number       int
	CardID       string
	JSONPath     string
	MarkdownPath string
	Agent        string
	Launcher     string
}

type TriageOutcome struct {
	Agent    string
	Launcher string
	Address  string
	Warnings []string
}

type TriageStarter func(TriageLaunch) (TriageOutcome, error)

var triageStarter TriageStarter

func SetTriageStarter(starter TriageStarter) {
	triageStarter = starter
}

var launcherGate func(launcher string) error

func SetLauncherGate(gate func(launcher string) error) { launcherGate = gate }

func gateLauncher(launcher string) error {
	if launcherGate == nil {
		return nil
	}
	return launcherGate(launcher)
}

func TriageDirectoryName(repository Repository, number int) string {
	return slugSegment(repository.Owner) + "-" + slugSegment(repository.Name) + "-" + strconv.Itoa(number)
}

func PrepareTriage(ctx context.Context, provider IssueProvider, root string, repository Repository, number int) (TriageEvidence, error) {
	if provider == nil {
		return TriageEvidence{}, NewError(ErrorCLIUnavailable, "triage", "no issue provider is registered")
	}
	if err := repository.Validate(); err != nil {
		return TriageEvidence{}, err
	}
	if number <= 0 {
		return TriageEvidence{}, NewError(ErrorInvalidQuery, "number", strconv.Itoa(number))
	}
	snapshot, err := provider.GetIssue(ctx, repository, number, true)
	if err != nil {
		return TriageEvidence{}, err
	}
	record, err := BuildImportSnapshot(snapshot)
	if err != nil {
		return TriageEvidence{}, err
	}
	if err := validateImportIdentity(record, repository, number); err != nil {
		return TriageEvidence{}, err
	}
	encoded, err := MarshalImportSnapshot(record)
	if err != nil {
		return TriageEvidence{}, err
	}
	directory, err := board.EnsureCacheDir(root, "triage", TriageDirectoryName(repository, number))
	if err != nil {
		return TriageEvidence{}, err
	}
	markdownPath := filepath.Join(directory, TriageMarkdownName)
	if err := fs.WriteTextAtomic(root, markdownPath, RenderImportMarkdown(record), true); err != nil {
		return TriageEvidence{}, err
	}
	jsonPath := filepath.Join(directory, TriageJSONName)
	if err := fs.WriteTextAtomic(root, jsonPath, string(encoded), true); err != nil {
		return TriageEvidence{}, err
	}
	return TriageEvidence{
		JSONPath:     jsonPath,
		MarkdownPath: markdownPath,
	}, nil
}

func TriageError(err error) string {
	if err == nil {
		return ""
	}
	var structured *Error
	if errors.As(err, &structured) {
		return Message(err)
	}
	return Sanitize(err.Error())
}
