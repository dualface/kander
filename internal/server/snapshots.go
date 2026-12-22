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
		var diagnostics, warnings []string
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			code, output, diagnostics, warnings, e = rd.CheckBoard(query.Tasks, query.All)
			return e
		})
		return result(http.StatusOK, api.CheckResult{Code: code, Output: output, Diagnostics: diagnostics, Warnings: warnings}, err)
	})

	s.projectRoute(mux, "POST /api/v1/projects/{project}/snapshot", func(p *project, r *http.Request) outcome {
		var query api.SnapshotQuery
		if err := decode(r, &query); err != nil {
			return outcome{err: err}
		}
		if len(query.Tasks) > 10000 {
			return outcome{err: apiError(api.CodeInvalidRequest, "snapshot selection exceeds its bound")}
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
			out = api.BoardSnapshot{ObservedAt: p.server.now(), View: view, Claims: map[string]*api.ClaimView{}, Cursor: cursor}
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

			return nil
		})
		if err != nil {
			return outcome{err: err}
		}
		return outcome{status: http.StatusOK, body: out}
	})
}
