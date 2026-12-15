// Package testassert provides standard-library test assertions for Kander tests.
// Every assertion accepts a testing.TB, marks itself with tb.Helper, and formats
// optional trailing message arguments either as fmt.Sprint(msg[0]) when one
// argument is given or fmt.Sprintf(format, msg[1:]...) when the first argument
// is a format string and more arguments follow.
//
// Fatal assertions (NoErr, Eq, True, etc.) fail through tb.Fatalf. Non-fatal
// Check* variants fail through tb.Errorf and return whether the check passed.
package testassert

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// NoErr fails the test immediately when err is non-nil.
func NoErr(tb testing.TB, err error, msg ...any) {
	tb.Helper()
	if err != nil {
		failf(tb, tb.Fatalf, msg, "unexpected error: %v", err)
	}
}

// CheckNoErr records a non-fatal test failure when err is non-nil.
func CheckNoErr(tb testing.TB, err error, msg ...any) bool {
	tb.Helper()
	if err != nil {
		failf(tb, tb.Errorf, msg, "unexpected error: %v", err)
		return false
	}
	return true
}

// Must fails the test immediately when err is non-nil and returns v otherwise.
func Must[T any](tb testing.TB, v T, err error, msg ...any) T {
	tb.Helper()
	if err != nil {
		failf(tb, tb.Fatalf, msg, "unexpected error: %v", err)
	}
	return v
}

// Err fails the test immediately when err is nil.
func Err(tb testing.TB, err error, msg ...any) {
	tb.Helper()
	if err == nil {
		failf(tb, tb.Fatalf, msg, "expected an error, got nil")
	}
}

// CheckErr records a non-fatal test failure when err is nil.
func CheckErr(tb testing.TB, err error, msg ...any) bool {
	tb.Helper()
	if err == nil {
		failf(tb, tb.Errorf, msg, "expected an error, got nil")
		return false
	}
	return true
}

// ErrIs fails the test immediately unless errors.Is(err, target) reports true.
func ErrIs(tb testing.TB, err, target error, msg ...any) {
	tb.Helper()
	if !errors.Is(err, target) {
		failf(tb, tb.Fatalf, msg, "got error %v, want errors.Is(_, %v)", err, target)
	}
}

// CheckErrIs records a non-fatal test failure unless errors.Is(err, target) reports true.
func CheckErrIs(tb testing.TB, err, target error, msg ...any) bool {
	tb.Helper()
	if !errors.Is(err, target) {
		failf(tb, tb.Errorf, msg, "got error %v, want errors.Is(_, %v)", err, target)
		return false
	}
	return true
}

// ErrAs fails the test immediately unless errors.As matches type T and returns the match.
func ErrAs[T error](tb testing.TB, err error, msg ...any) T {
	tb.Helper()
	var target T
	if !errors.As(err, &target) {
		failf(tb, tb.Fatalf, msg, "got error %v, want error assignable to %T", err, target)
	}
	return target
}

// ErrContains fails the test immediately when err is nil or its text omits substr.
func ErrContains(tb testing.TB, err error, substr string, msg ...any) {
	tb.Helper()
	if err == nil {
		failf(tb, tb.Fatalf, msg, "expected error containing %q, got nil", substr)
		return
	}
	if !strings.Contains(err.Error(), substr) {
		failf(tb, tb.Fatalf, msg, "got error %q, want substring %q", err.Error(), substr)
	}
}

// CheckErrContains records a non-fatal failure when err is nil or omits substr.
func CheckErrContains(tb testing.TB, err error, substr string, msg ...any) bool {
	tb.Helper()
	if err == nil {
		failf(tb, tb.Errorf, msg, "expected error containing %q, got nil", substr)
		return false
	}
	if !strings.Contains(err.Error(), substr) {
		failf(tb, tb.Errorf, msg, "got error %q, want substring %q", err.Error(), substr)
		return false
	}
	return true
}

// True fails the test immediately when cond is false.
func True(tb testing.TB, cond bool, msg ...any) {
	tb.Helper()
	if !cond {
		failf(tb, tb.Fatalf, msg, "expected condition to be true")
	}
}

// CheckTrue records a non-fatal test failure when cond is false.
func CheckTrue(tb testing.TB, cond bool, msg ...any) bool {
	tb.Helper()
	if !cond {
		failf(tb, tb.Errorf, msg, "expected condition to be true")
		return false
	}
	return true
}

// False fails the test immediately when cond is true.
func False(tb testing.TB, cond bool, msg ...any) {
	tb.Helper()
	if cond {
		failf(tb, tb.Fatalf, msg, "expected condition to be false")
	}
}

// CheckFalse records a non-fatal test failure when cond is true.
func CheckFalse(tb testing.TB, cond bool, msg ...any) bool {
	tb.Helper()
	if cond {
		failf(tb, tb.Errorf, msg, "expected condition to be false")
		return false
	}
	return true
}

// Eq fails the test immediately when got != want.
func Eq[T comparable](tb testing.TB, got, want T, msg ...any) {
	tb.Helper()
	if got != want {
		failf(tb, tb.Fatalf, msg, "got %s, want %s", formatVal(got), formatVal(want))
	}
}

// CheckEq records a non-fatal test failure when got != want.
func CheckEq[T comparable](tb testing.TB, got, want T, msg ...any) bool {
	tb.Helper()
	if got != want {
		failf(tb, tb.Errorf, msg, "got %s, want %s", formatVal(got), formatVal(want))
		return false
	}
	return true
}

// NotEq fails the test immediately when got == unwanted.
func NotEq[T comparable](tb testing.TB, got, unwanted T, msg ...any) {
	tb.Helper()
	if got == unwanted {
		failf(tb, tb.Fatalf, msg, "got %s, want a different value", formatVal(got))
	}
}

// CheckNotEq records a non-fatal test failure when got == unwanted.
func CheckNotEq[T comparable](tb testing.TB, got, unwanted T, msg ...any) bool {
	tb.Helper()
	if got == unwanted {
		failf(tb, tb.Errorf, msg, "got %s, want a different value", formatVal(got))
		return false
	}
	return true
}

// DeepEq fails the test immediately when reflect.DeepEqual(got, want) is false.
func DeepEq(tb testing.TB, got, want any, msg ...any) {
	tb.Helper()
	if !reflect.DeepEqual(got, want) {
		failf(tb, tb.Fatalf, msg, "got %#v, want %#v", got, want)
	}
}

// CheckDeepEq records a non-fatal test failure when reflect.DeepEqual(got, want) is false.
func CheckDeepEq(tb testing.TB, got, want any, msg ...any) bool {
	tb.Helper()
	if !reflect.DeepEqual(got, want) {
		failf(tb, tb.Errorf, msg, "got %#v, want %#v", got, want)
		return false
	}
	return true
}

// Contains fails the test immediately when s does not contain substr.
func Contains(tb testing.TB, s, substr string, msg ...any) {
	tb.Helper()
	if !strings.Contains(s, substr) {
		failf(tb, tb.Fatalf, msg, "got %q, want substring %q", s, substr)
	}
}

// CheckContains records a non-fatal test failure when s does not contain substr.
func CheckContains(tb testing.TB, s, substr string, msg ...any) bool {
	tb.Helper()
	if !strings.Contains(s, substr) {
		failf(tb, tb.Errorf, msg, "got %q, want substring %q", s, substr)
		return false
	}
	return true
}

// NotContains fails the test immediately when s contains substr.
func NotContains(tb testing.TB, s, substr string, msg ...any) {
	tb.Helper()
	if strings.Contains(s, substr) {
		failf(tb, tb.Fatalf, msg, "got %q, want no substring %q", s, substr)
	}
}

// CheckNotContains records a non-fatal test failure when s contains substr.
func CheckNotContains(tb testing.TB, s, substr string, msg ...any) bool {
	tb.Helper()
	if strings.Contains(s, substr) {
		failf(tb, tb.Errorf, msg, "got %q, want no substring %q", s, substr)
		return false
	}
	return true
}

// Len fails the test immediately when len(s) != want.
func Len[S ~[]E, E any](tb testing.TB, s S, want int, msg ...any) {
	tb.Helper()
	if len(s) != want {
		failf(tb, tb.Fatalf, msg, "got len %d, want %d (%#v)", len(s), want, s)
	}
}

// CheckLen records a non-fatal test failure when len(s) != want.
func CheckLen[S ~[]E, E any](tb testing.TB, s S, want int, msg ...any) bool {
	tb.Helper()
	if len(s) != want {
		failf(tb, tb.Errorf, msg, "got len %d, want %d (%#v)", len(s), want, s)
		return false
	}
	return true
}

// MapLen fails the test immediately when len(m) != want.
func MapLen[M ~map[K]V, K comparable, V any](tb testing.TB, m M, want int, msg ...any) {
	tb.Helper()
	if len(m) != want {
		failf(tb, tb.Fatalf, msg, "got map len %d, want %d (%#v)", len(m), want, m)
	}
}

// Nil fails the test immediately when v is non-nil (handling typed nil values).
func Nil(tb testing.TB, v any, msg ...any) {
	tb.Helper()
	if !isNil(v) {
		failf(tb, tb.Fatalf, msg, "got %#v, want nil", v)
	}
}

// CheckNil records a non-fatal test failure when v is non-nil.
func CheckNil(tb testing.TB, v any, msg ...any) bool {
	tb.Helper()
	if !isNil(v) {
		failf(tb, tb.Errorf, msg, "got %#v, want nil", v)
		return false
	}
	return true
}

// NotNil fails the test immediately when v is nil (handling typed nil values).
func NotNil(tb testing.TB, v any, msg ...any) {
	tb.Helper()
	if isNil(v) {
		failf(tb, tb.Fatalf, msg, "got nil, want non-nil value")
	}
}

// CheckNotNil records a non-fatal test failure when v is nil.
func CheckNotNil(tb testing.TB, v any, msg ...any) bool {
	tb.Helper()
	if isNil(v) {
		failf(tb, tb.Errorf, msg, "got nil, want non-nil value")
		return false
	}
	return true
}

// HasKey fails the test immediately when key is absent from m and returns m[key].
func HasKey[M ~map[K]V, K comparable, V any](tb testing.TB, m M, key K, msg ...any) V {
	tb.Helper()
	v, ok := m[key]
	if !ok {
		failf(tb, tb.Fatalf, msg, "missing key %s in map", formatVal(key))
	}
	return v
}

// CheckHasKey records a non-fatal test failure when key is absent from m.
func CheckHasKey[M ~map[K]V, K comparable, V any](tb testing.TB, m M, key K, msg ...any) bool {
	tb.Helper()
	if _, ok := m[key]; !ok {
		failf(tb, tb.Errorf, msg, "missing key %s in map", formatVal(key))
		return false
	}
	return true
}

// NoKey fails the test immediately when key is present in m.
func NoKey[M ~map[K]V, K comparable, V any](tb testing.TB, m M, key K, msg ...any) {
	tb.Helper()
	if v, ok := m[key]; ok {
		failf(tb, tb.Fatalf, msg, "unexpected key %s with value %s in map", formatVal(key), formatVal(v))
	}
}

// CheckNoKey records a non-fatal test failure when key is present in m.
func CheckNoKey[M ~map[K]V, K comparable, V any](tb testing.TB, m M, key K, msg ...any) bool {
	tb.Helper()
	if v, ok := m[key]; ok {
		failf(tb, tb.Errorf, msg, "unexpected key %s with value %s in map", formatVal(key), formatVal(v))
		return false
	}
	return true
}

// ErrOf discards a paired value and returns err so a (T, error) call can be
// passed directly to NoErr, Err, ErrIs, or ErrContains.
func ErrOf[T any](_ T, err error) error { return err }

// ErrOf3 discards two paired values and returns err so a (A, B, error) call
// can be passed directly to NoErr, Err, ErrIs, or ErrContains.
func ErrOf3[A, B any](_ A, _ B, err error) error { return err }

// OkOf discards a paired value and returns ok so a (T, bool) call can be
// passed directly to True or False.
func OkOf[T any](_ T, ok bool) bool { return ok }

func failf(tb testing.TB, report func(string, ...any), msg []any, format string, args ...any) {
	tb.Helper()
	detail := fmt.Sprintf(format, args...)
	if prefix := formatMsg(msg); prefix != "" {
		report("%s: %s", prefix, detail)
		return
	}
	report("%s", detail)
}

func formatMsg(msg []any) string {
	if len(msg) == 0 {
		return ""
	}
	if len(msg) == 1 {
		return fmt.Sprint(msg[0])
	}
	if format, ok := msg[0].(string); ok {
		return fmt.Sprintf(format, msg[1:]...)
	}
	return fmt.Sprint(msg...)
}

func formatVal(v any) string {
	if s, ok := v.(string); ok {
		return fmt.Sprintf("%q", s)
	}
	return fmt.Sprintf("%v", v)
}

func isNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
