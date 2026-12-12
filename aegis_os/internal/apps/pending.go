package apps

import (
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"aegis/internal/arcade"
)

// PendingApp is one app a request wants to install, shown to the user before anything runs.
type PendingApp struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`   // webapp | native
	Target string `json:"target"` // package name, file inside the bundle, or URL
}

// PendingInstall is a request to add apps or change settings that waits for the user to accept it on screen.
// Bundles found on a USB drive and native apps from a manifest link never install on their own.
type PendingInstall struct {
	ID         string       `json:"id"`
	Source     string       `json:"source"`
	BundleName string       `json:"bundle_name"`
	Apps       []PendingApp `json:"apps"`
	ConfigKeys []string     `json:"config_keys,omitempty"`
	// ConfigIgnored lists setting values that will be refused as invalid when the request is accepted.
	ConfigIgnored []string `json:"config_ignored,omitempty"`
	Created       int64    `json:"created"`

	dir         string             // bundle folder (USB bundles)
	entries     []ManifestAppEntry // native entries (manifest links)
	manifestURL string
}

var (
	pendingMu   sync.Mutex
	pendingList []*PendingInstall
)

const (
	markerDone   = ".aegis_imported"
	markerData   = ".aegis_data_done"
	markerErrors = ".aegis_import_errors.txt"
)

func pendingAppsFrom(entries []ManifestAppEntry) []PendingApp {
	out := make([]PendingApp, 0, len(entries))
	for _, e := range entries {
		kind := strings.ToLower(strings.TrimSpace(e.Kind))
		target := strings.TrimSpace(e.URL)
		if kind == "native" {
			target = strings.TrimSpace(e.Package)
		} else {
			kind = "webapp"
		}
		out = append(out, PendingApp{Name: e.Name, Kind: kind, Target: target})
	}
	return out
}

func pendingID(p *PendingInstall) string {
	var parts []string
	parts = append(parts, p.Source)
	for _, a := range p.Apps {
		parts = append(parts, a.Kind+":"+a.Target+":"+a.Name)
	}
	parts = append(parts, strings.Join(p.ConfigKeys, ","))
	sum := sha1.Sum([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:4])
}

// QueuePending adds a request unless an identical one already waits. The bool is true when it was new.
func QueuePending(p *PendingInstall) (PendingInstall, bool) {
	pendingMu.Lock()
	defer pendingMu.Unlock()
	p.ID = pendingID(p)
	for _, q := range pendingList {
		if q.ID == p.ID {
			return *q, false
		}
	}
	p.Created = time.Now().Unix()
	pendingList = append(pendingList, p)
	return *p, true
}

// ListPending returns the requests that wait for confirmation, oldest first.
func ListPending() []PendingInstall {
	pendingMu.Lock()
	defer pendingMu.Unlock()
	out := make([]PendingInstall, 0, len(pendingList))
	for _, p := range pendingList {
		out = append(out, *p)
	}
	return out
}

func takePending(id string) (*PendingInstall, bool) {
	pendingMu.Lock()
	defer pendingMu.Unlock()
	for i, p := range pendingList {
		if p.ID == id {
			pendingList = append(pendingList[:i], pendingList[i+1:]...)
			return p, true
		}
	}
	return nil, false
}

func resetPending() {
	pendingMu.Lock()
	pendingList = nil
	pendingMu.Unlock()
}

// RejectPending drops a request. A USB bundle is marked so the same drive is not asked about again.
func RejectPending(id string) error {
	p, ok := takePending(id)
	if !ok {
		return errors.New("pending_not_found")
	}
	if p.dir != "" {
		_ = os.WriteFile(filepath.Join(p.dir, markerDone), []byte("rejected\n"), 0o644)
	}
	return nil
}

// ApprovePending installs what a request listed. Errors of single items are reported in the BundleReport;
// the request is closed either way, so the user is not asked twice.
func ApprovePending(id, statePath string, repo *arcade.Repository) (BundleReport, error) {
	p, ok := takePending(id)
	if !ok {
		return BundleReport{}, errors.New("pending_not_found")
	}
	var rep BundleReport
	var err error
	switch {
	case p.dir != "":
		rep, err = importBundleParts(p.dir, statePath, repo, false, importParts{Apps: true, Config: true})
		if err != nil {
			// Could not even read the bundle: keep the request so the user can try again.
			QueuePending(p)
			return rep, err
		}
		_ = os.WriteFile(filepath.Join(p.dir, markerDone), []byte("ok\n"), 0o644)
	default:
		rep.BundleName = p.BundleName
		for _, e := range p.entries {
			res, ierr := InstallNativePackage(e.Package, e.Name, e.Color, statePath)
			if ierr != nil {
				rep.fail("app "+e.Name, ierr)
				continue
			}
			rep.AppsAdded++
			if res.Warning != "" && len(rep.Warnings) < maxBundleErrors {
				rep.Warnings = append(rep.Warnings, res.Warning)
			}
		}
	}
	return rep, nil
}

// configKeys lists the names of the settings a bundle would change, for the confirmation screen.
func configKeys(c *BundleConfig) []string {
	if c == nil {
		return nil
	}
	var keys []string
	add := func(cond bool, name string) {
		if cond {
			keys = append(keys, name)
		}
	}
	add(c.UITheme != "", "tema")
	add(c.UIScalePct > 0, "tamano de interfaz")
	add(c.OSKMode != "", "teclado en pantalla")
	add(c.CursorMode != "", "cursor")
	add(c.CursorSpeed > 0, "velocidad del cursor")
	add(c.SwitchHDMI720p != nil, "HDMI 720p")
	add(c.UnlimitedRetroFPS != nil, "FPS sin limite")
	add(len(c.AppOrder) > 0, "orden de apps")
	add(len(c.CoreOverrides) > 0, "nucleos por juego")
	add(c.CustomTheme != nil, "tema propio")
	add(c.Wallpapers != nil && (c.Wallpapers.Streaming != "" || c.Wallpapers.Arcade != ""), "fondos")
	add(c.Wallpapers != nil && len(c.Wallpapers.Systems) > 0, "fondos por consola")
	for _, n := range c.WiFi {
		keys = append(keys, "Wi-Fi "+n.SSID)
	}
	sort.Strings(keys)
	return keys
}

// describePending is a one-line summary used in logs.
func describePending(p PendingInstall) string {
	return fmt.Sprintf("%s: %d apps, %d ajustes (%s)", p.BundleName, len(p.Apps), len(p.ConfigKeys), p.Source)
}
