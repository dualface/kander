package web

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dualface/kander/v2/api"
)

const overviewMaxConcurrency = 4

type OverviewCounts struct {
	Backlog int `json:"backlog"`
	Todo    int `json:"todo"`
	Working int `json:"working"`
	Review  int `json:"review"`
}

type OverviewProject struct {
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	IsLocalCWD bool            `json:"is_local_cwd"`
	Counts     *OverviewCounts `json:"counts,omitempty"`
	Inflight   []Card          `json:"inflight,omitzero"`
	Error      string          `json:"error,omitempty"`
}

type OverviewResponse struct {
	Cursor     string            `json:"cursor,omitempty"`
	ObservedAt string            `json:"observed_at"`
	Projects   []OverviewProject `json:"projects"`
}

type overviewEventStreamer struct {
	fn func(context.Context, api.EventStreamOptions) (api.EventPage, error)
}

func (o overviewEventStreamer) EventStream(ctx context.Context, options api.EventStreamOptions) (api.EventPage, error) {
	return o.fn(ctx, options)
}

func (s *server) handleOverview(w http.ResponseWriter, r *http.Request) {
	projects := s.listProjects(r.Context())
	results := make([]OverviewProject, len(projects))
	cursors := make([]string, len(projects))

	if len(projects) > 0 {
		var next atomic.Int64
		workers := min(overviewMaxConcurrency, len(projects))
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				for {
					if r.Context().Err() != nil {
						return
					}
					idx := int(next.Add(1) - 1)
					if idx >= len(projects) {
						return
					}
					results[idx], cursors[idx] = s.loadOverviewProject(r.Context(), projects[idx])
				}
			})
		}
		wg.Wait()
	}

	if r.Context().Err() != nil {
		writeError(w, r.Context().Err())
		return
	}

	slices.SortFunc(results, compareOverviewProjects)
	writeJSON(w, http.StatusOK, OverviewResponse{
		Cursor:     earliestOverviewCursor(cursors),
		ObservedAt: s.now().UTC().Format(time.RFC3339),
		Projects:   results,
	})
}

func (s *server) loadOverviewProject(ctx context.Context, opt ProjectOption) (OverviewProject, string) {
	out := OverviewProject{
		ID:         opt.ID,
		Name:       opt.Name,
		IsLocalCWD: opt.IsLocalCWD,
	}
	ref := cmp.Or(opt.ID, opt.Name)
	reader, isLocal, err := s.resolveReadProject(ctx, ref)
	if err != nil {
		_, code, msg := classify(err)
		out.Error = cmp.Or(msg, code, "error")
		return out, ""
	}
	boardResp, err := s.buildBoard(ctx, reader, isLocal, false, "")
	if err != nil {
		_, code, msg := classify(err)
		out.Error = cmp.Or(msg, code, "error")
		return out, ""
	}
	counts := &OverviewCounts{}
	var workingCards, reviewCards []Card
	for _, card := range boardResp.Tasks {
		switch card.State {
		case "backlog":
			counts.Backlog++
		case "todo":
			counts.Todo++
		case "working":
			counts.Working++
			workingCards = append(workingCards, card)
		case "review":
			counts.Review++
			reviewCards = append(reviewCards, card)
		}
	}
	inflight := make([]Card, 0, len(workingCards)+len(reviewCards))
	inflight = append(inflight, workingCards...)
	inflight = append(inflight, reviewCards...)
	out.Counts = counts
	out.Inflight = inflight
	return out, boardResp.Cursor
}

func compareOverviewProjects(a, b OverviewProject) int {
	if a.IsLocalCWD != b.IsLocalCWD {
		if a.IsLocalCWD {
			return -1
		}
		return 1
	}
	if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Name, b.Name); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

func earliestOverviewCursor(cursors []string) string {
	var first string
	var epoch string
	var minSeq uint64
	hasStructured := false
	allStructured := true
	for _, raw := range cursors {
		c := strings.TrimSpace(raw)
		if c == "" {
			continue
		}
		if first == "" {
			first = c
		}
		ep, seqText, ok := strings.Cut(c, ":")
		if !ok || ep == "" {
			allStructured = false
			continue
		}
		seq, err := strconv.ParseUint(seqText, 10, 64)
		if err != nil {
			allStructured = false
			continue
		}
		if !hasStructured {
			epoch = ep
			minSeq = seq
			hasStructured = true
			continue
		}
		if ep != epoch {
			return ""
		}
		if seq < minSeq {
			minSeq = seq
		}
	}
	if hasStructured && allStructured {
		return epoch + ":" + strconv.FormatUint(minSeq, 10)
	}
	return first
}

func (s *server) handleOverviewEvents(w http.ResponseWriter, r *http.Request) {
	if ob, ok := s.backend.(overviewEventsBackend); ok {
		s.serveEvents(w, r, overviewEventStreamer{fn: ob.OverviewEventStream})
		return
	}
	s.serveEvents(w, r, activeProjectReader{backend: s.backend})
}
