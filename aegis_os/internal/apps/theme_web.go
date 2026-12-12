package apps

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

// ThemePreset is one theme of the gallery. The same themes ship as importable packages in themes/<ID>/
// (themes_shipped_test.go checks that both stay equal).
type ThemePreset struct {
	ID          string            `json:"id"`
	Description string            `json:"description"`
	Colors      state.ThemeColors `json:"colors"`
}

// ThemeGallery lists the ready-made themes the web editor offers.
var ThemeGallery = []ThemePreset{
	{"synthwave", "Tema oscuro violeta con rosa y cian. Fondo gris-violeta (no negro puro), acentos suaves y texto de alto contraste para verse bien a 3 metros.",
		state.ThemeColors{Name: "Synthwave Noche", BgTop: "#120a24", BgBottom: "#070510", Primary: "#ff5fb0", Arcade: "#3fd9f2",
			CardBg: "#1a1236e6", PanelBg: "#140d2bd6", PillBg: "#1c1440ea", Border: "#5b3f9ad7"}},
	{"nord", "Azul hielo calmado, inspirado en la paleta Nord. Bajo brillo para noches largas.",
		state.ThemeColors{Name: "Nord Polar", BgTop: "#2e3440", BgBottom: "#1f232b", Primary: "#88c0d0", Arcade: "#a3be8c",
			CardBg: "#2b303be6", PanelBg: "#262a33d6", PillBg: "#2e3440ea", Border: "#4c566ad7"}},
	{"dracula", "Morado oscuro con rosa y verde, inspirado en la paleta Dracula.",
		state.ThemeColors{Name: "Dracula", BgTop: "#1e1f29", BgBottom: "#14151c", Primary: "#ff79c6", Arcade: "#50fa7b",
			CardBg: "#21222ce6", PanelBg: "#1b1c25d6", PillBg: "#262734ea", Border: "#44475ad7"}},
	{"ambar_retro", "Monitor de fosforo ambar de los 80: negro calido y naranja suave.",
		state.ThemeColors{Name: "Ambar Retro", BgTop: "#14100a", BgBottom: "#0a0805", Primary: "#ffb347", Arcade: "#ffd27f",
			CardBg: "#1c160ee6", PanelBg: "#17120cd6", PillBg: "#201910ea", Border: "#5a4428d7"}},
}

// builtinThemes are the palettes compiled into the TV.
var builtinThemes = []map[string]string{
	{"id": "aegis", "name": "Aegis Classic"},
	{"id": "emerald", "name": "Esmeralda"},
	{"id": "amber", "name": "Ambar Pro"},
	{"id": "mono", "name": "Mono Grafito"},
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if code != http.StatusOK {
		w.WriteHeader(code)
	}
	_ = json.NewEncoder(w).Encode(v)
}

func themeStatus(statePath string) map[string]any {
	st := state.Load(statePath)
	var cur any
	if st.CustomTheme != nil {
		cur = st.CustomTheme
	}
	_, hasUndo := statFile(state.ThemeBackupPath(statePath))
	return map[string]any{
		"ok":         true,
		"ui_theme":   st.UITheme,
		"current":    cur,
		"defaults":   state.DefaultThemeColors,
		"text":       state.ThemeTextColor,
		"muted":      state.ThemeMutedColor,
		"gallery":    ThemeGallery,
		"builtin":    builtinThemes,
		"can_undo":   hasUndo,
		"scale_pct":  st.UIScalePct,
		"scale_min":  state.MinScalePct,
		"scale_max":  state.MaxScalePct,
		"scale_step": state.StepScalePct,
		// Per-console backgrounds: which consoles exist (with their color) and which have their own image.
		"bg_per_system": state.EffectiveBgPerSystem(st),
		"systems":       systemBackdropList(statePath),
	}
}

// systemBackdropList is the console list of the editor: key, name, color and whether it has its own image.
func systemBackdropList(statePath string) []map[string]any {
	have := ListSystemBackdrops(statePath)
	acc := SystemAccents()
	out := []map[string]any{{"key": "all", "label": "Todas las ROMs", "accent": acc["all"], "has_image": have["all"] != ""}}
	for _, s := range arcade.SystemsOrder {
		out = append(out, map[string]any{"key": s.Key, "label": s.Label, "accent": acc[s.Key], "has_image": have[s.Key] != ""})
	}
	return out
}

// RegisterThemeRoutes adds the theme editor page (/theme) and its API. Every route sits behind the pairing PIN
// like the rest of the web pages (remote.Server.requireAuth). Changes are only accepted with POST.
func RegisterThemeRoutes(mux *http.ServeMux, statePath string, onChange func()) {
	changed := func() {
		if onChange != nil {
			onChange()
		}
	}
	post := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
			return false
		}
		return true
	}
	mux.HandleFunc("/theme", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(themeEditorHTML))
	})
	mux.HandleFunc("/api/theme", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, themeStatus(statePath))
	})
	// Measures a theme without saving it (the editor calls this so its numbers match the TV rules exactly).
	mux.HandleFunc("/api/theme/check", func(w http.ResponseWriter, r *http.Request) {
		if !post(w, r) {
			return
		}
		var t state.ThemeColors
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&t); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		clean, err := state.ValidateThemeColors(&t)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		checks, err := state.CheckThemeContrast(clean)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "checks": checks})
	})
	mux.HandleFunc("/api/theme/apply", func(w http.ResponseWriter, r *http.Request) {
		if !post(w, r) {
			return
		}
		var t state.ThemeColors
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&t); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		_, checks, err := state.SaveCustomTheme(statePath, t)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error(), "checks": checks})
			return
		}
		changed()
		out := themeStatus(statePath)
		out["checks"] = checks
		writeJSON(w, http.StatusOK, out)
	})
	mux.HandleFunc("/api/theme/builtin", func(w http.ResponseWriter, r *http.Request) {
		if !post(w, r) {
			return
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		id := strings.ToLower(strings.TrimSpace(req.ID))
		if !state.IsValidTheme(id) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "tema desconocido"})
			return
		}
		state.SetUIPrefs(statePath, id, nil, nil, nil, 0, "")
		changed()
		writeJSON(w, http.StatusOK, themeStatus(statePath))
	})
	mux.HandleFunc("/api/theme/undo", func(w http.ResponseWriter, r *http.Request) {
		if !post(w, r) {
			return
		}
		if _, err := state.UndoCustomTheme(statePath); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		changed()
		writeJSON(w, http.StatusOK, themeStatus(statePath))
	})
	mux.HandleFunc("/api/theme/scale", func(w http.ResponseWriter, r *http.Request) {
		if !post(w, r) {
			return
		}
		var req struct {
			Pct int `json:"pct"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil || !state.IsValidScalePct(req.Pct) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "tamano no valido (de 80 a 130, de 5 en 5)"})
			return
		}
		state.SetUIPrefs(statePath, "", nil, nil, nil, req.Pct, "")
		changed()
		writeJSON(w, http.StatusOK, themeStatus(statePath))
	})
	// Per-console arcade backgrounds: POST multipart (system, file) to set one, or system + reset=1 to remove it;
	// POST JSON {"enabled": bool} to /api/theme/system_backdrops/toggle turns the feature on or off.
	mux.HandleFunc("/api/theme/system_backdrop", func(w http.ResponseWriter, r *http.Request) {
		if !post(w, r) {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 17<<20)
		if err := r.ParseMultipartForm(17 << 20); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "la imagen pesa mas de 16 MB o el envio esta roto"})
			return
		}
		key := strings.ToLower(strings.TrimSpace(r.FormValue("system")))
		if !IsSystemBackdropKey(key) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "consola desconocida"})
			return
		}
		if r.FormValue("reset") == "1" {
			if err := DeleteSystemBackdrop(statePath, key); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
				return
			}
			changed()
			writeJSON(w, http.StatusOK, themeStatus(statePath))
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "falta la imagen"})
			return
		}
		raw, _ := io.ReadAll(io.LimitReader(file, 16<<20+1))
		_ = file.Close()
		if _, err := SaveSystemBackdrop(statePath, key, raw); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		changed()
		writeJSON(w, http.StatusOK, themeStatus(statePath))
	})
	// The image of one console, for the thumbnail of the editor. The key is checked against the console list and
	// the file name is built here, so no path from the request reaches the disk.
	mux.HandleFunc("/api/theme/system_backdrop/image", func(w http.ResponseWriter, r *http.Request) {
		key := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("system")))
		if !IsSystemBackdropKey(key) {
			http.NotFound(w, r)
			return
		}
		p, ok := ListSystemBackdrops(statePath)[key]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, p)
	})
	mux.HandleFunc("/api/theme/system_backdrops/toggle", func(w http.ResponseWriter, r *http.Request) {
		if !post(w, r) {
			return
		}
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid json"})
			return
		}
		state.SetBgPerSystem(statePath, req.Enabled)
		changed()
		writeJSON(w, http.StatusOK, themeStatus(statePath))
	})
	// Package to copy to a USB drive and import on another Aegis box (the same format as themes/<id>/).
	mux.HandleFunc("/api/theme/export", func(w http.ResponseWriter, r *http.Request) {
		st := state.Load(statePath)
		if st.CustomTheme == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "no hay tema propio guardado"})
			return
		}
		name := st.CustomTheme.Name
		if name == "" {
			name = "Mi tema"
		}
		bundle := map[string]any{
			"name":        name,
			"description": "Tema creado en el editor web de Aegis OS",
			"config":      map[string]any{"custom_theme": st.CustomTheme},
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="aegis_bundle.json"`)
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(bundle)
	})
}
