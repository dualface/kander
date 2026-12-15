package server

import (
	"context"
	"time"
)

func (p *project) lockBoard() error {
	return p.lockBoardOnWait(nil)
}

func (p *project) lockBoardOnWait(onWait func()) error {
	if p.server.closing.Load() {
		return closingError()
	}
	if !p.mu.TryLock() {
		if onWait != nil {
			onWait()
		}
		p.mu.Lock()
	}
	if p.server.closing.Load() {
		p.mu.Unlock()
		return closingError()
	}
	return nil
}

func (p *project) unlockBoard() {
	if p.outboxPending && p.store != nil {
		p.drainOutbox()
	}
	p.mu.Unlock()
}

func (p *project) tryIndexRebuild(_ context.Context) (time.Duration, bool) {
	return 0, true
}
