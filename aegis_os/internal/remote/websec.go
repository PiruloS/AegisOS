package remote

import (
	"net/http"
	"net/url"
	"strings"
)

func setSessionCookie(w http.ResponseWriter, tok string) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: tok, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(sessionTTL.Seconds()),
	})
}

// securityHeaders (X-2) adds the browser protections to every response. The pages keep their inline scripts and
// styles, so script-src allows 'unsafe-inline'; what the policy shuts is plugins, <base> tricks, other sites'
// forms and framing. A handler that sets one of these itself keeps its own value.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		if h.Get("X-Content-Type-Options") == "" {
			h.Set("X-Content-Type-Options", "nosniff")
		}
		if h.Get("X-Frame-Options") == "" {
			h.Set("X-Frame-Options", "SAMEORIGIN")
		}
		if h.Get("Content-Security-Policy") == "" {
			h.Set("Content-Security-Policy", "script-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'")
		}
		if h.Get("Referrer-Policy") == "" {
			h.Set("Referrer-Policy", "same-origin")
		}
		next.ServeHTTP(w, r)
	})
}

// postOnlyAPIs change something and must never run from a plain GET (an <img src=...> on any web page).
var postOnlyAPIs = map[string]bool{
	"/api/hw/autodetect":       true,
	"/api/hw/wifi/disconnect":  true,
	"/api/hw/display/confirm":  true,
	"/api/hw/display/revert":   true,
	"/api/install/start":       true,
	"/api/security/regenerate": true,
}

// sameSite reports whether a header value (an Origin or a Referer URL) points at the host that was asked.
func sameSite(value, host string) bool {
	u, err := url.Parse(value)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, host)
}

// crossSiteGuard (S-4) refuses requests that another web page makes through the visitor's browser.
// Browsers always put Origin on a cross-site POST and a Referer on most cross-site GETs; the phone app and the
// TV send neither, so they pass. A request with no header at all is let through (a plain client, not a browser).
//   - changing requests (not GET/HEAD): Origin, when present, must be this same host ("null" is refused);
//   - /api/ GET: Origin or Referer, when present, must be this same host;
//   - routes in postOnlyAPIs answer 405 to GET.
func crossSiteGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		safeMethod := r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
		if safeMethod && postOnlyAPIs[r.URL.Path] && r.Method != http.MethodOptions {
			w.Header().Set("Allow", "POST")
			deny(w, r, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		origin := r.Header.Get("Origin")
		if !safeMethod && origin != "" && !sameSite(origin, r.Host) {
			deny(w, r, http.StatusForbidden, "cross_site_blocked")
			return
		}
		if safeMethod && strings.HasPrefix(r.URL.Path, "/api/") {
			if origin != "" && !sameSite(origin, r.Host) {
				deny(w, r, http.StatusForbidden, "cross_site_blocked")
				return
			}
			if ref := r.Header.Get("Referer"); ref != "" && !sameSite(ref, r.Host) {
				deny(w, r, http.StatusForbidden, "cross_site_blocked")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func deny(w http.ResponseWriter, r *http.Request, code int, key string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(`{"ok":false,"error":"` + key + `"}`))
}

// protect is the full web chain: headers, cross-site guard, then the PIN check.
func (s *Server) protect(mux http.Handler) http.Handler {
	return securityHeaders(crossSiteGuard(s.requireAuth(mux)))
}
