package launch

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"time"

	"github.com/dualface/kander/internal/fs"
	"github.com/dualface/kander/internal/process"
)

const (
	codexLegacyRecords = 64
	codexMaxBytes      = 8 << 20
	codexMaxRecords    = 512
)

type rolloutSession struct {
	id      string
	stale   bool
	bound   bool
	limited bool
}

func readOpenSession(ctx context.Context, root string, observed process.OpenFile, prefixes []string, cwd string) (string, error) {
	session, err := readRolloutSession(ctx, root, observed, prefixes, cwd, time.Time{})
	if err != nil || !session.bound {
		return "", err
	}
	return session.id, nil
}

func readRolloutSession(ctx context.Context, root string, observed process.OpenFile, prefixes []string, cwd string, floor time.Time) (rolloutSession, error) {
	file, err := fs.OpenRegularFileIfExists(root, observed.Path)
	if err != nil || file == nil {
		return rolloutSession{}, repairError("launch.session_repair_binding_missing")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || observed.Info == nil || !os.SameFile(info, observed.Info) {
		return rolloutSession{}, repairError("launch.session_repair_changed")
	}
	return scanRollout(ctx, file, prefixes, cwd, floor)
}

type rolloutRecord struct {
	Type      string
	Timestamp string
	Payload   struct {
		ID        string
		CWD       string
		Timestamp string
		Type      string
		Role      string
		Message   json.RawMessage
		Content   json.RawMessage
	}
}

func (r *rolloutRecord) matchesPrompt(ctx context.Context, prefixes []string, legacy bool) bool {
	if r.Type == "event_msg" && r.Payload.Type == "user_message" {
		var msg string
		return json.Unmarshal(r.Payload.Message, &msg) == nil && startsWithAny(msg, prefixes)
	}
	if r.Type != "response_item" || r.Payload.Role != "user" {
		return false
	}
	content := json.NewDecoder(bytes.NewReader(r.Payload.Content))
	if token, err := content.Token(); err != nil || token != json.Delim('[') {
		return false
	}
	for content.More() && ctx.Err() == nil {
		var item struct{ Type, Text string }
		if err := content.Decode(&item); err != nil {
			return false
		}
		if (legacy || item.Type == "input_text" || item.Type == "text") && startsWithAny(item.Text, prefixes) {
			return true
		}
	}
	return false
}

type rolloutStream struct {
	input     *io.LimitedReader
	decoder   *json.Decoder
	count     int
	responded bool
	limited   bool
}

func newRolloutStream(file io.Reader) *rolloutStream {
	input := &io.LimitedReader{R: file, N: codexMaxBytes}
	return &rolloutStream{input: input, decoder: json.NewDecoder(input)}
}

func (s *rolloutStream) next(ctx context.Context, record *rolloutRecord) bool {
	if ctx.Err() != nil || s.responded && s.count >= codexLegacyRecords {
		return false
	}
	if s.count == codexMaxRecords {
		s.limited = true
		return false
	}
	if err := s.decoder.Decode(record); err != nil {
		s.limited = s.input.N == 0 && (err == io.EOF || err == io.ErrUnexpectedEOF)
		return false
	}
	s.count++
	if record.Type == "response_item" && record.Payload.Role == "assistant" {
		s.responded = true
	}
	return ctx.Err() == nil
}

func scanRollout(ctx context.Context, file io.Reader, prefixes []string, cwd string, floor time.Time) (rolloutSession, error) {
	stream := newRolloutStream(file)
	var session rolloutSession
	for {
		var record rolloutRecord
		if !stream.next(ctx, &record) {
			session.limited = stream.limited
			return session, ctx.Err()
		}
		if stream.count == 1 {
			if record.Type != "session_meta" || !sessionReferenceRe.MatchString(record.Payload.ID) {
				return rolloutSession{}, nil
			}
			session.id = record.Payload.ID
			if !floor.IsZero() {
				created := rolloutCreatedAt(record.Payload.Timestamp, record.Timestamp)
				if created.IsZero() || created.Before(floor) {
					session.stale = true
					return session, nil
				}
			}
			if !matchesSessionDirectory(record.Payload.CWD, cwd) {
				return rolloutSession{}, &sessionDirectoryMismatch{repairError("launch.session_repair_directory_mismatch")}
			}
			continue
		}
		if record.matchesPrompt(ctx, prefixes, false) {
			session.bound = true
			return session, ctx.Err()
		}
	}
}
