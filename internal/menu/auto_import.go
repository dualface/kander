package menu

import (
	"context"
	"fmt"
	"time"
)

type AutoImportStepError struct {
	Step         string
	Reason       string
	RetryCommand string
	Err          error
}

func (e *AutoImportStepError) Error() string {
	if e.RetryCommand != "" {
		return fmt.Sprintf("%s: %s (%s)", e.Step, e.Reason, e.RetryCommand)
	}
	return fmt.Sprintf("%s: %s", e.Step, e.Reason)
}

func (e *AutoImportStepError) Unwrap() error { return e.Err }

type AutoImportStatus string

const (
	AutoImportNone            AutoImportStatus = "none"
	AutoImportNeeded          AutoImportStatus = "needed"
	AutoImportAlreadyImported AutoImportStatus = "already_imported"
	AutoImportBlocked         AutoImportStatus = "blocked"
	AutoImportIndeterminate   AutoImportStatus = "indeterminate"
)

type AutoImportInspectOptions struct {
	Dir string
}

type AutoImportPlan struct {
	ProjectRoot           string
	BoardDir              string
	TotalCards            int
	ActiveCards           int
	ActiveCardIDs         []string
	CardIDs               []string
	ProjectName           string
	ProjectNameTentative  bool
	AlreadyBound          bool
	BoundProjectID        string
	Binding               string
	GitRemote             string
	ExplicitLocal         bool
	BindingDeferred       bool
	ServerURL             string
	OverlayServerOverride bool
	WillStartLocalServer  bool
	WillRunInstallSteps   bool
	WillRegisterServices  bool
	Summary               string
}

type AutoImportDecision struct {
	Status                  AutoImportStatus
	Plan                    *AutoImportPlan
	BoardDir                string
	ProjectRoot             string
	ProjectName             string
	ProjectID               string
	ServerURL               string
	AlreadyImportedByCardID bool
	Reason                  string
	SuggestedCommand        string
}

type AutoImportProgress struct {
	Step    string
	Message string
	Done    int
	Total   int
}

type AutoImportRunOptions struct {
	OnProgress func(AutoImportProgress)
	OnRemark   func(code, text string)
}

type AutoImportResult struct {
	Tasks            int
	Existing         bool
	ProjectName      string
	ProjectID        string
	ServerURL        string
	Binding          string
	BindingDeferred  bool
	ConfigBackupPath string
	RulesWritten     []string
	StartBranch      string
	TakeoverCommands []string
	Warnings         []string
	InstallFailures  []string
	BoardDir         string
	ProjectRoot      string
	PolicyWritten    bool
}

type AutoImportRecordOptions struct {
	BoardDir    string
	Status      string
	ServerURL   string
	ProjectID   string
	ProjectName string
	RecordedAt  time.Time
}

var (
	InspectAutoImport func(ctx context.Context, opts AutoImportInspectOptions) (AutoImportDecision, error)
	RunAutoImport     func(ctx context.Context, plan AutoImportPlan, opts AutoImportRunOptions) (AutoImportResult, error)
	RecordAutoImport  func(opts AutoImportRecordOptions) error
)
