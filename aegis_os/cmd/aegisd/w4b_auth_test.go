package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// M-2: apply, rollback, reboot and confirm need loopback or an active PIN; reboot is refused while a job runs.
func TestUpdateHTTPNeedsLoopbackOrPIN(t *testing.T) {
	post := func(pin bool, remote, path string) *httptest.ResponseRecorder {
		mux := http.NewServeMux()
		registerUpdateRoutes(mux, func() bool { return pin })
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	for _, p := range []string{"/api/update/apply", "/api/update/rollback", "/api/update/reboot", "/api/update/confirm"} {
		if w := post(false, "192.168.1.9:5555", p); w.Code != http.StatusForbidden {
			t.Errorf("%s desde la red sin PIN: %d", p, w.Code)
		}
		if w := post(true, "192.168.1.9:5555", p); w.Code == http.StatusForbidden {
			t.Errorf("%s con PIN activo no debe dar 403", p)
		}
	}
	updSvc.mu.Lock()
	updSvc.job.Running = true
	updSvc.mu.Unlock()
	defer func() {
		updSvc.mu.Lock()
		updSvc.job.Running = false
		updSvc.mu.Unlock()
	}()
	w := post(false, "127.0.0.1:4000", "/api/update/reboot")
	if !strings.Contains(w.Body.String(), "update_busy") {
		t.Errorf("reboot con un trabajo en marcha: %s", w.Body.String())
	}
}
