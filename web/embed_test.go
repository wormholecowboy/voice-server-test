package web

import (
	"regexp"
	"testing"
)

// TestVersionsMatch checks that the ?v= on the scripts and stylesheet, the
// SHELL list and CACHE_VERSION in sw.js all name the same version (review
// C9). A mismatch would let a phone run a fresh app.js against a stale
// api.js, or never cache the shell.
func TestVersionsMatch(t *testing.T) {
	read := func(name string) string {
		b, err := Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	sw := read("sw.js")
	m := regexp.MustCompile(`const CACHE_VERSION = 'v(\d+)';`).FindStringSubmatch(sw)
	if m == nil {
		t.Fatal("CACHE_VERSION not found in sw.js")
	}
	want := m[1]
	checks := []struct {
		file, pattern string
	}{
		{"index.html", `href="style\.css\?v=(\d+)"`},
		{"index.html", `src="app\.js\?v=(\d+)"`},
		{"app.js", `from '\./api\.js\?v=(\d+)'`},
		{"sw.js", `'/style\.css\?v=(\d+)'`},
		{"sw.js", `'/app\.js\?v=(\d+)'`},
		{"sw.js", `'/api\.js\?v=(\d+)'`},
	}
	for _, c := range checks {
		got := regexp.MustCompile(c.pattern).FindStringSubmatch(read(c.file))
		if got == nil {
			t.Errorf("%s: %s not found", c.file, c.pattern)
			continue
		}
		if got[1] != want {
			t.Errorf("%s: %s has v%s, CACHE_VERSION is v%s", c.file, c.pattern, got[1], want)
		}
	}
}
