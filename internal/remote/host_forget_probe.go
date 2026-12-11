package remote

import (
	"context"
	"errors"
	"net"
	"net/http/httptrace"
	"net/url"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
)

const forgetProbeClientID = "c-forget-probe"

// ForgetProbe distinguishes an HTTP answer, an established connection and a failed dial.
// Refused also includes uncertain failures, which never authorize removal.
type ForgetProbe struct {
	Result string `json:"result"`
	Error  string `json:"error,omitempty"`
}

type forgetTrace struct {
	connected, answered, resolved, started bool
	dialErrors                             []error
	dnsError                               error
}

// classifyForgetProbe is deliberately narrower than client.IsUnreachable. Only a failed
// connection, with every dial failure accounted for, permits forgetting credentials.
func classifyForgetProbe(t forgetTrace, err error) string {
	dnsState := clientlocalguards.ProbeDnsStateNone
	var dns *net.DNSError
	if errors.As(t.dnsError, &dns) || errors.As(err, &dns) {
		if dns.IsNotFound {
			dnsState = clientlocalguards.ProbeDnsStateNotFound
		} else {
			dnsState = clientlocalguards.ProbeDnsStateOther
		}
	}
	allDialConfirmed := false
	if !t.answered && !t.connected && err != nil && dnsState == clientlocalguards.ProbeDnsStateNone && t.started {
		allDialConfirmed = forgetDialFailure(err, t.resolved)
		for _, e := range t.dialErrors {
			if !allDialConfirmed || !forgetDialFailure(e, t.resolved) {
				allDialConfirmed = false
				break
			}
		}
	}
	return forgetProbeString(evalForgetProbeClassify(false, t.answered, t.connected, err == nil, dnsState, t.started, allDialConfirmed))
}

func forgetProbeString(v clientlocalguards.ForgetProbeVerdict) string {
	switch v {
	case clientlocalguards.ForgetProbeVerdictReachable:
		return "reachable"
	case clientlocalguards.ForgetProbeVerdictConnected:
		return "connected"
	case clientlocalguards.ForgetProbeVerdictNotConnected:
		return "not_connected"
	default:
		return "refused"
	}
}

func forgetDialFailure(err error, resolved bool) bool {
	var timeout net.Error
	isTimeout := errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout()
	return evalForgetDialFailure(isForgetDialRefusal(err), resolved, isTimeout)
}

func probeForgetServer(ctx context.Context, raw string, timeout time.Duration) ForgetProbe {
	target, err := url.Parse(raw)
	if err != nil {
		return ForgetProbe{Result: "refused", Error: err.Error()}
	}
	// A configured proxy can hide the target's actual connectivity. Refuse even if that proxy
	// cannot be reached. Custom transports without trace evidence fail closed below as well.
	target.User = nil
	c, err := client.New(target.String(), forgetProbeClientID)
	if err != nil {
		return ForgetProbe{Result: "refused", Error: err.Error()}
	}
	proxy, err := c.ProxyConfigured()
	if err != nil {
		return ForgetProbe{Result: "refused", Error: err.Error()}
	}
	if proxy {
		verdict := evalForgetProbeClassify(true, false, false, false, clientlocalguards.ProbeDnsStateNone, false, false)
		return ForgetProbe{Result: forgetProbeString(verdict), Error: config.Text("host.forget_proxy")}
	}
	c.Retries = 0
	state := forgetTrace{resolved: net.ParseIP(target.Hostname()) != nil}
	var mu sync.Mutex
	trace := &httptrace.ClientTrace{
		DNSDone: func(info httptrace.DNSDoneInfo) {
			mu.Lock()
			defer mu.Unlock()
			state.dnsError = info.Err
			state.resolved = info.Err == nil
		},
		ConnectStart: func(_, _ string) { mu.Lock(); defer mu.Unlock(); state.started = true },
		ConnectDone: func(_, _ string, err error) {
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				state.connected = true
			} else {
				state.dialErrors = append(state.dialErrors, err)
			}
		},
		GotConn:              func(httptrace.GotConnInfo) { mu.Lock(); defer mu.Unlock(); state.connected = true },
		GotFirstResponseByte: func() { mu.Lock(); defer mu.Unlock(); state.answered = true },
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_, err = c.Version(httptrace.WithClientTrace(ctx, trace))
	mu.Lock()
	defer mu.Unlock()
	var response *api.Error
	if err == nil || errors.As(err, &response) && response.Status > 0 {
		state.answered = true
	}
	result := ForgetProbe{Result: classifyForgetProbe(state, err)}
	if err != nil {
		result.Error = err.Error()
	}
	return result
}
