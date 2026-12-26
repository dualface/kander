package api

import "testing"

func TestValidProjectID(t *testing.T) {
	for _, id := range []string{
		"p-0123456789abcdef",
		"p-0000000000000000",
		"p-ffffffffffffffff",
		ProjectID("golf"),
	} {
		if !ValidProjectID(id) {
			t.Fatalf("ValidProjectID(%q) = false; want true", id)
		}
	}
	for _, id := range []string{
		"",
		"p-",
		"p-0123456789abcde",
		"p-0123456789abcdef0",
		"p-0123456789ABCDEF",
		"p-0123456789abcdeg",
		"x-0123456789abcdef",
		"golf",
	} {
		if ValidProjectID(id) {
			t.Fatalf("ValidProjectID(%q) = true; want false", id)
		}
	}
}
