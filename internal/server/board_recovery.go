package server

import (
	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/boardrecovery"
)

func (p *project) recoveryState(prepared, unpartitioned bool) boardrecovery.State {
	return boardrecovery.State{
		Phase:          boardrecovery.ProjectPhaseReady,
		Prepared:       prepared,
		Unpartitioned:  unpartitioned,
		RecoverySettle: p.recoverySettle,
		LeasesSettled:  !p.recoverySettle && !p.recoveryLeasePending,
		IndexValid:     p.store != nil,
		WorkerActive:   false,
	}
}

func (p *project) requireRecoveryLeasesReady() error {
	if boardrecovery.LeasesReady(p.recoveryState(false, false), boardrecovery.Params{}) {
		return nil
	}
	return apiError(api.CodeNotReady, "project "+p.info.Name+" is recovering active leases; retry shortly")
}

func (p *project) checkClaimAdmission(id string, revision uint64, branchMode string) error {
	if err := p.requireRecoveryLeasesReady(); err != nil {
		return err
	}
	return p.checkSnapshotClaim(p.taskClaimCreatesSnapshot(id), revision, branchMode)
}

func isPendingBoardTransaction(error) bool {
	return false
}

func (p *project) recoverBoardTransactions() (boardrecovery.State, error) {
	return p.recoveryState(false, false), nil
}
