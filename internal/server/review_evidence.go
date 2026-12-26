package server

import (
	"net/http"

	"github.com/dualface/kander/v2/internal/board"
)

func (s *Server) reviewEvidenceRoutes(mux *routeTable) {
	s.projectRoute(mux, "POST /api/v1/projects/{project}/reviews/members", func(p *project, r *http.Request) outcome {
		var ids []string
		if err := decode(r, &ids); err != nil {
			return outcome{err: err}
		}
		var remaining []string
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			remaining, e = rd.ReviewRemainingMembers(ids)
			return e
		})
		return result(http.StatusOK, remaining, err)
	})
	const base = "/api/v1/projects/{project}/reviews/evidence/{run}"
	s.projectRoute(mux, "GET "+base+"/{kind}/{name}", func(p *project, r *http.Request) outcome {
		id, name := r.PathValue("run"), r.PathValue("name")
		var data []byte
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			switch r.PathValue("kind") {
			case "original":
				data, e = rd.ReadReviewOriginalFull(id, name)
			case "input":
				data, e = rd.ReadReviewInputFull(id, name)
			default:
				return apiError("invalid_request", "unsupported review evidence kind")
			}
			return e
		})
		return result(http.StatusOK, data, err)
	})
	s.projectRoute(mux, "GET "+base+"/incremental", func(p *project, r *http.Request) outcome {
		var data []byte
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			var e error
			data, e = rd.ReviewIncrementalContext(r.PathValue("run"))
			return e
		})
		return result(http.StatusOK, data, err)
	})
	s.projectRoute(mux, "GET "+base+"/status", func(p *project, r *http.Request) outcome {
		id := r.PathValue("run")
		var pending bool
		err := p.readTx(r.Context(), func(rd *board.ReadTx) error {
			if err := rd.ReviewPublicationComplete(id); err != nil {
				return err
			}
			var e error
			pending, e = rd.ReviewNeedsInterpretation(id)
			return e
		})
		return result(http.StatusOK, map[string]bool{"needs_interpretation": pending}, err)
	})
}
