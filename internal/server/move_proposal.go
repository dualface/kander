package server

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func (p *project) refuseBareMoveOfProposal(tx *board.Tx, task string, claim claimRecord) error {
	snapshot, err := tx.Snapshot(task)
	if err != nil {
		return err
	}
	if board.TaskGroupFrom(snapshot.Text) == "" || board.MetadataFrom(snapshot.Text, "DISPATCH_ID") != "" {
		return nil
	}
	pending, err := p.preparableProposals(tx, task, claim, snapshot.Revision)
	if err != nil || len(pending) == 0 {
		return err
	}
	var parts, answers []string
	usable := false
	for _, proposal := range pending {
		part := fmt.Sprintf("request %s proposes dispatch %s", proposal.request.ID, proposal.request.Dispatch.ID)
		if proposal.unusable {
			part += " (no dispatch can be prepared with that ID: ask the sender to propose again with a valid dispatch ID)"
		} else {
			usable = true
		}
		parts = append(parts, part)
		answers = append(answers, fmt.Sprintf("kander request answer %s %s rejected", task, proposal.request.ID))
	}
	message := "move into working needs the dispatch of a pending proposal: " + strings.Join(parts, "; ") + "."
	if usable {
		message += " Run kander dispatch prepare for a proposal that can be prepared and move with --dispatch-id and --execution-epoch."
	}
	return apiError(api.CodeEvidenceIncomplete, message+" To reject a proposal instead, answer its request:\n"+strings.Join(answers, "\n"))
}

type pendingProposal struct {
	request  api.CollabRequest
	unusable bool
}

func (p *project) preparableProposals(tx *board.Tx, task string, claim claimRecord, cardRevision uint64) ([]pendingProposal, error) {
	requests, err := p.readRequestsTx(&tx.ReadTx, task)
	if err != nil {
		return nil, err
	}
	var pending []pendingProposal
	for _, request := range requests {
		if request.Dispatch == nil {
			continue
		}
		frame, event := p.prepareEvent(request, len(proposalsOf(requests, request.Dispatch.ID)), claim, cardRevision, true)
		if !newRequestKernel(frame, &request).accepts(event) {
			continue
		}
		var refusal *board.Error
		switch _, err := tx.ReadDispatchFull(task, request.Dispatch.ID); {
		case err == nil:
		case errors.Is(err, os.ErrNotExist):
			pending = append(pending, pendingProposal{request: request})
		case errors.As(err, &refusal) && refusal.Code == "board.dispatch_conflict":
			pending = append(pending, pendingProposal{request: request, unusable: true})
		default:
			return nil, err
		}
	}
	return pending, nil
}
