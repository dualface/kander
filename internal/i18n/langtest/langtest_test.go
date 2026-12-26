package langtest

import (
	"os"
	"testing"
)

func TestPreserveRestoresTheLanguageVariables(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
		set   bool
	}{
		{name: "set", value: "ja", set: true},
		{name: "empty", set: true},
		{name: "unset"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			names := []string{"KANDER_LANG", "KANDER_LANG_CLI"}
			for _, name := range names {
				t.Setenv(name, tc.value)
				if !tc.set {
					if err := os.Unsetenv(name); err != nil {
						t.Fatal(err)
					}
				}
			}
			check := func(t *testing.T, when string) {
				t.Helper()
				for _, name := range names {
					if value, set := os.LookupEnv(name); value != tc.value || set != tc.set {
						t.Fatalf("%s: %s=%q set=%v, want %q set=%v", when, name, value, set, tc.value, tc.set)
					}
				}
			}
			t.Run("rewrite", func(t *testing.T) {
				Preserve(t)
				check(t, "after Preserve")
				for _, name := range names {
					if err := os.Setenv(name, "cn"); err != nil {
						t.Fatal(err)
					}
				}
			})
			check(t, "after the subtest")
		})
	}
}
