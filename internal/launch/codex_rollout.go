package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

const (
	codexLegacyRecords = 64
	codexMaxBytes      = 8 << 20
	codexMaxRecords    = 512
)

type rolloutSession struct {
	id       string
	stale    bool
	bound    bool
	limited  bool
	complete bool
}

func readRolloutSession(ctx context.Context, root string, observed process.OpenFile, prefixes []string, cwd string, floor time.Time, firstUserOnly bool) (rolloutSession, error) {
	file, err := fs.OpenRegularFileIfExists(root, observed.Path)
	if err != nil || file == nil {
		return rolloutSession{}, launchError("launch.session_repair_binding_missing")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || observed.Info == nil || !os.SameFile(info, observed.Info) {
		return rolloutSession{}, launchError("launch.session_repair_changed")
	}
	return scanRollout(ctx, file, prefixes, cwd, floor, firstUserOnly)
}

type rolloutRecord struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Payload   struct {
		ID        string          `json:"id"`
		CWD       string          `json:"cwd"`
		Timestamp string          `json:"timestamp"`
		Type      string          `json:"type"`
		Role      string          `json:"role"`
		Message   json.RawMessage `json:"message"`
		Content   json.RawMessage `json:"content"`
	} `json:"payload"`
}

func (r *rolloutRecord) matchUserPrompt(ctx context.Context, prefixes []string, firstUserOnly bool) (bound, stop bool) {
	if r.Type == "event_msg" && r.Payload.Type == "user_message" {
		var msg string
		if len(r.Payload.Message) > 0 && json.Unmarshal(r.Payload.Message, &msg) != nil {
			return false, firstUserOnly
		}
		if startsWithAny(msg, prefixes) {
			return true, true
		}
		return false, firstUserOnly
	}
	if r.Type != "response_item" || r.Payload.Role != "user" {
		return false, false
	}
	content := json.NewDecoder(bytes.NewReader(r.Payload.Content))
	if token, err := content.Token(); err != nil || token != json.Delim('[') {
		return false, firstUserOnly
	}
	hasItems := false
	contextOnly := true
	for content.More() && ctx.Err() == nil {
		hasItems = true
		var item struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := content.Decode(&item); err != nil {
			return false, false
		}
		if item.Type == "input_text" || item.Type == "text" {
			if firstUserOnly && isCodexStartupContext(item.Text) {
				continue
			}
			if startsWithAny(item.Text, prefixes) {
				return true, true
			}
			if firstUserOnly {
				return false, true
			}
		} else {
			contextOnly = false
		}
	}
	if ctx.Err() != nil {
		return false, false
	}
	if firstUserOnly && (!hasItems || !contextOnly) {
		return false, true
	}
	return false, false
}

type rolloutStream struct {
	input     *io.LimitedReader
	decoder   *json.Decoder
	count     int
	responded bool
	limited   bool
	eof       bool
}

func newRolloutStream(file io.Reader) *rolloutStream {
	input := &io.LimitedReader{R: file, N: codexMaxBytes}
	return &rolloutStream{input: input, decoder: json.NewDecoder(input)}
}

func (s *rolloutStream) next(ctx context.Context, record *rolloutRecord) bool {
	if ctx.Err() != nil {
		return false
	}
	if s.responded && s.count >= codexLegacyRecords {
		s.eof = true
		return false
	}
	if s.count == codexMaxRecords {
		s.limited = true
		return false
	}
	if err := s.decoder.Decode(record); err != nil {
		if s.input.N == 0 && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)) {
			s.limited = true
		} else if errors.Is(err, io.EOF) {
			s.eof = true
		}
		return false
	}
	s.count++
	if record.Type == "response_item" && record.Payload.Role == "assistant" {
		s.responded = true
	}
	return ctx.Err() == nil
}

func (s *rolloutStream) hasIncompleteTail(ctx context.Context) (bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if s.count == codexMaxRecords {
			return false, nil
		}
		var discard json.RawMessage
		err := s.decoder.Decode(&discard)
		if err == nil {
			s.count++
			continue
		}
		if errors.Is(err, io.EOF) || s.input.N == 0 {
			return false, nil
		}
		return true, nil
	}
}

func scanRollout(ctx context.Context, file io.Reader, prefixes []string, cwd string, floor time.Time, firstUserOnly bool) (rolloutSession, error) {
	stream := newRolloutStream(file)
	var session rolloutSession
	for {
		var record rolloutRecord
		if !stream.next(ctx, &record) {
			session.limited = stream.limited
			session.complete = stream.eof || stream.responded
			return session, ctx.Err()
		}
		if stream.count == 1 {
			if record.Type != "session_meta" || !config.ValidSessionReference(record.Payload.ID) {
				return rolloutSession{}, nil
			}
			session.id = record.Payload.ID
			created := rolloutCreatedAt(record.Payload.Timestamp, record.Timestamp)
			if created.IsZero() || created.Before(floor) {
				session.stale = true
				return session, nil
			}
			if !matchesSessionDirectory(record.Payload.CWD, cwd) {
				return rolloutSession{}, &sessionDirectoryMismatch{launchError("launch.session_repair_directory_mismatch")}
			}
			continue
		}
		if stream.responded {
			session.complete = true
			return session, nil
		}
		bound, stop := record.matchUserPrompt(ctx, prefixes, firstUserOnly)
		if err := ctx.Err(); err != nil {
			return rolloutSession{}, err
		}
		if bound {
			incomplete, err := stream.hasIncompleteTail(ctx)
			if err != nil {
				return rolloutSession{}, err
			}
			if incomplete {
				return rolloutSession{}, nil
			}
			session.bound = true
			return session, nil
		}
		if stop {
			session.complete = true
			return session, nil
		}
	}
}

func isCodexStartupContext(text string) bool {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "<environment_context>") && strings.HasSuffix(text, "</environment_context>") {
		return true
	}
	rest, ok := strings.CutPrefix(text, "# AGENTS.md instructions")
	return ok && (strings.HasPrefix(rest, " for ") || strings.HasPrefix(rest, "\n\n")) &&
		strings.Contains(rest, "\n<INSTRUCTIONS>\n") && strings.HasSuffix(rest, "</INSTRUCTIONS>")
}

func rolloutCreatedAt(payload, record string) time.Time {
	for _, value := range []string{payload, record} {
		if value == "" {
			continue
		}
		created, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return time.Time{}
		}
		return created
	}
	return time.Time{}
}
