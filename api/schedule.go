package api

import "github.com/dualface/kander/v2/internal/board"

type AuthorizedCardBinding = board.AuthorizedCardBinding
type StartAuthorization = board.StartAuthorization
type ScheduledStart = board.ScheduledStart

type StartCheck struct {
	ProjectID       string `json:"project_id"`
	TaskID          string `json:"task_id"`
	AuthorizationID string `json:"authorization_id"`
	Attempt         int    `json:"attempt"`
}

type StartCheckFailure struct {
	TaskID  string `json:"task_id"`
	Attempt int    `json:"attempt"`
	Code    string `json:"code"`
}

func StartContractDigest(text string) string { return board.ContractDigest(text) }

const (
	ScheduleWaiting   = board.ScheduleWaiting
	ScheduleReady     = board.ScheduleReady
	ScheduleStarting  = board.ScheduleStarting
	ScheduleConfirmed = board.ScheduleConfirmed
	ScheduleBlocked   = board.ScheduleBlocked
	ScheduleRetry     = board.ScheduleRetry
)
