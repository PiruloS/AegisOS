package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"aegis/internal/apps"
	"aegis/internal/arcade"
	"aegis/internal/hardware"
	"aegis/internal/installer"
)

// R3 (B-2): a route that changes something must answer 405 to a plain GET (an <img src> on any web page can send one).
// /api/install/start is left out on purpose: a GET that got through would start a disk install; the remote package's
// postOnlyAPIs guard test covers it.
func TestMutatingRoutesRefuseGET(t *testing.T) {
	tmp := t.TempDir()
	statePath := filepath.Join(tmp, "state.json")
	mux := http.NewServeMux()
	arcade.NewWebManager(arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores")), nil, nil).RegisterRoutes(mux)
	apps.NewLauncher(tmp).RegisterRoutes(mux, func() {}, func() bool { return false }, statePath)
	hardware.NewService(tmp).RegisterRoutes(mux, statePath)
	installer.NewService().RegisterRoutes(mux)
	registerUpdateRoutes(mux, func() bool { return false })
	apps.RegisterThemeRoutes(mux, statePath, func() {})

	mutating := []string{
		"/api/arcade/upload", "/api/arcade/delete", "/api/arcade/scrape", "/api/arcade/usb_import", "/api/arcade/launch",
		"/api/arcade/stop", "/api/arcade/smart_import", "/api/arcade/import_cancel", "/api/arcade/import_bios_dir",
		"/api/apps/custom", "/api/apps/media_server", "/api/apps/install_native", "/api/apps/import_manifest",
		"/api/apps/pending/approve", "/api/apps/pending/reject", "/api/apps/custom/delete", "/api/apps/reorder",
		"/api/apps/launch", "/api/apps/play_youtube", "/api/apps/stop", "/api/apps/config/undo",
		"/api/hw/autodetect", "/api/hw/wifi/connect", "/api/hw/wifi/disconnect", "/api/hw/bt/power", "/api/hw/bt/connect",
		"/api/hw/bt/disconnect", "/api/hw/display/mode", "/api/hw/display/resolution", "/api/hw/display/confirm",
		"/api/hw/display/revert", "/api/hw/audio/select", "/api/hw/audio/volume",
		"/api/theme/apply", "/api/theme/builtin", "/api/theme/undo", "/api/theme/scale", "/api/theme/system_backdrops/toggle",
		"/api/update/apply", "/api/update/confirm", "/api/update/rollback", "/api/update/reboot",
	}
	noBody := map[string]bool{"/api/apps/stop": true, "/api/hw/autodetect": true, "/api/hw/wifi/disconnect": true, "/api/hw/display/confirm": true, "/api/hw/display/revert": true}
	for _, p := range mutating {
		rec := httptest.NewRecorder()
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("GET %s panicked: %v", p, r)
				}
			}()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		}()
		// Handlers that read a JSON body answer 400 to a GET (nothing runs); handlers with no body must say 405.
		if rec.Code != http.StatusMethodNotAllowed && !(rec.Code == http.StatusBadRequest && !noBody[p]) {
			t.Errorf("GET %s = %d, want 405 (or 400 when a body is required)", p, rec.Code)
		}
	}
}
