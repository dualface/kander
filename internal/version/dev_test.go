package version

import "testing"

func TestIsDevRecognizesDevelopmentBuilds(t *testing.T) {
	for _, value := range []string{"dev", "2.0.0-dev+8df9c3d", "", "v2.1.0-dev.3"} {
		if !IsDev(value) {
			t.Errorf("IsDev(%q) = false, want true", value)
		}
	}
}

func TestIsDevRejectsReleasesAndPrereleases(t *testing.T) {
	for _, value := range []string{"2.0.0-beta.4", "2.0.0", "v2.0.0-rc.1", "2.0.0-3-gabc1234"} {
		if IsDev(value) {
			t.Errorf("IsDev(%q) = true, want false", value)
		}
	}
}

func TestNeedsUpgrade(t *testing.T) {
	cases := []struct {
		other, current string
		want           bool
	}{
		{"2.0.0-dev+8df9c3d", "2.0.0-beta.4", true},
		{"2.0.0-beta.3", "2.0.0-beta.4", true},
		{"2.0.0-beta.4", "2.0.0-beta.4", false},
		{"2.0.0-beta.5", "2.0.0-beta.4", false},
		{"2.0.0-beta.4", "dev", false},
	}
	for _, c := range cases {
		if got := NeedsUpgrade(c.other, c.current); got != c.want {
			t.Errorf("NeedsUpgrade(%q, %q) = %v, want %v", c.other, c.current, got, c.want)
		}
	}
}
