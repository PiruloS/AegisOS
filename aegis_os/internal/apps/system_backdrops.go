package apps

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"aegis/internal/arcade"
)

// Per-console arcade backgrounds. An image the user chose for a console is saved as
// <data>/wallpapers/systems/<key>.png (already scaled to 1280x720, like the other wallpapers). A console without
// an image gets the arcade background tinted with its own color on the TV (arcade.SystemSpec.AccentColor).

const maxSystemBackdrops = 64

// IsSystemBackdropKey reports whether key names a console that can have a background: a known system or "all".
func IsSystemBackdropKey(key string) bool {
	if key == "all" {
		return true
	}
	_, ok := arcade.GetSystemSpec(key)
	return ok
}

// SystemBackdropDir is where the per-console images live.
func SystemBackdropDir(statePath string) string {
	return filepath.Join(dataDirFor(statePath), "wallpapers", "systems")
}

// SystemBackdropPath is the image file of one console (it may not exist).
func SystemBackdropPath(statePath, key string) string {
	return filepath.Join(SystemBackdropDir(statePath), key+".png")
}

// ListSystemBackdrops returns console key -> image path for every console that has its own image.
func ListSystemBackdrops(statePath string) map[string]string {
	out := map[string]string{}
	entries, err := os.ReadDir(SystemBackdropDir(statePath))
	if err != nil {
		return out
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".png") {
			continue
		}
		key := strings.TrimSuffix(name, ".png")
		if IsSystemBackdropKey(key) {
			out[key] = filepath.Join(SystemBackdropDir(statePath), name)
		}
	}
	return out
}

// SystemBackdropsRev changes whenever a console image is added, replaced or removed (the TV reloads its cached
// backgrounds then; a replaced image keeps the same file name, so the name alone is not enough).
func SystemBackdropsRev(statePath string) int64 {
	var rev int64
	for _, p := range ListSystemBackdrops(statePath) {
		if fi, err := os.Stat(p); err == nil {
			rev += fi.ModTime().UnixNano()%1_000_000_007 + fi.Size()
		}
	}
	return rev
}

// SystemAccents returns console key -> its color ("#RRGGBB"), the tint used when a console has no image.
func SystemAccents() map[string]string {
	out := map[string]string{"all": "#94A3B8"}
	for _, s := range arcade.SystemsOrder {
		if s.AccentColor != "" {
			out[s.Key] = s.AccentColor
		}
	}
	return out
}

// SaveSystemBackdrop stores raw (png or jpg, up to 16 MB) as the background of one console.
func SaveSystemBackdrop(statePath, key string, raw []byte) (string, error) {
	if !IsSystemBackdropKey(key) {
		return "", errors.New("consola desconocida")
	}
	if len(raw) == 0 || len(raw) > 16<<20 {
		return "", errors.New("la imagen esta vacia o pesa mas de 16 MB")
	}
	if _, exists := ListSystemBackdrops(statePath)[key]; !exists && len(ListSystemBackdrops(statePath)) >= maxSystemBackdrops {
		return "", errors.New("demasiados fondos de consola")
	}
	out := SystemBackdropPath(statePath, key)
	if err := SaveWallpaperPNG(raw, out); err != nil {
		return "", err
	}
	return out, nil
}

// DeleteSystemBackdrop removes the image of one console; the TV goes back to the tinted arcade background.
func DeleteSystemBackdrop(statePath, key string) error {
	if !IsSystemBackdropKey(key) {
		return errors.New("consola desconocida")
	}
	err := os.Remove(SystemBackdropPath(statePath, key))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
