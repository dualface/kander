package testassert_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

const lineProbeEnv = "KANDER_TESTASSERT_LINE_PROBE"

type spyTB struct {
	testing.TB
	helpers int
	fatal   string
	errors  []string
}

func (s *spyTB) Helper() { s.helpers++ }

func (s *spyTB) Fatalf(format string, args ...any) {
	s.fatal = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func (s *spyTB) Errorf(format string, args ...any) {
	s.errors = append(s.errors, fmt.Sprintf(format, args...))
}

func runFatal(fn func(testing.TB)) *spyTB {
	spy := &spyTB{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(spy)
	}()
	<-done
	return spy
}

type sampleErr struct{ code int }

func (e *sampleErr) Error() string { return fmt.Sprintf("code %d", e.code) }

func TestPassCasesDoNotFail(t *testing.T) {
	spy := &spyTB{}
	sentinel := errors.New("boom")
	wrapped := fmt.Errorf("wrap: %w", sentinel)
	typedErr := fmt.Errorf("wrap: %w", &sampleErr{code: 42})

	testassert.NoErr(spy, nil)
	testassert.True(t, testassert.CheckNoErr(spy, nil))
	got := testassert.Must(spy, 7, nil)
	testassert.Eq(t, got, 7)

	testassert.Err(spy, sentinel)
	testassert.True(t, testassert.CheckErr(spy, sentinel))
	testassert.ErrIs(spy, wrapped, sentinel)
	testassert.True(t, testassert.CheckErrIs(spy, wrapped, sentinel))
	matched := testassert.ErrAs[*sampleErr](spy, typedErr)
	testassert.Eq(t, matched.code, 42)
	testassert.ErrContains(spy, wrapped, "boom")
	testassert.True(t, testassert.CheckErrContains(spy, wrapped, "boom"))

	testassert.True(spy, true)
	testassert.True(t, testassert.CheckTrue(spy, true))
	testassert.False(spy, false)
	testassert.True(t, testassert.CheckFalse(spy, false))

	testassert.Eq(spy, "abc", "abc")
	testassert.True(t, testassert.CheckEq(spy, 3, 3))
	testassert.NotEq(spy, 3, 4)
	testassert.True(t, testassert.CheckNotEq(spy, "a", "b"))
	testassert.DeepEq(spy, []int{1, 2}, []int{1, 2})
	testassert.True(t, testassert.CheckDeepEq(spy, map[string]int{"a": 1}, map[string]int{"a": 1}))

	testassert.Contains(spy, "hello world", "world")
	testassert.True(t, testassert.CheckContains(spy, "hello", "ell"))
	testassert.NotContains(spy, "hello world", "xyz")
	testassert.True(t, testassert.CheckNotContains(spy, "hello", "xyz"))

	testassert.Len(spy, []string{"a", "b"}, 2)
	testassert.True(t, testassert.CheckLen(spy, []int{1}, 1))
	testassert.MapLen(spy, map[string]int{"a": 1}, 1)

	var nilPtr *sampleErr
	testassert.Nil(spy, nil)
	testassert.Nil(spy, nilPtr)
	testassert.True(t, testassert.CheckNil(spy, nil))
	testassert.NotNil(spy, &sampleErr{code: 1})
	testassert.True(t, testassert.CheckNotNil(spy, &sampleErr{code: 1}))

	m := map[string]int{"k": 9}
	testassert.Eq(t, testassert.HasKey(spy, m, "k"), 9)
	testassert.True(t, testassert.CheckHasKey(spy, m, "k"))
	testassert.NoKey(spy, m, "missing")
	testassert.True(t, testassert.CheckNoKey(spy, m, "missing"))

	testassert.NoErr(spy, testassert.ErrOf(123, nil))
	testassert.ErrIs(spy, testassert.ErrOf(123, wrapped), sentinel)
	testassert.NoErr(spy, testassert.ErrOf3(123, "a", nil))
	testassert.ErrIs(spy, testassert.ErrOf3(123, "a", wrapped), sentinel)
	testassert.True(spy, testassert.OkOf("x", true))
	testassert.False(spy, testassert.OkOf("x", false))

	if spy.fatal != "" || len(spy.errors) != 0 {
		t.Fatalf("unexpected failures on pass cases: fatal=%q errors=%v", spy.fatal, spy.errors)
	}
	if spy.helpers == 0 {
		t.Fatal("expected Helper to be called on pass cases")
	}
}

func TestFatalAssertionsMessages(t *testing.T) {
	sentinel := errors.New("boom")
	other := errors.New("other")

	cases := []struct {
		name string
		run  func(testing.TB)
		want []string
	}{
		{
			name: "NoErr",
			run:  func(tb testing.TB) { testassert.NoErr(tb, sentinel, "save %s", "spec") },
			want: []string{"save spec", "unexpected error: boom"},
		},
		{
			name: "Must",
			run:  func(tb testing.TB) { _ = testassert.Must(tb, 0, sentinel, "open") },
			want: []string{"open", "unexpected error: boom"},
		},
		{
			name: "Err",
			run:  func(tb testing.TB) { testassert.Err(tb, nil, "parse") },
			want: []string{"parse", "expected an error, got nil"},
		},
		{
			name: "ErrIs",
			run:  func(tb testing.TB) { testassert.ErrIs(tb, other, sentinel) },
			want: []string{"got error other", "want errors.Is(_, boom)"},
		},
		{
			name: "ErrAs",
			run:  func(tb testing.TB) { _ = testassert.ErrAs[*sampleErr](tb, sentinel) },
			want: []string{"got error boom", "assignable to *testassert_test.sampleErr"},
		},
		{
			name: "ErrContainsNil",
			run:  func(tb testing.TB) { testassert.ErrContains(tb, nil, "missing") },
			want: []string{`expected error containing "missing", got nil`},
		},
		{
			name: "ErrContainsMismatch",
			run:  func(tb testing.TB) { testassert.ErrContains(tb, sentinel, "missing") },
			want: []string{`got error "boom"`, `want substring "missing"`},
		},
		{
			name: "True",
			run:  func(tb testing.TB) { testassert.True(tb, false, "ready") },
			want: []string{"ready", "expected condition to be true"},
		},
		{
			name: "False",
			run:  func(tb testing.TB) { testassert.False(tb, true, "dirty") },
			want: []string{"dirty", "expected condition to be false"},
		},
		{
			name: "EqString",
			run:  func(tb testing.TB) { testassert.Eq(tb, "a", "b", "field") },
			want: []string{"field", `got "a", want "b"`},
		},
		{
			name: "EqInt",
			run:  func(tb testing.TB) { testassert.Eq(tb, 1, 2) },
			want: []string{"got 1, want 2"},
		},
		{
			name: "NotEq",
			run:  func(tb testing.TB) { testassert.NotEq(tb, "same", "same") },
			want: []string{`got "same"`, "want a different value"},
		},
		{
			name: "DeepEq",
			run:  func(tb testing.TB) { testassert.DeepEq(tb, []int{1}, []int{2}) },
			want: []string{"got []int{1}, want []int{2}"},
		},
		{
			name: "Contains",
			run:  func(tb testing.TB) { testassert.Contains(tb, "abc", "xyz") },
			want: []string{`got "abc", want substring "xyz"`},
		},
		{
			name: "NotContains",
			run:  func(tb testing.TB) { testassert.NotContains(tb, "abc", "b") },
			want: []string{`got "abc", want no substring "b"`},
		},
		{
			name: "Len",
			run:  func(tb testing.TB) { testassert.Len(tb, []int{1, 2}, 3) },
			want: []string{"got len 2, want 3"},
		},
		{
			name: "MapLen",
			run:  func(tb testing.TB) { testassert.MapLen(tb, map[string]int{"a": 1}, 2) },
			want: []string{"got map len 1, want 2"},
		},
		{
			name: "Nil",
			run:  func(tb testing.TB) { testassert.Nil(tb, &sampleErr{code: 5}) },
			want: []string{"want nil"},
		},
		{
			name: "NotNilTypedNil",
			run: func(tb testing.TB) {
				var p *sampleErr
				testassert.NotNil(tb, p)
			},
			want: []string{"got nil, want non-nil value"},
		},
		{
			name: "HasKey",
			run:  func(tb testing.TB) { _ = testassert.HasKey(tb, map[string]int{"a": 1}, "b") },
			want: []string{`missing key "b" in map`},
		},
		{
			name: "NoKey",
			run:  func(tb testing.TB) { testassert.NoKey(tb, map[string]int{"a": 1}, "a") },
			want: []string{`unexpected key "a" with value 1 in map`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spy := runFatal(tc.run)
			if spy.helpers < 2 {
				t.Fatalf("expected helper frames marked, got %d", spy.helpers)
			}
			for _, sub := range tc.want {
				if !strings.Contains(spy.fatal, sub) {
					t.Fatalf("fatal message %q missing %q", spy.fatal, sub)
				}
			}
		})
	}
}

func TestCheckAssertionsRecordNonFatalErrors(t *testing.T) {
	spy := &spyTB{}
	sentinel := errors.New("boom")

	testassert.False(t, testassert.CheckNoErr(spy, sentinel))
	testassert.False(t, testassert.CheckErr(spy, nil))
	testassert.False(t, testassert.CheckErrIs(spy, sentinel, errors.New("other")))
	testassert.False(t, testassert.CheckErrContains(spy, nil, "x"))
	testassert.False(t, testassert.CheckErrContains(spy, sentinel, "x"))
	testassert.False(t, testassert.CheckTrue(spy, false))
	testassert.False(t, testassert.CheckFalse(spy, true))
	testassert.False(t, testassert.CheckEq(spy, 1, 2))
	testassert.False(t, testassert.CheckNotEq(spy, 1, 1))
	testassert.False(t, testassert.CheckDeepEq(spy, []int{1}, []int{2}))
	testassert.False(t, testassert.CheckContains(spy, "a", "b"))
	testassert.False(t, testassert.CheckNotContains(spy, "ab", "b"))
	testassert.False(t, testassert.CheckLen(spy, []int{1}, 2))
	testassert.False(t, testassert.CheckNil(spy, &sampleErr{code: 1}))
	testassert.False(t, testassert.CheckNotNil(spy, nil))
	testassert.False(t, testassert.CheckHasKey(spy, map[string]int{}, "x"))
	testassert.False(t, testassert.CheckNoKey(spy, map[string]int{"x": 1}, "x"))

	testassert.Eq(t, spy.fatal, "")
	testassert.Len(t, spy.errors, 17)
}

func TestFailureReportsCallerLine(t *testing.T) {
	if os.Getenv(lineProbeEnv) == "1" {
		_, _, line, _ := runtime.Caller(0)
		// The failing assertion sits immediately on line+2 below.
		t.Logf("EXPECTED_LINE=%d", line+2)
		testassert.Eq(t, "actual", "expected", "probe")
		return
	}

	exePath, err := os.Executable()
	exe := testassert.Must(t, exePath, err)
	cmd := exec.CommandContext(t.Context(), exe, "-test.v", "-test.run=^TestFailureReportsCallerLine$")
	cmd.Env = append(os.Environ(), lineProbeEnv+"=1")
	out, err := cmd.CombinedOutput()
	testassert.Err(t, err, "probe test must fail")

	text := string(out)
	_, rest, ok := strings.Cut(text, "EXPECTED_LINE=")
	testassert.True(t, ok, "probe output missing EXPECTED_LINE: %s", text)
	lineStr, _, _ := strings.Cut(rest, "\n")
	n, err := strconv.Atoi(strings.TrimSpace(lineStr))
	lineNum := testassert.Must(t, n, err)

	wantLoc := fmt.Sprintf("testassert_test.go:%d:", lineNum)
	testassert.Contains(t, text, wantLoc)
	testassert.Contains(t, text, `probe: got "actual", want "expected"`)
}
