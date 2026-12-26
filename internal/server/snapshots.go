package server

import (
	"net/http"
	"time"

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
		var cursor string
		var observedAt time.Time
		var out api.BoardSnapshot
		err := p.readPinnedTx(r.Context(), func() error {
			var err error
			cursor, _, err = p.server.events.headCursor(r.Context())
			if err != nil {
				return err
			}
			observedAt = p.server.now()
			return nil
		}, func(rd *board.ReadTx) error {
			scanned, err := rd.ScanDispatches(query.Tasks)
			if err != nil {
				return err
			}
			view, err := board.CaptureView(scanned, "project:"+p.info.ID)
			if err != nil {
				return err
			}
			out = api.BoardSnapshot{ObservedAt: observedAt, View: view, Claims: map[string]*api.ClaimView{}, Cursor: cursor}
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
			}
			if query.Tasks == nil {
				storedClaims, err := rd.ListClaims()
				if err != nil {
					return err
				}
				for _, sc := range storedClaims {
					if _, ok := scanned.Entries[sc.TaskID]; !ok {
						continue
					}
					claim, err := claimRecordFromStored(sc)
					if err != nil {
						return err
					}
					out.Claims[sc.TaskID] = claim.view(observedAt)
				}
				return nil
			}
			for id := range scanned.Entries {
				claim, found, err := p.readClaimTx(rd, id)
				if err != nil {
					return err
				}
				if found {
					out.Claims[id] = claim.view(observedAt)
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
