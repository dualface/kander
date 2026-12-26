// Package langtest pins the interface language of a test process to the
// default (English), whatever locale the developer runs the tests in.
//
// It imports only the standard library, so internal/config can use it in its
// own tests without an import cycle; the variable names are therefore literals
// rather than the constants of internal/config.
package langtest

import (
	"os"
	"testing"
)

// languageEnv names every variable the interface language is resolved from:
// the --lang override and its marker, then the locale chain of
// config.effectiveLocale.
var languageEnv = []string{"KANDER_LANG", "KANDER_LANG_CLI", "LC_ALL", "LC_MESSAGES", "LANG"}

// Clear unsets the variables of languageEnv, so a test package starts in
// English as on CI. Call it in TestMain before m.Run and after any fake
// program entry: a test process started as a fake keeps the values the test
// gave it. A test that needs another language sets it with t.Setenv or
// --lang.
func Clear() {
	for _, name := range languageEnv {
		if err := os.Unsetenv(name); err != nil {
			panic(err)
		}
	}
}

// Preserve restores KANDER_LANG and KANDER_LANG_CLI when t ends: --lang sets
// both for the whole process. Call it before the first language selection of t;
// a test that also leaves the in-process override of --lang behind uses
// PreserveSelection. Like t.Setenv, it cannot be used in a parallel test.
func Preserve(t testing.TB) {
	t.Helper()
	for _, name := range []string{"KANDER_LANG", "KANDER_LANG_CLI"} {
		value, set := os.LookupEnv(name)
		t.Setenv(name, value)
		if !set {
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// PreserveSelection is Preserve plus the in-process override that --lang keeps:
// both are restored when t ends. internal/config uses this package in its own
// tests, so the caller passes config.CLILanguage as selected and
// config.ApplyLanguageArgument as apply.
func PreserveSelection(t testing.TB, selected func() string, apply func([]string)) {
	t.Helper()
	Preserve(t)
	// Without the marker, selected reports the override alone and not KANDER_LANG.
	marker, marked := os.LookupEnv("KANDER_LANG_CLI")
	if err := os.Unsetenv("KANDER_LANG_CLI"); err != nil {
		t.Fatal(err)
	}
	previous := selected()
	if marked {
		if err := os.Setenv("KANDER_LANG_CLI", marker); err != nil {
			t.Fatal(err)
		}
	}
	// This cleanup runs before the one of Preserve, which then restores the variables.
	t.Cleanup(func() {
		if previous == "" {
			apply(nil)
			return
		}
		apply([]string{"--lang", previous})
	})
}
