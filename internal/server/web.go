package server

import (
	"log"
	"mime"
	"net/http"
	"strings"
	"sync"

	"github.com/wormholecowboy/voice-server-test/web"
)

func init() {
	// Go's built-in type table has no .webmanifest, so the file server
	// would send text/plain.
	if err := mime.AddExtensionType(".webmanifest", "application/manifest+json"); err != nil {
		log.Printf("server: mime: %v", err)
	}
}

// staticHandler serves the embedded app. index.html (at /) and sw.js are
// sent with no-cache so a new build reaches the phone; everything else
// may be cached, and the service worker refreshes it.
func staticHandler() http.Handler {
	fs := http.FileServerFS(web.Files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/sw.js" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fs.ServeHTTP(w, r)
	})
}

// LoginHeader is the header Tailscale Serve adds with the tailnet user's login.
const LoginHeader = "Tailscale-User-Login"

// loginCheck lets through only requests whose Tailscale login is in
// allowed. An empty list means no check. GET and HEAD on the exact path
// /healthz stay open. It never wraps the ResponseWriter, so handlers keep
// http.Flusher and http.ResponseController.
func loginCheck(allowed []string, next http.Handler) http.Handler {
	set := map[string]bool{}
	for _, l := range allowed {
		if l = normLogin(l); l != "" {
			set[l] = true
		}
	}
	if len(set) == 0 {
		return next
	}
	var logged sync.Map
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			next.ServeHTTP(w, r)
			return
		}
		login := normLogin(r.Header.Get(LoginHeader))
		if login == "" || !set[login] {
			key := login
			if key == "" {
				key = "(no login header)"
			}
			if _, seen := logged.LoadOrStore(key, true); !seen {
				log.Printf("server: refused login %s", key)
			}
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "not allowed"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func normLogin(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// HasAllowedLogins reports whether logins holds at least one non-blank login,
// which is what turns the login check on.
func HasAllowedLogins(logins []string) bool {
	for _, l := range logins {
		if normLogin(l) != "" {
			return true
		}
	}
	return false
}
