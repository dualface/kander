package tui

import (
	"bytes"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	backgroundProbePeriod     = 1 * time.Second
	backgroundProbeTimeout    = 250 * time.Millisecond
	backgroundProbeHold       = 50 * time.Millisecond
	backgroundProbeStripGrace = 10 * time.Second
	backgroundOSCQuery        = "\x1b]11;?\x1b\\"
	backgroundOSCPrefix       = "\x1b]11;"
	backgroundMaxPayload      = 64
)

var autoBackground atomic.Int64

func init() {
	autoBackground.Store(-1)
}

func resetAutoBackground() {
	autoBackground.Store(-1)
}

func runtimeBackground() (dark, ok bool) {
	v := autoBackground.Load()
	if v < 0 {
		return false, false
	}
	return v&1 == 1, true
}

type backgroundProbe struct {
	period     time.Duration
	timeout    time.Duration
	holdFor    time.Duration
	stripGrace time.Duration
	supported  bool
	out        *probeOutput

	enabled     atomic.Bool
	suspend     atomic.Bool
	issued      atomic.Int64
	deadline    atomic.Int64
	lastIssue   atomic.Int64
	pendingGen  atomic.Int64
	pendingDark atomic.Bool
	pendingOk   atomic.Bool

	appliedGen int64
}

func newBackgroundProbe(period, timeout, holdFor, stripGrace time.Duration, supported bool) *backgroundProbe {
	return &backgroundProbe{
		period:     period,
		timeout:    timeout,
		holdFor:    holdFor,
		stripGrace: stripGrace,
		supported:  supported,
	}
}

func probeSupported() bool {
	return waitReadableWorks && isTTY(os.Stdin) && isTTY(os.Stdout)
}

func (bp *backgroundProbe) inFlight() bool {
	return bp != nil && bp.deadline.Load() != 0
}

func (bp *backgroundProbe) inFlightAt(now time.Time) bool {
	if bp == nil {
		return false
	}
	deadline := bp.deadline.Load()
	return deadline != 0 && now.UnixNano() < deadline
}

func (bp *backgroundProbe) expecting(now time.Time) bool {
	last := bp.lastIssue.Load()
	if last == 0 {
		return false
	}
	if bp.deadline.Load() != 0 {
		return true
	}
	return now.UnixNano()-last < int64(bp.stripGrace)
}

func (bp *backgroundProbe) capture(dark, ok bool) {
	if bp.deadline.Load() == 0 {
		return
	}
	bp.pendingDark.Store(dark)
	bp.pendingOk.Store(ok)
	bp.pendingGen.Store(bp.issued.Load())
	bp.deadline.Store(0)
}

func (bp *backgroundProbe) tick(now time.Time) {
	if gen := bp.pendingGen.Swap(0); gen > bp.appliedGen {
		bp.appliedGen = gen
		if bp.pendingOk.Load() {
			dark := int64(0)
			if bp.pendingDark.Load() {
				dark = 1
			}
			cur := autoBackground.Load()

			if cur < 0 || gen > cur>>1 {
				autoBackground.Store(gen<<1 | dark)
			}
		}
	}
	if !bp.enabled.Load() || bp.out == nil {
		return
	}
	if deadline := bp.deadline.Load(); deadline != 0 {
		if now.UnixNano() < deadline {
			return
		}
		bp.deadline.Store(0)
	}
	if bp.suspend.Load() {
		return
	}
	if now.UnixNano()-bp.lastIssue.Load() < int64(bp.period) {
		return
	}
	bp.issued.Add(1)
	bp.lastIssue.Store(now.UnixNano())
	bp.deadline.Store(now.Add(bp.timeout).UnixNano())
	bp.out.sendQuery()
}

func (a *App) probeTick() {
	bp := a.probe
	if bp == nil || !bp.supported {
		return
	}

	_, named := themeDefByName(a.Theme)
	bp.enabled.Store(!named)
	bp.tick(a.Now())
	resolved := a.themeName()
	if resolved != a.resolvedTheme {
		a.resolvedTheme = resolved
	}
}

type probeOutput struct {
	file *os.File
	mu   sync.Mutex
}

func newProbeOutput(file *os.File) *probeOutput {
	return &probeOutput{file: file}
}

func (w *probeOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.file.Write(p)
}

func (w *probeOutput) Read(p []byte) (int, error) { return w.file.Read(p) }

func (w *probeOutput) Close() error { return nil }

func (w *probeOutput) Fd() uintptr { return w.file.Fd() }

func (w *probeOutput) sendQuery() {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, _ = w.file.WriteString(backgroundOSCQuery)
}

type probeInput struct {
	file  *os.File
	probe *backgroundProbe
	buf   [256]byte

	hold   []byte
	holdAt time.Time

	inPaste bool
	plain   []byte
	err     error
}

func newProbeInput(file *os.File, probe *backgroundProbe) *probeInput {
	return &probeInput{file: file, probe: probe}
}

func (r *probeInput) Fd() uintptr { return r.file.Fd() }

func (r *probeInput) Write(p []byte) (int, error) { return r.file.Write(p) }

func (r *probeInput) Name() string { return r.file.Name() }

func (r *probeInput) Close() error { return nil }

func (r *probeInput) Read(p []byte) (int, error) {
	for {
		if len(r.plain) > 0 {
			n := copy(p, r.plain)
			r.plain = r.plain[n:]
			return n, nil
		}
		if r.err != nil {
			return 0, r.err
		}
		if len(r.hold) > 0 {
			wait := r.probe.holdFor - time.Since(r.holdAt)
			if !r.probe.expecting(time.Now()) || wait <= 0 || !waitReadable(r.file.Fd(), wait) {
				r.plain = append(r.plain, r.hold...)
				r.hold = r.hold[:0]
				continue
			}
		}
		n, err := r.file.Read(r.buf[:])
		if err != nil {
			r.err = err
			r.plain = append(r.plain, r.hold...)
			r.hold = r.hold[:0]
			continue
		}
		if n == 0 {
			continue
		}
		chunk := r.buf[:n]
		if !r.probe.expecting(time.Now()) && len(r.hold) == 0 {
			r.plain = append(r.plain, chunk...)
			continue
		}
		r.scan(chunk)
	}
}

func (r *probeInput) scan(chunk []byte) {
	buf := make([]byte, 0, len(r.hold)+len(chunk))
	buf = append(buf, r.hold...)
	buf = append(buf, chunk...)
	r.hold = r.hold[:0]
	for i := 0; i < len(buf); {
		if r.inPaste {
			if bytes.HasPrefix(buf[i:], []byte("\x1b[201~")) {
				r.inPaste = false
				r.plain = append(r.plain, buf[i:i+len("\x1b[201~")]...)
				i += len("\x1b[201~")
				continue
			}
			if buf[i] == 0x1b && bytes.HasPrefix([]byte("\x1b[201~"), buf[i:]) {

				r.hold = append(r.hold, buf[i:]...)
				r.holdAt = time.Now()
				return
			}
			r.plain = append(r.plain, buf[i])
			i++
			continue
		}
		if buf[i] != 0x1b {
			next := bytes.IndexByte(buf[i:], 0x1b)
			if next < 0 {
				next = len(buf) - i
			}
			r.plain = append(r.plain, buf[i:i+next]...)
			i += next
			continue
		}
		if bytes.HasPrefix(buf[i:], []byte("\x1b[200~")) {
			r.inPaste = true
			r.plain = append(r.plain, buf[i:i+len("\x1b[200~")]...)
			i += len("\x1b[200~")
			continue
		}
		if bytes.HasPrefix([]byte("\x1b[200~"), buf[i:]) {

			r.hold = append(r.hold, buf[i:]...)
			r.holdAt = time.Now()
			return
		}
		consumed, dark, status := scanBackgroundResponse(buf[i:])
		switch status {
		case responseNeedMore:
			if !r.probe.expecting(time.Now()) {

				r.plain = append(r.plain, buf[i])
				i++
				continue
			}
			r.hold = append(r.hold, buf[i:]...)
			r.holdAt = time.Now()
			return
		case responseValid:
			r.probe.capture(dark, true)
			i += consumed
		case responseInvalid:
			r.probe.capture(false, false)
			i += consumed
		default:
			r.plain = append(r.plain, buf[i])
			i++
		}
	}
}

type responseStatus int

const (
	responseNone responseStatus = iota
	responseNeedMore
	responseValid
	responseInvalid
)

func scanBackgroundResponse(b []byte) (consumed int, dark bool, status responseStatus) {
	if len(b) < len(backgroundOSCPrefix) {
		if strings.HasPrefix(backgroundOSCPrefix, string(b)) {
			return 0, false, responseNeedMore
		}
		return 0, false, responseNone
	}
	if !strings.HasPrefix(string(b[:len(backgroundOSCPrefix)]), backgroundOSCPrefix) {
		return 0, false, responseNone
	}
	for i := len(backgroundOSCPrefix); i < len(b); i++ {
		c := b[i]
		switch {
		case c == 0x07:
			dark, ok := classifyBackground(b[len(backgroundOSCPrefix):i])
			if !ok {
				return i + 1, false, responseInvalid
			}
			return i + 1, dark, responseValid
		case c == 0x1b:
			if i+1 >= len(b) {
				return 0, false, responseNeedMore
			}
			if b[i+1] != '\\' {
				return i + 1, false, responseInvalid
			}
			dark, ok := classifyBackground(b[len(backgroundOSCPrefix):i])
			if !ok {
				return i + 2, false, responseInvalid
			}
			return i + 2, dark, responseValid
		case c >= 0x20 && c <= 0x7e:
			if i-len(backgroundOSCPrefix) >= backgroundMaxPayload {
				return i + 1, false, responseInvalid
			}
		default:
			return i + 1, false, responseInvalid
		}
	}
	return 0, false, responseNeedMore
}

func classifyBackground(payload []byte) (dark, ok bool) {
	s := string(payload)
	if !strings.HasPrefix(strings.ToLower(s), "rgb:") {
		return false, false
	}
	parts := strings.Split(s[4:], "/")
	if len(parts) != 3 {
		return false, false
	}
	var components [3]int
	for i, part := range parts {
		if len(part) < 1 || len(part) > 4 {
			return false, false
		}
		value := 0
		for _, c := range []byte(part) {
			value *= 16
			switch {
			case c >= '0' && c <= '9':
				value += int(c - '0')
			case c >= 'a' && c <= 'f':
				value += int(c-'a') + 10
			case c >= 'A' && c <= 'F':
				value += int(c-'A') + 10
			default:
				return false, false
			}
		}

		switch len(part) {
		case 1:
			components[i] = value * 17
		case 2:
			components[i] = value
		default:
			components[i] = value >> (4 * (len(part) - 2))
		}
	}
	hi, lo := components[0], components[0]
	for _, v := range components[1:] {
		if v > hi {
			hi = v
		}
		if v < lo {
			lo = v
		}
	}

	return hi+lo < 255, true
}
