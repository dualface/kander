package api

import (
	"time"

	"github.com/dualface/kander/v2/internal/board"
)

type SnapshotQuery struct {
	Tasks []string `json:"tasks"`
}
type BoardSnapshot struct {
	Flows map[string]*TaskFlow `json:"flows,omitempty"`

	ObservedAt time.Time             `json:"observed_at"`
	View       board.CapturedView    `json:"view"`
	Claims     map[string]*ClaimView `json:"claims"`

	Cursor string `json:"cursor"`
}

type CheckQuery struct {
	Tasks []string `json:"tasks,omitempty"`
	All   bool     `json:"all,omitzero"`
}
type CheckResult struct {
	Code        int      `json:"code"`
	Output      string   `json:"output"`
	Diagnostics []string `json:"diagnostics"`
	Warnings    []string `json:"warnings,omitempty"`
}
