package testkit

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

type skipSpyTB struct {
	testing.TB
	skipped bool
	reason  string
}

func (s *skipSpyTB) Helper() {}

func (s *skipSpyTB) Skip(args ...any) {
	s.skipped = true
	s.reason = fmt.Sprint(args...)
	runtime.Goexit()
}

func TestSkipOnOS(t *testing.T) {
	cases := []struct {
		name       string
		goos       string
		reason     []string
		wantSkip   bool
		wantReason string
	}{
		{name: "windows_custom_reason", goos: "windows", reason: []string{"posix only"}, wantSkip: true, wantReason: "posix only"},
		{name: "windows_default_reason", goos: "windows", wantSkip: true, wantReason: "POSIX-only test"},
		{name: "windows_empty_reason", goos: "windows", reason: []string{""}, wantSkip: true, wantReason: "POSIX-only test"},
		{name: "linux_continues", goos: "linux", reason: []string{"posix only"}, wantSkip: false},
		{name: "darwin_continues", goos: "darwin", wantSkip: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spy := &skipSpyTB{TB: t}
			continued := false
			done := make(chan struct{})
			go func() {
				defer close(done)
				skipOnOS(spy, tc.goos, tc.reason...)
				continued = true
			}()
			<-done
			testassert.Eq(t, spy.skipped, tc.wantSkip)
			testassert.Eq(t, continued, !tc.wantSkip)
			if tc.wantSkip {
				testassert.Eq(t, spy.reason, tc.wantReason)
			}
		})
	}
}
