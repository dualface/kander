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
// both for the whole process. Call it before the first language selection of t
// and register the reset of the in-process override after it, so that cleanup
// runs first. Like t.Setenv, it cannot be used in a parallel test.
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
