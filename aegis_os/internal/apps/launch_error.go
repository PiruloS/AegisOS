package apps

import "time"

// Launch error codes of a web app. Names are a contract with the TV: do not rename.
const (
	LaunchBrowserExited = "browser_exited" // the browser ended by itself within earlyExitWindow of the start
)

// earlyExitWindow is how long after the start an exit nobody asked for still counts as "the app failed to start".
// It is a variable so tests can shorten it.
var earlyExitWindow = 10 * time.Second

// LaunchError tells the TV why the last web app did not stay open. Seq grows with every error (it starts from the
// daemon start time, so it also grows across restarts): the TV shows a notice when Seq changes.
// Same shape as arcade.LaunchError, plus English text (title_en, msg_en).
type LaunchError struct {
	Seq     int64  `json:"seq"`
	Code    string `json:"code"`
	Title   string `json:"title"`
	Msg     string `json:"msg"`
	TitleEN string `json:"title_en"`
	MsgEN   string `json:"msg_en"`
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
	if l.errSeq == 0 {
		l.errSeq = time.Now().Unix()
	}
	l.errSeq++
	l.lastErr = &LaunchError{
		Seq: l.errSeq, Code: LaunchBrowserExited,
		Title:   "La app se cerro sola (" + app.Name + ")",
		Msg:     "El navegador se cerro al arrancar. Abre la app otra vez; si se repite, reinicia la TV.",
		TitleEN: "The app closed by itself (" + app.Name + ")",
		MsgEN:   "The browser closed right after it started. Open the app again; if it repeats, restart the TV.",
		AppID:   app.ID, Name: app.Name,
	}
}
