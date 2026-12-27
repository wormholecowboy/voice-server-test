package server

import (
	"fmt"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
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
// may be cached, and the service worker refreshes it. Paths under /api/
// and /audio/ that no API route matched, and folder paths other than /,
// get a JSON 404 instead of a file or a folder listing.
func staticHandler() http.Handler {
	fs := http.FileServerFS(web.Files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/audio/") || (p != "/" && strings.HasSuffix(p, "/")) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		if p == "/" || p == "/sw.js" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fs.ServeHTTP(w, r)
	})
}

// sameSite refuses requests that change something (any method but GET and
// HEAD) when they come from another web site, so a page open in Safari on
// the phone cannot start a turn through Tailscale Serve with Brian's login.
// Browsers send Sec-Fetch-Site (Safari from 16.4); without it, an Origin
// header must name this host. curl and scripts send neither and pass.
func sameSite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && crossSite(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "cross-site request refused"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func crossSite(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
		return site != "same-origin" && site != "none"
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return true // includes "null", sent by sandboxed and file pages
	}
	// Serve may pass the public host in X-Forwarded-Host and the local
	// address in Host, so either may match.
	for _, h := range []string{r.Host, r.Header.Get("X-Forwarded-Host")} {
		if h != "" && strings.EqualFold(u.Host, h) {
			return false
		}
	}
	return true
}

// hostCheck refuses a request whose Host (or X-Forwarded-Host, when set)
// is not this machine's loopback name or a Tailscale name (*.ts.net),
// with an optional port 1-65535. This stops DNS rebinding (security review S1): a web page in
// a browser on the mini can point its own domain at 127.0.0.1, and its
// requests are then same-origin, carry a login header it set itself, and
// pass sameSite. The browser still sends that domain as Host. A rebinding
// domain cannot end in .ts.net, which Tailscale owns. /healthz is checked
// too.
func hostCheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowedHost(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "unknown host"})
			return
		}
		// One X-Forwarded-Host value at most: a second header, like a comma
		// list, could hide another name behind an allowed one (review A5).
		// An empty value is refused too; Serve never sends one.
		fhs := r.Header.Values("X-Forwarded-Host")
		if len(fhs) > 1 || len(fhs) == 1 && !allowedHost(fhs[0]) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "unknown host"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// allowedHost reports whether a Host value names this machine: localhost,
// a loopback address, or a *.ts.net name, with or without a port.
func allowedHost(h string) bool {
	h = normHost(h)
	if h == "" {
		return false
	}
	if isLoopbackHost(h) {
		return true
	}
	if net.ParseIP(h) != nil {
		return false
	}
	// Only a real DNS name under ts.net: labels of a-z, 0-9 and '-', joined
	// by dots. A list, a space or any other byte (';', '"', '/') is refused
	// (review A5, F2).
	return len(h) <= 253 && tsName.MatchString(h)
}

// tsName matches a host name under ts.net, at least one label before it.
var tsName = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+ts\.net$`)

// normHost drops the port, IPv6 brackets, case and a trailing dot from a
// Host value, and returns "" for a value that is not one host: a byte that
// is outside '!'..'~' (a space, a control byte or non-ASCII), a port that
// is not 1 to 65535, an IPv6 address
// without brackets, brackets around anything else, or a trailing dot on
// an IP address. hostCheck and loginCheck both read hosts through it, so
// they agree on what counts as this machine.
func normHost(h string) string {
	h = strings.Trim(h, " \t")
	// ASCII only, so no Unicode case folding (the Kelvin sign lowers to
	// 'k') or Unicode space can change the name (review F2).
	for i := 0; i < len(h); i++ {
		if h[i] < 0x21 || h[i] > 0x7e {
			return ""
		}
	}
	bracketed := strings.HasPrefix(h, "[")
	if host, port, err := net.SplitHostPort(h); err == nil {
		if !isPort(port) {
			return ""
		}
		h = host
	} else if bracketed && strings.HasSuffix(h, "]") {
		h = h[1 : len(h)-1]
	}
	// Brackets go with a ':' (IPv6) and a ':' needs brackets.
	if bracketed != strings.Contains(h, ":") || bracketed && net.ParseIP(h) == nil {
		return ""
	}
	h = strings.ToLower(h)
	if strings.HasSuffix(h, ".") {
		h = h[:len(h)-1]
		if net.ParseIP(h) != nil {
			return ""
		}
	}
	return h
}

// isPort reports whether p is a decimal port, 1 to 65535, with no sign or
// leading zero.
func isPort(p string) bool {
	if p == "" || p[0] < '1' || p[0] > '9' {
		return false
	}
	n, err := strconv.Atoi(p)
	return err == nil && n <= 65535
}

// isLoopbackHost reports whether a normHost value is localhost or a
// loopback address (127.0.0.0/8, ::1, or IPv4-mapped ::ffff:127.x.x.x).
func isLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// nonLocalReason says why a request did not come straight from this
// machine, or returns "" when it did: its Host is a loopback name and it
// carries no proxy or Tailscale header. Tailscale Serve in HTTP mode sets
// Host to the ts.net name and adds X-Forwarded-For to every request, also
// one from a tagged device or one whose WhoIs failed, which gets no
// Tailscale-User-* header (review A1). This covers HTTP-mode Serve only:
// in the TCP modes (--tcp, --tls-terminated-tcp) the client writes its own
// request bytes, so it can send Host: 127.0.0.1 and no headers, and no
// check here can tell. Those modes stay open whatever allowed_logins
// holds; never use them.
func nonLocalReason(r *http.Request) string {
	if !isLoopbackHost(normHost(r.Host)) {
		return fmt.Sprintf("Host %q", capLog(r.Host))
	}
	// net/http stores header keys in canonical form, so a plain prefix
	// test matches any case the client sent. Keys are sorted so the logged
	// reason is the same on every run.
	keys := make([]string, 0, len(r.Header))
	for k := range r.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k == "Forwarded" || strings.HasPrefix(k, "X-Forwarded-") || strings.HasPrefix(k, "Tailscale-") {
			return fmt.Sprintf("header %q", capLog(k))
		}
	}
	return ""
}

// maxLoggedLogins caps how many refused logins are remembered for the log,
// so random headers from a local process cannot grow memory without limit.
const maxLoggedLogins = 100

// LoginHeader is the header Tailscale Serve adds with the tailnet user's login.
const LoginHeader = "Tailscale-User-Login"

// loginCheck lets through only requests whose Tailscale login is in
// allowed. GET and HEAD on the exact path /healthz stay open. With an
// empty list it fails closed for the tailnet (security review S2, review
// A1): only a plain local request (see nonLocalReason) gets in, so desktop
// testing at 127.0.0.1 works and nothing that came through Serve in HTTP
// mode or Funnel does. The TCP modes stay open (see nonLocalReason). It
// never wraps the ResponseWriter, so
// handlers keep http.Flusher and http.ResponseController.
func loginCheck(allowed []string, next http.Handler) http.Handler {
	set := map[string]bool{}
	for _, l := range allowed {
		if l = normLogin(l); l != "" {
			set[l] = true
		}
	}
	if len(set) == 0 {
		var once sync.Once
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reason := nonLocalReason(r)
			if reason != "" && !(r.URL.Path == "/healthz" && (r.Method == http.MethodGet || r.Method == http.MethodHead)) {
				once.Do(func() {
					log.Printf("server: refused a request not made straight from this machine (%s, from %q, login %q): allowed_logins is empty; later refusals are not logged",
						reason, capLog(r.Header.Get("X-Forwarded-For")), capLog(r.Header.Get(LoginHeader)))
				})
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "not allowed: allowed_logins is empty on the server"})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
	var mu sync.Mutex
	logged := map[string]bool{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			next.ServeHTTP(w, r)
			return
		}
		login := normLogin(r.Header.Get(LoginHeader))
		if login == "" || !set[login] {
			// Cut before it becomes a map key, so neither the log nor the
			// map holds a long client-sent value (security review S8).
			key := capLog(login)
			if key == "" {
				key = "(no login header)"
			}
			mu.Lock()
			if !logged[key] && len(logged) < maxLoggedLogins {
				logged[key] = true
				log.Printf("server: refused login %q", key)
			}
			mu.Unlock()
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "not allowed"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func normLogin(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// capLog cuts a client-sent value to 128 bytes for the log.
func capLog(s string) string {
	if len(s) > 128 {
		return s[:128]
	}
	return s
}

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
