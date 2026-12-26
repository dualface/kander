package worker

import (
	"context"

	"github.com/dualface/kander/v2/internal/servicectl"
)

// startLogCap and stopLogCap belong to Serve and handover. Their lifetime is
// strictly inside worker.lock, including when a failed handover retakes it.
func (w *loop) startLogCap(ctx context.Context) {
	if w.o.LogWriter == nil || w.logCap != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	r := &renewals{cancel: cancel, done: make(chan struct{})}
	w.logCap = r
	go func() {
		defer close(r.done)
		servicectl.LogCapper{DataDir: w.o.Home, Name: "worker.log", Label: "worker", Log: w.o.LogWriter, Logger: w.o.Logger, Limit: w.o.LogLimit, Interval: w.o.LogInterval}.Run(ctx)
	}()
}
func (w *loop) stopLogCap() {
	r := w.logCap
	if r == nil {
		return
	}
	r.cancel()
	<-r.done
	w.logCap = nil
}
