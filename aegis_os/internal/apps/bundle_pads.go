package apps

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"aegis/internal/arcade"
)

// Pad settings (pads.json: own mappings, swap A/B, player order) travel in a bundle as settings/pads.json.
// The file is checked entry by entry on import: the same rules as the pad commands of the daemon.

const bundlePadsRel = "settings/pads.json"

const maxPadsFile = 256 << 10

func padsPathFor(statePath string) string { return filepath.Join(filepath.Dir(statePath), "pads.json") }

func padsBackupPath(statePath string) string { return padsPathFor(statePath) + ".before_bundle" }

// cleanPadSettings keeps the valid entries of a pads.json and lists, in plain words, each one it dropped.
func cleanPadSettings(in arcade.PadSettings) (arcade.PadSettings, []string) {
	out := arcade.PadSettings{SwapAB: in.SwapAB, Pads: map[string]arcade.PadEntry{}}
	var notes []string
	for guid, e := range in.Pads {
		g, err := arcade.NormalizeGUID(guid)
		if err != nil {
			notes = append(notes, fmt.Sprintf("mando %q: identificador no valido", guid))
			continue
		}
		if m := strings.TrimSpace(e.Mapping); m != "" {
			clean, merr := arcade.ValidateMapping(m)
			if merr != nil {
				notes = append(notes, fmt.Sprintf("mando %q: mapeo no valido", e.Name))
				continue
			}
			e.Mapping = clean
		}
		if len(e.Name) > 80 {
			e.Name = e.Name[:80]
		}
		out.Pads[g] = e
	}
	for i, g := range in.Order {
		if i >= 4 {
			break
		}
		if strings.TrimSpace(g) == "" {
			out.Order = append(out.Order, "")
			continue
		}
		if n, err := arcade.NormalizeGUID(g); err == nil {
			out.Order = append(out.Order, n)
		} else {
			notes = append(notes, "orden de jugadores: identificador no valido")
			out.Order = append(out.Order, "")
		}
	}
	return out, notes
}

// applyBundlePads writes the pad settings of a bundle. The file that was there is kept as pads.json.before_bundle
// (UndoBundleConfig puts it back). A bad file only warns: the rest of the import is already done.
func applyBundlePads(statePath, rootDir, rel string, rep *BundleReport) {
	disk, ok := arcade.SafeJoin(rootDir, rel)
	if !ok {
		rep.Warnings = append(rep.Warnings, "mandos: ruta no permitida en el paquete")
		return
	}
	info, err := os.Stat(disk)
	if err != nil || info.IsDir() || info.Size() > maxPadsFile {
		rep.Warnings = append(rep.Warnings, "mandos: no se encontro pads.json o pesa mas de 256 KB")
		return
	}
	raw, err := os.ReadFile(disk)
	var in arcade.PadSettings
	if err != nil || json.Unmarshal(raw, &in) != nil {
		rep.Warnings = append(rep.Warnings, "mandos: pads.json no se pudo leer")
		return
	}
	clean, notes := cleanPadSettings(in)
	rep.ConfigIgnored = append(rep.ConfigIgnored, notes...)
	out, _ := json.MarshalIndent(clean, "", "  ")
	dst := padsPathFor(statePath)
	// Same lock as PadStore.Update: the copy for undo and the write cannot meet a pad change half way.
	var werr error
	arcade.WithPadsLock(func() {
		if _, err := os.Stat(dst); err == nil {
			if cerr := copyFileExact(dst, padsBackupPath(statePath)); cerr != nil {
				rep.Warnings = append(rep.Warnings, "mandos: no se pudo guardar la copia para deshacer: "+cerr.Error())
			}
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			werr = err
			return
		}
		tmp := dst + ".tmp"
		if err := os.WriteFile(tmp, append(out, '\n'), 0o644); err != nil {
			werr = err
			return
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			werr = err
		}
	})
	if werr != nil {
		rep.fail("mandos", werr)
		return
	}
	rep.PadsSaved = true
}

// undoBundlePads puts back the pad settings an import replaced (nothing to do when it did not touch them).
func undoBundlePads(statePath string) {
	bp := padsBackupPath(statePath)
	if _, err := os.Stat(bp); err != nil {
		return
	}
	arcade.WithPadsLock(func() {
		if err := os.Rename(bp, padsPathFor(statePath)); err != nil {
			logWriteErr(err)
		}
	})
}
