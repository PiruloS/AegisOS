package apps

import (
	"net"
	"net/url"
	"strings"
	"time"
)

// Launch error and notice codes of a web app. Names are a contract with the TV: do not rename.
const (
	LaunchBrowserExited = "browser_exited" // the browser ended by itself within earlyExitWindow of the start
	LaunchAppClosed     = "app_closed"     // the browser ended by itself later, after one automatic reopen (R2 P1-06)
	LaunchWidevineMiss  = "widevine_missing"
	LaunchHDMI720Failed = "hdmi_720p_failed"
	LaunchStremioNoSrv  = "stremio_no_server" // R4: Stremio Web needs the Stremio streaming server (port 11470) for torrents
)

// stremioServerUp tells whether a Stremio streaming server answers on this TV. It is a variable so tests can fake it.
var stremioServerUp = func() bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:11470", 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// isStremioWeb is true for the Stremio Web site (web.stremio.com, app.strem.io).
func isStremioWeb(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "web.stremio.com" || h == "app.strem.io" || h == "stremio.com" || strings.HasSuffix(h, ".stremio.com")
}

// stremioNotice is the notice shown when Stremio Web opens on a TV that has no Stremio streaming server.
// Torrent sources and some formats need that server; direct-link (HTTP) streams from addons still work.
func stremioNotice() *LaunchError {
	return &LaunchError{
		Code:    LaunchStremioNoSrv,
		Title:   "Stremio abre sin su servidor",
		Msg:     "Esta TV no tiene el servidor de Stremio. Funcionan solo los addons con enlace directo (HTTP o Real-Debrid). Los torrents no. Inicia sesion y agrega esos addons en Stremio > Addons.",
		TitleEN: "Stremio opens without its server",
		MsgEN:   "This TV has no Stremio server. Only addons with direct links (HTTP or Real-Debrid) work. Torrents do not. Sign in and add those addons in Stremio > Addons.",
	}
}

// earlyExitWindow is how long after the start an exit nobody asked for still counts as "the app failed to start".
// It is a variable so tests can shorten it.
var earlyExitWindow = 10 * time.Second

// LaunchError tells the TV why the last web app did not stay open, or gives a notice about it. Seq grows with every
// error (it starts from the daemon start time, so it also grows across restarts): the TV shows a notice when Seq
// changes. Same shape as arcade.LaunchError, plus English text (title_en, msg_en).
// CanRetry true means the TV should offer "Reintentar" (launch AppID again) and "Volver" (close the notice).
type LaunchError struct {
	Seq      int64  `json:"seq"`
	Code     string `json:"code"`
	Title    string `json:"title"`
	Msg      string `json:"msg"`
	TitleEN  string `json:"title_en"`
	MsgEN    string `json:"msg_en"`
	CanRetry bool   `json:"can_retry,omitempty"`
	// AppID and Name say which app failed.
	AppID string `json:"app_id,omitempty"`
	Name  string `json:"name,omitempty"`
}

// LastLaunchError returns the last web app launch error, or nil when none happened since the daemon started.
func (l *Launcher) LastLaunchError() *LaunchError {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lastErr == nil {
		return nil
	}
	cp := *l.lastErr
	return &cp
}

func (l *Launcher) setLaunchErrorLocked(app AppEntry) {
	l.setNoticeLocked(&LaunchError{
		Code:     LaunchBrowserExited,
		Title:    "La app se cerro sola (" + app.Name + ")",
		Msg:      "El navegador se cerro al arrancar. Abre la app otra vez; si se repite, reinicia la TV.",
		TitleEN:  "The app closed by itself (" + app.Name + ")",
		MsgEN:    "The browser closed right after it started. Open the app again; if it repeats, restart the TV.",
		CanRetry: true,
	}, app)
}

// setAppClosedLocked publishes "La app se cerro" for a browser that died in the middle of use.
func (l *Launcher) setAppClosedLocked(app AppEntry) {
	l.setNoticeLocked(&LaunchError{
		Code:     LaunchAppClosed,
		Title:    "La app se cerró (" + app.Name + ")",
		Msg:      "La app se cerró sola. Puedes reintentar o volver al inicio.",
		TitleEN:  "The app closed (" + app.Name + ")",
		MsgEN:    "The app closed by itself. You can retry or go back.",
		CanRetry: true,
	}, app)
}

func (l *Launcher) setNoticeLocked(e *LaunchError, app AppEntry) {
	if l.errSeq == 0 {
		l.errSeq = time.Now().Unix()
	}
	l.errSeq++
	e.Seq = l.errSeq
	e.AppID, e.Name = app.ID, app.Name
	l.lastErr = e
}
