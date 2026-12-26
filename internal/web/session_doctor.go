package web

import (
	"context"

	"github.com/dualface/kander/v2/internal/menu"
)

func (b *sessionBackend) StreamDoctor(ctx context.Context, show func(level, section, text string)) doctorOutcome {
	outcome := menu.StreamDoctorReadOnly(ctx, func(line menu.ReportLine) { show(line.Level, line.Section, line.Text) })
	return doctorOutcome{Healthy: outcome.Healthy, Canceled: outcome.Canceled}
}
