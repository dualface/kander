package worker

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
)

// heartbeatFailures belongs to one server's heartbeat goroutine.
type heartbeatFailures struct {
	class          string
	since, lastLog time.Time
	attempts       int
}

func (h *hostAgent) now() time.Time {
	if h.o.Now != nil {
		return h.o.Now()
	}
	return time.Now()
}
func heartbeatClass(err error, sent bool) string {
	if client.IsUnreachable(err) {
		return "unreachable"
	}
	var response *api.Error
	if errors.As(err, &response) {
		return "code:" + response.Code
	}
	if sent {
		return "code:" + api.CodeInternal
	}
	return "local"
}
func (f *heartbeatFailures) record(log *slog.Logger, now time.Time, err error, backoff, summary time.Duration, sent ...bool) {
	if err == nil {
		if f.class != "" {
			log.Info("host heartbeat restored", "failed_for", now.Sub(f.since), "attempts", f.attempts)
		}
		*f = heartbeatFailures{}
		return
	}
	class := heartbeatClass(err, len(sent) > 0 && sent[0])
	first := f.class == ""
	changed := class != f.class
	if first {
		f.since = now
	}
	f.attempts++
	f.class = class
	if !changed && now.Sub(f.lastLog) < cmp.Or(summary, outageSummary) {
		return
	}
	message := "host heartbeat failed"
	if !changed {
		message = "host heartbeat still failing"
	}
	fields := []any{"error", err, "retry_in", backoff, "class", class, "since", f.since, "attempts", f.attempts}
	level := slog.LevelWarn
	if api.IsCode(err, api.CodeHostNameConflict) {
		level = slog.LevelError
		fields = append(fields, "hint", "set host.name in config.json")
	}
	log.Log(context.Background(), level, message, fields...)
	f.lastLog = now
}
