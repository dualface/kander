package server

import (
	"net/http"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func (s *Server) snapshotRoutes(mux *routeTable) {
	s.projectRoute(mux, "POST /api/v1/projects/{project}/check", func(p *project, r *http.Request) outcome {
		var query api.CheckQuery
		if err := decode(r, &query); err != nil {
			return outcome{err: err}
		}
		if len(query.Tasks) > 10000 {
			return outcome{err: apiError(api.CodeInvalidRequest, "check selection exceeds its bound")}
		}
		var code int
		var output string
		var diagnostics []string
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			code, output, diagnostics, e = rd.CheckBoard(query.Tasks, query.All)
			return e
		})
		return result(http.StatusOK, api.CheckResult{Code: code, Output: output, Diagnostics: diagnostics}, err)
	})

	s.projectRoute(mux, "POST /api/v1/projects/{project}/snapshot", func(p *project, r *http.Request) outcome {
		var query api.SnapshotQuery
		if err := decode(r, &query); err != nil {
			return outcome{err: err}
		}
		if len(query.Tasks) > 10000 || len(query.Groups) > 1000 {
			return outcome{err: apiError(api.CodeInvalidRequest, "snapshot selection exceeds its bound")}
		}
		for _, group := range query.Groups {
			if !board.ValidTaskGroup(group) {
				return outcome{err: apiError(api.CodeInvalidRequest, "invalid snapshot group identity")}
			}
		}
		if err := p.lockBoard(); err != nil {
			return outcome{err: err}
		}
		defer p.unlockBoard()
		cursor, _, err := p.server.events.headCursor(r.Context())
		if err != nil {
			return outcome{err: err}
		}
		var out api.BoardSnapshot
		err = p.readTx(r.Context(), func(rd *board.ReadTx) error {
			scanned, err := rd.ScanDispatches(query.Tasks)
			if err != nil {
				return err
			}
			view, err := board.CaptureView(scanned, "project:"+p.info.ID)
			if err != nil {
				return err
			}
			out = api.BoardSnapshot{Coordinators: map[string]api.CoordinatorSummary{}, ObservedAt: p.server.now(), View: view, Claims: map[string]*api.ClaimView{}, Blocked: map[string]string{}, Cursor: cursor}
			flows, err := readFlows(rd)
			if err != nil {
				return err
			}
			out.Flows = map[string]*api.TaskFlow{}
			for id := range scanned.Entries {
				if flows[id] != nil {
					if peerProtocolOf(r) < api.FinishProtocolVersion {
						if err := requireFlowPeer(flows[id]); err != nil {
							return err
						}
					}
					out.Flows[id] = flows[id]
				}
				claim, found, err := p.readClaimTx(rd, id)
				if err != nil {
					return err
				}
				if found {
					out.Claims[id] = claim.view(p.server.now())
				}
			}
			for _, group := range query.Groups {
				value, err := p.groupViewTx(rd, group)
				if err != nil {
					return err
				}
				summary := api.CoordinatorSummary{GroupID: group, Claim: value.Claim}
				if checkpoint := value.Checkpoint; checkpoint != nil {
					summary.Revision, summary.Epoch, summary.ContentHash = checkpoint.Revision, checkpoint.Authority.Epoch, checkpoint.ContentHash
					for _, id := range checkpoint.BlockedMembers() {
						out.Blocked[id] = checkpoint.Members[id].Blocked.Reason
					}
				}
				out.Coordinators[group] = summary
			}
			return nil
		})
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: out}
	})
}
