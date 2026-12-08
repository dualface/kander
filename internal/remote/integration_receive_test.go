package remote_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
)

// Git runs pre-receive inside the bare repository, after it has received the
// proposed update and before it locks the ref. Poll only for explicit signals.
const holdDeliveryPush = `#!/bin/sh
set -eu
while read -r old new ref; do
    test "$ref" = refs/heads/v2 || continue
    gate=$KANDER_TEST_WRITER
    mkdir "$gate"
    echo "$old $new $ref" > "$gate/input.tmp"
    mv "$gate/input.tmp" "$gate/input"
    while ! test -f "$gate/release"; do
        test ! -f abort-pushes || exit 1
        sleep 0.05
    done
done
`

type receiveGate struct {
	f       *integrationFixture
	ctx     context.Context
	workers sync.WaitGroup
}

func newReceiveGate(t *testing.T, f *integrationFixture) *receiveGate {
	t.Helper()
	t.Setenv("KANDER_TEST_PACKET_DIR", filepath.ToSlash(f.bare))
	hooks := filepath.Join(f.bare, "hooks")
	deliveryGit(t, f.bare, "config", "core.hooksPath", filepath.ToSlash(hooks))
	if err := os.WriteFile(filepath.Join(hooks, "pre-receive"), []byte(holdDeliveryPush), 0o700); err != nil {
		t.Fatal(err)
	}
	for writer, clone := range map[string]string{"old": f.first, "new": f.second} {
		receive := "KANDER_TEST_WRITER=" + writer + " GIT_TRACE_PACKET=\"$KANDER_TEST_PACKET_DIR/" + writer + ".packets\" git-receive-pack"
		deliveryGit(t, clone, "config", "remote.origin.receivepack", receive)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	gate := &receiveGate{f: f, ctx: ctx}
	t.Cleanup(func() {
		if err := os.WriteFile(filepath.Join(f.bare, "abort-pushes"), nil, 0o600); err != nil {
			t.Error(err)
		}
		cancel()
		gate.workers.Wait()
	})
	return gate
}

type deliveryReply struct {
	record api.Integration
	err    error
}

func (g *receiveGate) start(session *remote.Session, clone string, opts remote.IntegrationOptions) <-chan deliveryReply {
	reply := make(chan deliveryReply, 1)
	g.workers.Go(func() {
		record, err := session.Integrate(g.ctx, clone, opts)
		reply <- deliveryReply{record, err}
	})
	return reply
}

func (g *receiveGate) arrived(t *testing.T, writer string, reply <-chan deliveryReply, ref string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		input, err := os.ReadFile(filepath.Join(g.f.bare, writer, "input"))
		if err == nil {
			if strings.TrimSpace(string(input)) != g.f.base+" "+g.f.commit+" "+ref {
				t.Fatalf("%s received %q", writer, input)
			}
			return
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case result := <-reply:
			t.Fatalf("%s returned before remote received the push: %v", writer, result.err)
		case <-g.ctx.Done():
			t.Fatal(g.ctx.Err())
		case <-ticker.C:
		}
	}
}

func (g *receiveGate) release(t *testing.T, writer string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(g.f.bare, writer, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (g *receiveGate) result(t *testing.T, reply <-chan deliveryReply) deliveryReply {
	t.Helper()
	select {
	case result := <-reply:
		return result
	case <-g.ctx.Done():
		t.Fatal(g.ctx.Err())
		return deliveryReply{}
	}
}

// Inspect the receiving Git process's report-status packets. Each target
// command must have exactly one reply; evidence-ref packets are unrelated.
func (g *receiveGate) checkStatus(t *testing.T, writer, ref, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(g.f.bare, writer+".packets"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for line := range strings.SplitSeq(string(data), "\n") {
		_, payload, found := strings.Cut(line, "receive-pack> ")
		fields := strings.Fields(payload)
		if found && len(fields) >= 2 && fields[1] == ref && (fields[0] == "ok" || fields[0] == "ng") {
			got = append(got, fields[0])
		}
	}
	if strings.Join(got, " ") != want {
		t.Fatalf("%s Git status for %s: got %q, want %q", writer, ref, got, want)
	}
}
