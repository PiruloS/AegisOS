package apps

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

// BundleWiFi is one wireless network a bundle asks the device to join. The password is optional (open network).
type BundleWiFi struct {
	SSID string `json:"ssid"`
	PSK  string `json:"psk,omitempty"`
	// Secured marks a network that needs a password the export left out; the importer skips it and says so.
	Secured bool `json:"secured,omitempty"`
}

// ApplyWiFi joins a network. aegisd sets it to the hardware service; when nil, Wi-Fi entries are reported as not applied.
var ApplyWiFi func(ssid, psk string) error

const (
	maxAppOrderEntries = 200
	maxCoreOverrides   = 500
	maxWiFiNetworks    = 10
)

var (
	coreNameRe = regexp.MustCompile(`^[A-Za-z0-9_.+-]{1,80}_libretro\.so$`)
	appIDRe    = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)
)

func printableASCII(s string) bool {
	for _, r := range s {
		if r < 0x20 || r > 0x7e {
			return false
		}
	}
	return true
}

// validateBundleConfig keeps only the settings that make sense and lists, in plain words, each value it dropped.
// It never changes a value into another one: a bad value is refused, not "fixed".
func validateBundleConfig(c *BundleConfig) (BundleConfig, []string) {
	var out BundleConfig
	var notes []string
	if c == nil {
		return out, nil
	}
	ignore := func(format string, args ...any) { notes = append(notes, fmt.Sprintf(format, args...)) }

	if c.UITheme != "" {
		if state.IsValidTheme(c.UITheme) {
			out.UITheme = strings.ToLower(strings.TrimSpace(c.UITheme))
		} else {
			ignore("tema %q no existe (opciones: aegis, emerald, amber, mono)", c.UITheme)
		}
	}
	if c.CustomTheme != nil {
		if t, err := state.ValidateThemeColors(c.CustomTheme); err == nil {
			out.CustomTheme = &t
		} else {
			ignore("tema propio no aceptado: %v", err)
		}
	}
	if c.UIScalePct != 0 {
		if state.IsValidScalePct(c.UIScalePct) {
			out.UIScalePct = c.UIScalePct
		} else {
			ignore("tamano de interfaz %d no existe (de 80 a 130, de 5 en 5)", c.UIScalePct)
		}
	}
	if c.OSKMode != "" {
		if state.IsValidOSKMode(c.OSKMode) {
			out.OSKMode = strings.ToLower(strings.TrimSpace(c.OSKMode))
		} else {
			ignore("teclado en pantalla %q no existe (opciones: auto, always, off)", c.OSKMode)
		}
	}
	if c.CursorMode != "" {
		if state.IsValidCursorMode(c.CursorMode) {
			out.CursorMode = strings.ToLower(strings.TrimSpace(c.CursorMode))
		} else {
			ignore("cursor %q no existe (opciones: auto, always, hidden)", c.CursorMode)
		}
	}
	if c.CursorSpeed != 0 {
		if state.IsValidCursorSpeed(c.CursorSpeed) {
			out.CursorSpeed = c.CursorSpeed
		} else {
			ignore("velocidad del cursor %d fuera del rango 1 a 5", c.CursorSpeed)
		}
	}
	out.SwitchHDMI720p = c.SwitchHDMI720p
	out.UnlimitedRetroFPS = c.UnlimitedRetroFPS

	if len(c.AppOrder) > 0 {
		seen := map[string]bool{}
		for _, id := range c.AppOrder {
			id = strings.TrimSpace(id)
			switch {
			case !appIDRe.MatchString(id):
				ignore("id de app %q no es valido", id)
			case seen[id]:
			case len(out.AppOrder) >= maxAppOrderEntries:
				ignore("orden de apps: se ignoran las entradas despues de %d", maxAppOrderEntries)
			default:
				seen[id] = true
				out.AppOrder = append(out.AppOrder, id)
			}
		}
	}

	if len(c.CoreOverrides) > 0 {
		keys := make([]string, 0, len(c.CoreOverrides))
		for k := range c.CoreOverrides {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out.CoreOverrides = map[string]string{}
		for _, k := range keys {
			v := strings.TrimSpace(c.CoreOverrides[k])
			sys, file, ok := strings.Cut(k, ":")
			sys, file = strings.TrimSpace(sys), strings.TrimSpace(file)
			if _, known := arcade.GetSystemSpec(sys); !ok || !known {
				ignore("nucleo para %q: la consola no existe", k)
				continue
			}
			if file == "" || len(file) > 200 || file == ".." || strings.ContainsAny(file, `/\`) {
				ignore("nucleo para %q: nombre de juego no valido", k)
				continue
			}
			if !strings.EqualFold(v, "auto") && !coreNameRe.MatchString(v) {
				ignore("nucleo %q para %q no es un nombre de nucleo valido (algo_libretro.so)", v, k)
				continue
			}
			if len(out.CoreOverrides) >= maxCoreOverrides {
				ignore("nucleos por juego: se ignoran los que pasan de %d", maxCoreOverrides)
				break
			}
			out.CoreOverrides[state.CoreOverrideKey(sys, file)] = v
		}
		if len(out.CoreOverrides) == 0 {
			out.CoreOverrides = nil
		}
	}

	for _, n := range c.WiFi {
		ssid := strings.TrimSpace(n.SSID)
		switch {
		case n.Secured && n.PSK == "":
			ignore("wifi %q: el paquete no trae la clave. Conectala a mano en Ajustes", ssid)
		case ssid == "" || len(ssid) > 32 || !printableASCII(ssid):
			ignore("wifi %q: el nombre debe tener 1 a 32 letras o numeros simples", n.SSID)
		case n.PSK != "" && (len(n.PSK) < 8 || len(n.PSK) > 63 || !printableASCII(n.PSK)):
			ignore("wifi %q: la clave debe tener 8 a 63 caracteres", ssid)
		case len(out.WiFi) >= maxWiFiNetworks:
			ignore("wifi: se ignoran las redes despues de %d", maxWiFiNetworks)
		default:
			out.WiFi = append(out.WiFi, BundleWiFi{SSID: ssid, PSK: n.PSK})
		}
	}
	if c.Wallpapers != nil {
		var wp BundleWallpapers
		check := func(label, rel string) string {
			if rel == "" {
				return ""
			}
			ext := strings.ToLower(filepath.Ext(rel))
			if _, ok := arcade.SafeJoin("x", rel); !ok || (ext != ".png" && ext != ".jpg" && ext != ".jpeg") {
				ignore("fondo %s: %q no es una imagen png o jpg dentro del paquete", label, rel)
				return ""
			}
			return rel
		}
		wp.Streaming = check("de streaming", c.Wallpapers.Streaming)
		wp.Arcade = check("de arcade", c.Wallpapers.Arcade)
		for key, rel := range c.Wallpapers.Systems {
			k := strings.ToLower(strings.TrimSpace(key))
			switch {
			case !IsSystemBackdropKey(k):
				ignore("fondo de consola %q: esa consola no existe", key)
			case len(wp.Systems) >= maxSystemBackdrops:
				ignore("fondo de consola %q: el paquete trae demasiados fondos (maximo %d)", key, maxSystemBackdrops)
			default:
				if r := check("de "+k, rel); r != "" {
					if wp.Systems == nil {
						wp.Systems = map[string]string{}
					}
					wp.Systems[k] = r
				}
			}
		}
		if wp.Streaming != "" || wp.Arcade != "" || len(wp.Systems) > 0 {
			out.Wallpapers = &wp
		}
	}
	return out, notes
}

// backupPath is where applyBundleConfig keeps the settings it replaced, so the user can undo the import.
func backupPath(statePath string) string { return statePath + ".before_bundle" }

// applyBundleConfig saves the validated settings. It first copies the current state to backupPath. Wi-Fi joins
// come last and only warn when they fail (a network that is out of range is not a reason to undo the rest).
func applyBundleConfig(statePath, rootDir string, cfg BundleConfig, rep *BundleReport) {
	st := state.Load(statePath)
	if err := state.SaveAtomic(st, backupPath(statePath)); err != nil {
		rep.Warnings = append(rep.Warnings, "no se pudo guardar la copia para deshacer los ajustes: "+err.Error())
	}
	if cfg.UITheme != "" {
		st.UITheme = cfg.UITheme
	}
	if cfg.CustomTheme != nil {
		st.CustomTheme = cfg.CustomTheme
		st.UITheme = "custom"
	}
	if cfg.UIScalePct != 0 {
		st.UIScalePct = cfg.UIScalePct
	}
	if cfg.OSKMode != "" {
		st.OSKMode = cfg.OSKMode
	}
	if cfg.CursorMode != "" {
		st.CursorMode = cfg.CursorMode
	}
	if cfg.CursorSpeed != 0 {
		st.CursorSpeed = cfg.CursorSpeed
	}
	if cfg.SwitchHDMI720p != nil {
		st.SwitchHDMI720p = *cfg.SwitchHDMI720p
	}
	if cfg.UnlimitedRetroFPS != nil {
		st.UnlimitedRetroFPS = *cfg.UnlimitedRetroFPS
	}
	if len(cfg.AppOrder) > 0 {
		st.AppOrder = cfg.AppOrder
	}
	if len(cfg.CoreOverrides) > 0 {
		if st.CoreOverrides == nil {
			st.CoreOverrides = map[string]string{}
		}
		for k, v := range cfg.CoreOverrides {
			if strings.EqualFold(v, "auto") {
				delete(st.CoreOverrides, k)
			} else {
				st.CoreOverrides[k] = v
			}
		}
	}
	if err := state.SaveAtomic(st, statePath); err != nil {
		rep.fail("config", err)
		return
	}
	rep.ConfigSaved = true
	applyWallpapers(statePath, rootDir, cfg.Wallpapers, rep)

	for _, n := range cfg.WiFi {
		switch {
		case ApplyWiFi == nil:
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("wifi %q no se configuro: este equipo no tiene Wi-Fi disponible", n.SSID))
		default:
			if err := ApplyWiFi(n.SSID, n.PSK); err != nil {
				rep.Warnings = append(rep.Warnings, fmt.Sprintf("wifi %q no se pudo conectar: %v", n.SSID, err))
			}
		}
	}
}

// UndoBundleConfig puts the settings an import changed back to what they were before it. Apps, favorites and
// recent games added since are kept; Wi-Fi networks are not removed.
func UndoBundleConfig(statePath string) error {
	defer undoBundlePads(statePath)
	bp := backupPath(statePath)
	if _, err := os.Stat(bp); err != nil {
		return errors.New("no_backup")
	}
	old := state.Load(bp)
	cur := state.Load(statePath)
	cur.UITheme = old.UITheme
	cur.CustomTheme = old.CustomTheme
	cur.UIScalePct = old.UIScalePct
	cur.OSKMode = old.OSKMode
	cur.CursorMode = old.CursorMode
	cur.CursorSpeed = old.CursorSpeed
	cur.SwitchHDMI720p = old.SwitchHDMI720p
	cur.UnlimitedRetroFPS = old.UnlimitedRetroFPS
	cur.AppOrder = old.AppOrder
	cur.CoreOverrides = old.CoreOverrides
	if err := state.SaveAtomic(cur, statePath); err != nil {
		return err
	}
	return os.Remove(bp)
}

// applyWallpapers installs the background images of a bundle. A bad image only warns.
func applyWallpapers(statePath, rootDir string, wp *BundleWallpapers, rep *BundleReport) {
	if wp == nil {
		return
	}
	apply := func(rel, mode string) {
		if rel == "" {
			return
		}
		disk, ok := arcade.SafeJoin(rootDir, rel)
		if !ok {
			return
		}
		info, err := os.Stat(disk)
		if err != nil || info.IsDir() || info.Size() > 16<<20 {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("fondo %s: no se encontro la imagen o pesa mas de 16 MB", rel))
			return
		}
		raw, err := os.ReadFile(disk)
		if err == nil {
			out := filepath.Join(dataDirFor(statePath), "wallpapers", "bg_"+mode+".png")
			if err = SaveWallpaperPNG(raw, out); err == nil {
				if mode == "arcade" {
					state.SetWallpapers(statePath, "", out, false, false)
				} else {
					state.SetWallpapers(statePath, out, "", false, false)
				}
				rep.WallpapersSet++
			}
		}
		if err != nil {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("fondo %s: %v", rel, err))
		}
	}
	apply(wp.Streaming, "streaming")
	apply(wp.Arcade, "arcade")
	for key, rel := range wp.Systems {
		disk, ok := arcade.SafeJoin(rootDir, rel)
		if !ok {
			continue
		}
		info, err := os.Stat(disk)
		if err != nil || info.IsDir() || info.Size() > 16<<20 {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("fondo de %s: no se encontro la imagen o pesa mas de 16 MB", key))
			continue
		}
		raw, err := os.ReadFile(disk)
		if err == nil {
			_, err = SaveSystemBackdrop(statePath, key, raw)
		}
		if err != nil {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("fondo de %s: %v", key, err))
			continue
		}
		rep.WallpapersSet++
	}
}
