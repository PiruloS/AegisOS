package arcade

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWebImportButtonsAndBiosDirEndpoint(t *testing.T) {
	repo := testRepo(t)
	mux := http.NewServeMux()
	NewWebManager(repo, nil, nil).RegisterRoutes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/arcade", nil))
	for _, s := range []string{"Importar ROMs y carátulas", "Solo buscar carátulas", "Importar BIOS de esta carpeta", "/api/arcade/import_progress"} {
		if !strings.Contains(rec.Body.String(), s) {
			t.Errorf("la página no tiene %q", s)
		}
	}
	pack := filepath.Join(t.TempDir(), "BIOs")
	put(t, pack, "DC/naomi.zip", "z")
	put(t, pack, "setup.exe", "MZ")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/arcade/import_bios_dir?dir="+pack, nil))
	if rec.Code != 200 {
		t.Fatalf("bios_dir: %d %s", rec.Code, rec.Body.String())
	}
	var p ImportProgress
	for i := 0; i < 200; i++ {
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/arcade/import_progress", nil))
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		if !p.Active && p.Phase == "listo" && p.BiosResult != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if p.BiosResult == nil || p.BiosResult.Copied != 1 || p.BiosResult.Ignored != 1 {
		t.Fatalf("resultado: %+v", p)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/arcade/import_bios_dir?dir="+filepath.Join(pack, "nada"), nil))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "not_a_directory") {
		t.Errorf("carpeta mala: %d %s", rec.Code, rec.Body.String())
	}
}
