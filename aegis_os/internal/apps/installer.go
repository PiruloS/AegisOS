package apps

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"aegis/internal/state"
)

var safePkgNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+-]{0,63}$`)

const (
	maxManifestBytes   = 1 << 20
	maxManifestEntries = 200
)

// ManifestAppEntry represents one entry in a user-provided JSON app catalog.
type ManifestAppEntry struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Tag   string `json:"tag,omitempty"`
	Color string `json:"color,omitempty"`
	Kind  string `json:"kind,omitempty"` // webapp | native
	URL   string `json:"url,omitempty"`
	// Widevine720p: the app needs the HDMI output at 720p (Netflix, Disney+, Max, Prime Video).
	Widevine720p bool   `json:"widevine_720p,omitempty"`
	Package      string `json:"package,omitempty"` // TCZ package or local binary/AppImage path
	// SHA256, when present, is checked against a file that ships inside the bundle before it is copied or installed.
	SHA256 string `json:"sha256,omitempty"`
}

// InstallResult is what InstallNativeAppDetailed returns on success.
type InstallResult struct {
	App   state.CustomWebApp
	State state.State
	// Warning is set when the app was installed but something minor failed (for example it will not reload after a reboot).
	Warning string
}

// InstallNativeApp installs a Tiny Core .tcz package (via tce-load) or registers a local binary / .AppImage
// into state.CustomApps so it appears in the Aegis Launcher. It trusts its caller: use InstallNativePackage for
// package names that come from the network or from a manifest.
func InstallNativeApp(pkgOrPath, rawName, rawColor, statePath string) (state.CustomWebApp, state.State, error) {
	res, err := InstallNativeAppDetailed(pkgOrPath, rawName, rawColor, statePath)
	return res.App, res.State, err
}

// InstallNativePackage installs a Tiny Core package by name only. Paths are refused, so a remote manifest
// cannot register an arbitrary program of this machine as an app.
func InstallNativePackage(pkg, rawName, rawColor, statePath string) (InstallResult, error) {
	name := strings.TrimSuffix(strings.TrimSpace(pkg), ".tcz")
	if !safePkgNameRe.MatchString(name) {
		return InstallResult{}, errors.New("native_path_not_allowed: solo se aceptan nombres de paquete .tcz, no rutas")
	}
	return InstallNativeAppDetailed(name, rawName, rawColor, statePath)
}

// InstallNativeAppDetailed is InstallNativeApp with the extra warning information.
func InstallNativeAppDetailed(pkgOrPath, rawName, rawColor, statePath string) (InstallResult, error) {
	target := strings.TrimSpace(pkgOrPath)
	if target == "" {
		return InstallResult{}, errors.New("empty_package_or_path")
	}

	execPath := ""
	tag := "App Nativa"
	warning := ""

	if info, err := os.Stat(target); err == nil && !info.IsDir() {
		abs, aerr := filepath.Abs(target)
		if aerr == nil {
			execPath = abs
		} else {
			execPath = target
		}
		_ = os.Chmod(execPath, 0o755)
		if strings.HasSuffix(strings.ToLower(execPath), ".appimage") {
			tag = "AppImage"
		}
	} else {
		pkg := strings.TrimSuffix(target, ".tcz")
		if !safePkgNameRe.MatchString(pkg) {
			return InstallResult{}, errors.New("invalid_package_name")
		}
		w, err := installTcz(pkg)
		if err != nil {
			if errors.Is(err, errTceMissing) {
				return InstallResult{}, err
			}
			return InstallResult{}, fmt.Errorf("tce_load_failed: %w", err)
		}
		warning = w
		tag = "TCZ"
		for _, cand := range []string{
			filepath.Join("/usr/local/bin", pkg),
			filepath.Join("/usr/bin", pkg),
			pkg,
		} {
			if p, lerr := lookPath(cand); lerr == nil {
				execPath = p
				break
			}
		}
		if execPath == "" {
			execPath = pkg
		}
	}

	name := strings.TrimSpace(rawName)
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(target), filepath.Ext(target))
	}
	if len(name) > 24 {
		name = strings.TrimSpace(name[:24])
	}
	idBase := strings.ToLower(regexp.MustCompile(`[^a-zA-Z0-9]+`).ReplaceAllString(name, "_"))
	idBase = strings.Trim(idBase, "_")
	if idBase == "" {
		idBase = "app"
	}
	short := strings.ToUpper(name)
	if len(short) > 3 {
		short = short[:3]
	}
	col := strings.TrimSpace(rawColor)
	if col == "" {
		col = "#E07A5F"
	}

	capp := state.CustomWebApp{
		ID:       "nat_" + idBase,
		Name:     name,
		Short:    short,
		Tag:      tag,
		ColorHex: col,
		Kind:     "native",
		ExecPath: execPath,
	}
	st := state.AddCustomApp(statePath, capp)
	return InstallResult{App: capp, State: st, Warning: warning}, nil
}

// ManifestReport summarizes one manifest import.
type ManifestReport struct {
	Added   int      `json:"added"`   // web apps registered right away
	Pending int      `json:"pending"` // native apps waiting for the user's confirmation
	Failed  int      `json:"failed"`
	Errors  []string `json:"errors,omitempty"`
	// PendingID names the confirmation request when Pending > 0.
	PendingID string `json:"pending_id,omitempty"`
}

// ImportManifestURL downloads a user-supplied JSON manifest and registers its Web Apps. Native apps are not
// installed here: they wait for the user's confirmation (see ListPending). It returns the number of web apps added.
func ImportManifestURL(manifestURL, statePath string, client *http.Client) (int, state.State, error) {
	rep, st, err := ImportManifestURLReport(manifestURL, statePath, client)
	return rep.Added, st, err
}

// ImportManifestURLReport is ImportManifestURL with a full report. Only https is accepted, except for servers on the
// local network; the manifest is capped at 1 MB and 200 entries; native entries must be plain package names.
func ImportManifestURLReport(manifestURL, statePath string, client *http.Client) (ManifestReport, state.State, error) {
	var rep ManifestReport
	u, normURL, err := NormalizeWebURL(manifestURL)
	if err != nil {
		return rep, state.State{}, err
	}
	if u.Scheme != "https" && !isPrivateHost(u.Hostname()) {
		return rep, state.State{}, errors.New("manifest_requires_https")
	}
	if client == nil {
		client = newFetchClient(15 * time.Second)
	}
	resp, err := client.Get(normURL)
	if err != nil {
		return rep, state.State{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return rep, state.State{}, fmt.Errorf("manifest_http_%d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
	if err != nil {
		return rep, state.State{}, err
	}
	if len(raw) > maxManifestBytes {
		return rep, state.State{}, errors.New("manifest_too_large")
	}
	var entries []ManifestAppEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return rep, state.State{}, fmt.Errorf("invalid_manifest_json: %w", err)
	}
	if len(entries) > maxManifestEntries {
		return rep, state.State{}, errors.New("manifest_too_many_entries")
	}

	fail := func(what string, err error) {
		rep.Failed++
		if len(rep.Errors) < maxBundleErrors {
			rep.Errors = append(rep.Errors, what+": "+err.Error())
		}
	}
	var lastState state.State
	var natives []ManifestAppEntry
	for _, e := range entries {
		if strings.EqualFold(strings.TrimSpace(e.Kind), "native") && strings.TrimSpace(e.Package) != "" {
			name := strings.TrimSuffix(strings.TrimSpace(e.Package), ".tcz")
			if !safePkgNameRe.MatchString(name) {
				fail("app "+e.Name, errors.New("native_path_not_allowed: solo se aceptan nombres de paquete .tcz, no rutas"))
				continue
			}
			natives = append(natives, e)
			continue
		}
		if strings.TrimSpace(e.URL) != "" {
			if _, st, err := CreateCustomApp(e.URL, e.Name, e.Color, statePath, entryOpts(e)); err != nil {
				fail("web "+e.Name, err)
			} else {
				lastState = st
				rep.Added++
			}
		}
	}
	if len(natives) > 0 {
		p, _ := QueuePending(&PendingInstall{
			Source:      "enlace: " + normURL,
			BundleName:  "Catalogo de apps",
			entries:     natives,
			manifestURL: normURL,
			Apps:        pendingAppsFrom(natives),
		})
		rep.Pending = len(natives)
		rep.PendingID = p.ID
	}
	if rep.Added == 0 {
		lastState = state.Load(statePath)
	}
	return rep, lastState, nil
}
