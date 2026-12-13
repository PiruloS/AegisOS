package remote

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"aegis/internal/webui"
)

const (
	sessionCookie   = "aegis_session"
	sessionTTL      = 2 * time.Hour // sliding: every use renews it (X-1)
	maxLoginFails   = 5
	loginFailWindow = 5 * time.Minute
)

// authLimiter blocks an address after too many wrong PINs. A 4-digit PIN has only 9000 values, so without it
// a device on the network could try them all in minutes (over HTTP or by reconnecting the TCP remote).
// On top of the per-address count there is a global one (S-6): too many wrong PINs from anybody in a minute
// lock every address out, for a time that doubles each time it happens (1, 2, 4 ... 15 min). An attacker that
// rotates addresses is stopped there. Cost: while it is attacked, the real phone also waits.
type authLimiter struct {
	mu        sync.Mutex
	fails     map[string][]time.Time
	global    []time.Time
	lockUntil time.Time
	lastLock  time.Time
	level     int
}

const (
	maxLimiterKeys   = 1024 // X-3: most addresses remembered at once
	globalFailMax    = 10   // wrong PINs from all addresses in globalFailWindow
	globalFailWindow = time.Minute
	globalLockBase   = time.Minute
	globalLockMax    = 15 * time.Minute
	globalLockMemory = 30 * time.Minute // quiet time after which the lock length starts over
)

func newAuthLimiter() *authLimiter {
	return &authLimiter{fails: map[string][]time.Time{}}
}

func (l *authLimiter) recent(ip string, now time.Time) []time.Time {
	var keep []time.Time
	for _, t := range l.fails[ip] {
		if now.Sub(t) < loginFailWindow {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(l.fails, ip)
	} else {
		l.fails[ip] = keep
	}
	return keep
}

// blocked reports whether ip must wait before trying again (its own count, or the global lock).
func (l *authLimiter) blocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.Before(l.lockUntil) {
		return true
	}
	return len(l.recent(ip, now)) >= maxLoginFails
}

func (l *authLimiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.fails) >= maxLimiterKeys {
		if _, known := l.fails[ip]; !known {
			l.evict(now)
		}
	}
	l.fails[ip] = append(l.recent(ip, now), now)
	var keep []time.Time
	for _, t := range l.global {
		if now.Sub(t) < globalFailWindow {
			keep = append(keep, t)
		}
	}
	l.global = append(keep, now)
	if len(l.global) >= globalFailMax {
		if now.Sub(l.lastLock) > globalLockMemory {
			l.level = 0
		}
		d := globalLockBase << l.level
		if d > globalLockMax || d <= 0 {
			d = globalLockMax
		}
		if l.level < 16 {
			l.level++
		}
		l.lockUntil, l.lastLock, l.global = now.Add(d), now, nil
	}
}

// evict makes room: drops expired addresses, and if all are fresh the one whose last failure is oldest.
func (l *authLimiter) evict(now time.Time) {
	for ip := range l.fails {
		l.recent(ip, now)
	}
	for len(l.fails) >= maxLimiterKeys {
		oldest, first := "", true
		var ot time.Time
		for ip, ts := range l.fails {
			if last := ts[len(ts)-1]; first || last.Before(ot) {
				oldest, ot, first = ip, last, false
			}
		}
		delete(l.fails, oldest)
	}
}

func (l *authLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, ip)
}

// webSessions keeps the login cookies handed out after a correct PIN. They live in memory: a restart or a new PIN
// logs everybody out.
type webSessions struct {
	mu     sync.Mutex
	tokens map[string]time.Time
}

func newWebSessions() *webSessions {
	return &webSessions{tokens: map[string]time.Time{}}
}

func (w *webSessions) create() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	tok := hex.EncodeToString(buf)
	w.mu.Lock()
	w.prune(time.Now())
	w.tokens[tok] = time.Now().Add(sessionTTL)
	w.mu.Unlock()
	return tok
}

func (w *webSessions) valid(tok string) bool {
	if tok == "" {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	exp, ok := w.tokens[tok]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(w.tokens, tok)
		return false
	}
	w.tokens[tok] = time.Now().Add(sessionTTL) // sliding renewal
	return true
}

func (w *webSessions) clear() {
	w.mu.Lock()
	w.tokens = map[string]time.Time{}
	w.mu.Unlock()
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func isLoopback(r *http.Request) bool {
	ip := net.ParseIP(clientIP(r))
	return ip != nil && ip.IsLoopback()
}

// safeNext only lets the login page send the user back to a path of this same server.
func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.Contains(next, "\\") {
		return "/"
	}
	return next
}

// pinRequired reports whether the user turned the PIN on. It is off unless the setting says otherwise.
func (s *Server) pinRequired() bool {
	return s.cfg.PINRequired != nil && s.cfg.PINRequired()
}

// handleSecurity reads or changes the "ask for the PIN" switch. When it is on, only a logged in browser or the TV can
// reach it (requireAuth). A browser that turns the PIN on gets a session at once so it is not locked out.
func (s *Server) handleSecurity(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method == http.MethodPost {
		var req struct {
			RequirePIN bool `json:"require_pin"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"ok":false,"error":"invalid json"}`))
			return
		}
		if s.cfg.SetPINRequired == nil {
			w.WriteHeader(http.StatusNotImplemented)
			_, _ = w.Write([]byte(`{"ok":false,"error":"not_supported"}`))
			return
		}
		s.cfg.SetPINRequired(req.RequirePIN)
		if req.RequirePIN && !isLoopback(r) {
			if tok := s.web.create(); tok != "" {
				setSessionCookie(w, tok)

			}
		}
		if !req.RequirePIN {
			s.web.clear()
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "require_pin": s.pinRequired()})
}

// requireAuth puts every page and API behind the pairing PIN when the PIN is turned on. The TV itself (loopback)
// needs no login; the login page and the app download stay open so a phone can pair.
func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.pinRequired() || r.URL.Path == "/login" || r.URL.Path == "/AegisRemote.apk" || r.URL.Path == "/pair" || isLoopback(r) {
			next.ServeHTTP(w, r)
			return
		}
		if c, err := r.Cookie(sessionCookie); err == nil && s.web.valid(c.Value) {
			setSessionCookie(w, c.Value) // the browser's copy lives as long as the server's
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"ok":false,"error":"login_required"}`))
			return
		}
		http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	next := safeNext(r.URL.Query().Get("next"))
	msg := ""
	if r.Method == http.MethodPost {
		ip := clientIP(r)
		_ = r.ParseForm()
		switch {
		case s.limiter.blocked(ip):
			w.WriteHeader(http.StatusTooManyRequests)
			msg = "Demasiados intentos. Espera unos minutos."
		case subtle.ConstantTimeCompare([]byte(strings.TrimSpace(r.PostForm.Get("pin"))), []byte(s.GetPIN())) == 1:
			s.limiter.reset(ip)
			if tok := s.web.create(); tok != "" {
				setSessionCookie(w, tok)

				http.Redirect(w, r, safeNext(r.PostForm.Get("next")), http.StatusSeeOther)
				return
			}
			msg = "No se pudo iniciar la sesion."
		default:
			s.limiter.fail(ip)
			w.WriteHeader(http.StatusUnauthorized)
			msg = "PIN incorrecto."
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(`<!doctype html><html><head><meta charset='utf-8'>
<meta name='viewport' content='width=device-width,initial-scale=1'><title>Aegis OS - PIN</title>
<style>` + webui.Root + `body{background:var(--bg);color:var(--text);font-family:sans-serif;margin:0;padding:28px;text-align:center}
.card{max-width:360px;margin:40px auto;background:var(--surface);border:1px solid var(--border);border-radius:16px;padding:24px}
input{width:100%;box-sizing:border-box;padding:14px;border-radius:10px;border:1px solid var(--border);background:var(--bg);color:var(--text);font-size:24px;letter-spacing:8px;text-align:center}
button{width:100%;margin-top:14px;background:var(--accent);color:var(--on-accent);border:0;border-radius:10px;padding:14px;font-weight:700;font-size:16px}
.muted{color:var(--muted);font-size:14px}.err{color:var(--err);margin-top:10px}</style></head><body><div class='card'>
<h2>Aegis OS</h2><p class='muted'>Escribe el PIN que aparece en la pantalla de la TV.</p>
<form method='post' action='/login'><input type='hidden' name='next' value='` + html.EscapeString(next) + `'>
<input name='pin' inputmode='numeric' autocomplete='one-time-code' maxlength='8' autofocus>
<button type='submit'>Entrar</button></form><div class='err'>` + html.EscapeString(msg) + `</div></div></body></html>`))
}

// maxWebSessions caps stored login cookies; above pruneAt entries the expired ones are removed on each login.
const (
	maxWebSessions = 256
	pruneAt        = 64
)

// prune removes expired sessions and, if still full, the ones that expire first. Caller holds w.mu.
func (w *webSessions) prune(now time.Time) {
	if len(w.tokens) < pruneAt {
		return
	}
	for k, exp := range w.tokens {
		if now.After(exp) {
			delete(w.tokens, k)
		}
	}
	for len(w.tokens) >= maxWebSessions {
		oldest, first := "", true
		var oe time.Time
		for k, exp := range w.tokens {
			if first || exp.Before(oe) {
				oldest, oe, first = k, exp, false
			}
		}
		delete(w.tokens, oldest)
	}
}
