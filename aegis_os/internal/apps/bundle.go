package apps

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

// BundleConfig holds optional system/launcher settings inside aegis_bundle.json.
type BundleConfig struct {
	UITheme           string             `json:"ui_theme,omitempty"`
	CustomTheme       *state.ThemeColors `json:"custom_theme,omitempty"`
	UIScalePct        int                `json:"ui_scale_pct,omitempty"`
	OSKMode           string             `json:"osk_mode,omitempty"`
	CursorMode        string             `json:"cursor_mode,omitempty"`
	CursorSpeed       int                `json:"cursor_speed,omitempty"`
	SwitchHDMI720p    *bool              `json:"switch_hdmi_720p,omitempty"`
	UnlimitedRetroFPS *bool              `json:"unlimited_retro_fps,omitempty"`
	AppOrder          []string           `json:"app_order,omitempty"`
	CoreOverrides     map[string]string  `json:"core_overrides,omitempty"`
	WiFi              []BundleWiFi       `json:"wifi,omitempty"`
	Wallpapers        *BundleWallpapers  `json:"wallpapers,omitempty"`
}

// BundleWallpapers names the background images of a bundle (paths inside the bundle).
type BundleWallpapers struct {
	Streaming string `json:"streaming,omitempty"`
	Arcade    string `json:"arcade,omitempty"`
	// Systems: console key ("nes", "snes", "all"...) -> image inside the bundle, one arcade background per console.
	Systems map[string]string `json:"systems,omitempty"`
}

// BundleManifest describes an AegisBundle directory or .zip package.
type BundleManifest struct {
	Name    string             `json:"name"`
	Apps    []ManifestAppEntry `json:"apps,omitempty"`
	Config  *BundleConfig      `json:"config,omitempty"`
	BiosDir string             `json:"bios_dir,omitempty"`
	RomsDir string             `json:"roms_dir,omitempty"`
	// Version 2 bundles (written by ExportBundle) also carry these.
	Version   int          `json:"version,omitempty"`
	Created   string       `json:"created,omitempty"`
	CoversDir string       `json:"covers_dir,omitempty"`
	Files     []BundleFile `json:"files,omitempty"`
	// PadsFile is the pad settings (own mappings, swap A/B, player order) inside the bundle, "settings/pads.json".
	PadsFile string `json:"pads_file,omitempty"`
}

// BundleReport summarizes an ImportBundle execution.
type BundleReport struct {
	BundleName   string `json:"bundle_name"`
	AppsAdded    int    `json:"apps_added"`
	BiosCopied   int    `json:"bios_copied"`
	RomsImported int    `json:"roms_imported"`
	ConfigSaved  bool   `json:"config_saved"`
	PadsSaved    bool   `json:"pads_saved,omitempty"`
	// CoversCopied and WallpapersSet count the artwork a bundle brought.
	CoversCopied  int `json:"covers_copied,omitempty"`
	WallpapersSet int `json:"wallpapers_set,omitempty"`
	// ConfigSkipped is true when the settings were not applied because another part of the import failed.
	ConfigSkipped bool `json:"config_skipped,omitempty"`
	// ConfigIgnored lists settings values that were refused as invalid (the rest of the settings still apply).
	ConfigIgnored []string `json:"config_ignored,omitempty"`
	// Failed counts every item that could not be imported; Errors lists up to maxBundleErrors reasons.
	Failed int      `json:"failed"`
	Errors []string `json:"errors,omitempty"`
	// Warnings lists things that were imported but look wrong (for example a firmware checksum that does not match).
	Warnings []string `json:"warnings,omitempty"`
}

const maxBundleErrors = 50

func (r *BundleReport) fail(what string, err error) {
	r.Failed++
	if len(r.Errors) < maxBundleErrors {
		r.Errors = append(r.Errors, what+": "+err.Error())
	}
}

// importParts selects which sections of a bundle to apply. Data is ROMs and BIOS; Apps and Config change the system
// and need the user's confirmation when the bundle comes from a USB drive or a link.
type importParts struct {
	Data, Apps, Config bool
}

// ImportBundle imports apps, native binaries, BIOS files, ROMs, and config overrides
// from a directory containing aegis_bundle.json or a .zip archive. It applies everything, so call it only for an
// action the user started on purpose; USB drives go through AutoImportUSBBundles, which asks first.
func ImportBundle(srcPath, statePath string, repo *arcade.Repository, autoScrape bool) (BundleReport, error) {
	return importBundleParts(srcPath, statePath, repo, autoScrape, importParts{Data: true, Apps: true, Config: true})
}

func importBundleParts(srcPath, statePath string, repo *arcade.Repository, autoScrape bool, parts importParts) (BundleReport, error) {
	clean := filepath.Clean(strings.TrimSpace(srcPath))
	if clean == "" {
		return BundleReport{}, errors.New("empty_bundle_path")
	}
	info, err := os.Stat(clean)
	if err != nil {
		return BundleReport{}, err
	}

	rootDir := clean
	if !info.IsDir() {
		if strings.EqualFold(filepath.Base(clean), "aegis_bundle.json") {
			rootDir = filepath.Dir(clean)
		} else if strings.HasSuffix(strings.ToLower(clean), ".zip") {
			// /tmp is RAM on Tiny Core: unpack on the data disk, never there. Check the room before starting.
			tmpBase, werr := workBase(repo, statePath)
			if werr != nil {
				return BundleReport{}, werr
			}
			if need := zipUnpackedSize(clean); need > 0 {
				if cerr := state.CheckSpace(tmpBase, need); cerr != nil {
					return BundleReport{BundleName: strings.TrimSuffix(filepath.Base(clean), filepath.Ext(clean))}, cerr
				}
			}
			tmpDir, err := os.MkdirTemp(tmpBase, ".aegis_work_bundle_*")
			if err != nil {
				return BundleReport{}, err
			}
			defer os.RemoveAll(tmpDir)
			if err := unzipBundle(clean, tmpDir); err != nil {
				return BundleReport{}, err
			}
			rootDir = findBundleRoot(tmpDir)
		} else {
			return BundleReport{}, errors.New("unsupported_bundle_file")
		}
	}

	manifestPath := filepath.Join(rootDir, "aegis_bundle.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return BundleReport{}, fmt.Errorf("missing aegis_bundle.json: %w", err)
	}
	var man BundleManifest
	if err := json.Unmarshal(raw, &man); err != nil {
		return BundleReport{}, fmt.Errorf("invalid aegis_bundle.json: %w", err)
	}

	rep := BundleReport{BundleName: man.Name}
	if rep.BundleName == "" {
		rep.BundleName = filepath.Base(rootDir)
	}

	// A version 2 bundle lists the size and SHA-256 of each file. Refuse a damaged one before changing anything.
	if len(man.Files) > 0 {
		var toCheck []BundleFile
		for _, f := range man.Files {
			switch {
			case strings.HasPrefix(f.Path, "apps/"):
				if parts.Apps {
					toCheck = append(toCheck, f)
				}
			case strings.HasPrefix(f.Path, "wallpapers/"), strings.HasPrefix(f.Path, "settings/"):
				if parts.Config {
					toCheck = append(toCheck, f)
				}
			default:
				if parts.Data {
					toCheck = append(toCheck, f)
				}
			}
		}
		if bad := verifyBundleFiles(rootDir, toCheck); len(bad) > 0 {
			for _, msg := range bad {
				rep.fail("paquete danado", errors.New(msg))
			}
			rep.ConfigSkipped = parts.Config
			return rep, nil
		}
	}

	// Room on the disks that will take the files, with a margin, before anything is copied.
	if err := checkBundleRoom(rootDir, man, parts, statePath, repo); err != nil {
		rep.ConfigSkipped = parts.Config
		return rep, err
	}

	// 2. Install Apps (Web Apps & local native binaries/AppImages/TCZ)
	localAppsDir := localAppsDirFor(statePath)
	var appsToInstall []ManifestAppEntry
	if parts.Apps {
		appsToInstall = man.Apps
	}
	for _, entry := range appsToInstall {
		kind := strings.ToLower(strings.TrimSpace(entry.Kind))
		if kind == "native" && strings.TrimSpace(entry.Package) != "" {
			installBundledNative(rootDir, localAppsDir, entry, statePath, &rep)
			continue
		}
		if strings.TrimSpace(entry.URL) != "" {
			if _, _, err := CreateCustomApp(entry.URL, entry.Name, entry.Color, statePath, entryOpts(entry)); err != nil {
				rep.fail("web "+entry.Name, err)
			} else {
				rep.AppsAdded++
			}
		}
	}

	// 3. Copy BIOS files
	if parts.Data && repo != nil {
		biosRel := strings.TrimSpace(man.BiosDir)
		if biosRel == "" {
			biosRel = "bios"
		}
		srcBiosDir := filepath.Join(rootDir, filepath.FromSlash(biosRel))
		if bInfo, err := os.Stat(srcBiosDir); err == nil && bInfo.IsDir() {
			// all=true: a bundle names its bios_dir explicitly, so every file in it is firmware. Sub-folders such as dc/ are kept.
			bt := repo.ImportBiosTree(srcBiosDir, true)
			rep.BiosCopied += bt.Copied
			rep.Failed += bt.Failed
			for _, msg := range bt.Errors {
				if len(rep.Errors) < maxBundleErrors {
					rep.Errors = append(rep.Errors, "bios "+msg)
				}
			}
			for _, msg := range bt.Warnings {
				if len(rep.Warnings) < maxBundleErrors {
					rep.Warnings = append(rep.Warnings, msg)
				}
			}
		}
		// 3b. Covers
		coversRel := strings.TrimSpace(man.CoversDir)
		if coversRel == "" {
			coversRel = "covers"
		}
		if srcCov, ok := arcade.SafeJoin(rootDir, coversRel); ok {
			if cInfo, err := os.Stat(srcCov); err == nil && cInfo.IsDir() {
				_ = filepath.WalkDir(srcCov, func(p string, d os.DirEntry, werr error) error {
					if werr != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
						return nil
					}
					rel, _ := filepath.Rel(srcCov, p)
					if cerr := copyFileExact(p, filepath.Join(repo.CoversDir(), rel)); cerr != nil {
						rep.fail("caratula "+rel, cerr)
					} else {
						rep.CoversCopied++
					}
					return nil
				})
				repo.InvalidateCache()
			}
		}

		// 4. Import ROMs if roms_dir exists
		romsRel := strings.TrimSpace(man.RomsDir)
		if romsRel == "" {
			romsRel = "roms"
		}
		srcRomsDir := filepath.Join(rootDir, filepath.FromSlash(romsRel))
		if rInfo, err := os.Stat(srcRomsDir); err == nil && rInfo.IsDir() {
			rRep, rerr := arcade.SmartImport(repo, statePath, srcRomsDir, "primary", autoScrape)
			if rerr != nil {
				rep.fail("roms", rerr)
			} else {
				rep.RomsImported = rRep.ImportedRoms
				rep.Failed += rRep.Failed
				for _, msg := range rRep.Errors {
					if len(rep.Errors) < maxBundleErrors {
						rep.Errors = append(rep.Errors, "rom "+msg)
					}
				}
			}
		}
	}

	// 5. Settings go last, and only when nothing else failed: a half-imported bundle must not also change the
	// theme, the app order or the network. A copy of the old settings is kept so the user can undo (UndoBundleConfig).
	if parts.Config && man.Config != nil {
		valid, ignored := validateBundleConfig(man.Config)
		rep.ConfigIgnored = ignored
		if rep.Failed > 0 {
			rep.ConfigSkipped = true
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("Los ajustes no se aplicaron porque %d elementos fallaron. Corrige y vuelve a importar.", rep.Failed))
		} else {
			applyBundleConfig(statePath, rootDir, valid, &rep)
		}
	}
	// Pad settings travel with the settings: same rule, nothing is applied when another part failed.
	if parts.Config && strings.TrimSpace(man.PadsFile) != "" && rep.Failed == 0 {
		applyBundlePads(statePath, rootDir, man.PadsFile, &rep)
	}

	return rep, nil
}

// installBundledNative installs one native entry of a bundle. A file that ships inside the bundle is used first
// (a .tcz is staged into the extensions folder so it installs without internet; any other file is copied to
// local_apps). Otherwise the entry must be a plain Tiny Core package name; paths are refused so a bundle cannot
// register a program that is already on this machine.
func installBundledNative(rootDir, localAppsDir string, entry ManifestAppEntry, statePath string, rep *BundleReport) {
	ref := strings.TrimSpace(entry.Package)
	what := "app " + entry.Name
	record := func(res InstallResult, err error) {
		if err != nil {
			rep.fail(what, err)
			return
		}
		rep.AppsAdded++
		if res.Warning != "" && len(rep.Warnings) < maxBundleErrors {
			rep.Warnings = append(rep.Warnings, res.Warning)
		}
	}

	if cand, ok := arcade.SafeJoin(rootDir, ref); ok {
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			if want := strings.TrimSpace(entry.SHA256); want != "" {
				if got, herr := hashFileSHA(cand); herr != nil || !strings.EqualFold(got, want) {
					rep.fail(what, errors.New("el paquete esta danado (la suma de control no coincide): copialo de nuevo"))
					return
				}
			}
			if strings.HasSuffix(strings.ToLower(cand), ".tcz") {
				if err := stageTcz(cand, tceDir()); err != nil {
					rep.fail(what+" (copia del paquete)", err)
					return
				}
				record(InstallNativePackage(strings.TrimSuffix(filepath.Base(cand), ".tcz"), entry.Name, entry.Color, statePath))
				return
			}
			if err := os.MkdirAll(localAppsDir, 0o755); err != nil {
				rep.fail(what+" (copia)", err)
				return
			}
			dst := filepath.Join(localAppsDir, filepath.Base(cand))
			if err := copyFileExact(cand, dst); err != nil {
				rep.fail(what+" (copia)", err)
				return
			}
			_ = os.Chmod(dst, 0o755)
			record(InstallNativeAppDetailed(dst, entry.Name, entry.Color, statePath))
			return
		}
	}
	record(InstallNativePackage(ref, entry.Name, entry.Color, statePath))
}

// maxAutoImportAttempts caps how many times a bundle that keeps failing is retried automatically.
const maxAutoImportAttempts = 3

// AutoImportUSBBundles scans mounted volumes for AegisBundle/ or AegisImport/ and handles every new bundle.
//
// ROMs and BIOS files are imported right away. Apps and settings change what the system runs, so they are not
// applied: they wait in the pending list (ListPending) until the user accepts them on screen (ApprovePending) or
// refuses them (RejectPending). A bundle gets .aegis_imported only when it is fully handled; failed bundles are
// retried up to maxAutoImportAttempts times and their reasons go to .aegis_import_errors.txt beside the bundle.
// The returned count only includes bundles that finished without errors and without waiting for the user.
func AutoImportUSBBundles(mounts []string, statePath string, repo *arcade.Repository) int {
	imported := 0
	for _, m := range mounts {
		for _, sub := range []string{"AegisBundle", "AegisImport"} {
			dir := filepath.Join(m, sub)
			if _, err := os.Stat(filepath.Join(dir, "aegis_bundle.json")); err != nil {
				continue
			}
			marker := filepath.Join(dir, markerDone)
			if _, err := os.Stat(marker); err == nil {
				continue
			}
			attemptsFile := filepath.Join(dir, ".aegis_import_attempts")
			attempts := readAttempts(attemptsFile)
			if attempts >= maxAutoImportAttempts {
				continue
			}
			errFile := filepath.Join(dir, markerErrors)
			recordFailure := func(err error, errs []string) {
				logWriteErr(os.WriteFile(attemptsFile, []byte(strconv.Itoa(attempts+1)+"\n"), 0o644))
				var lines []string
				if err != nil {
					lines = append(lines, "bundle: "+err.Error())
				}
				lines = append(lines, errs...)
				logWriteErr(os.WriteFile(errFile, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
			}

			man, merr := loadBundleManifest(dir)
			if merr != nil {
				recordFailure(merr, nil)
				continue
			}
			dataMarker := filepath.Join(dir, markerData)
			if _, err := os.Stat(dataMarker); err != nil {
				rep, err := importBundleParts(dir, statePath, repo, false, importParts{Data: true})
				if err != nil || rep.Failed > 0 {
					recordFailure(err, rep.Errors)
					continue
				}
				if err := os.WriteFile(dataMarker, []byte("ok\n"), 0o644); err != nil {
					// Without the marker the data part would be imported again on every boot.
					log.Printf("apps: bundle %s: writing data marker: %v", dir, err)
					continue
				}
				_ = os.Remove(errFile)
				_ = os.Remove(attemptsFile)
			}
			if len(man.Apps) == 0 && man.Config == nil {
				if err := os.WriteFile(marker, []byte("ok\n"), 0o644); err != nil {
					log.Printf("apps: bundle %s: writing done marker: %v", dir, err)
					continue
				}
				imported++
				continue
			}
			name := man.Name
			if name == "" {
				name = filepath.Base(dir)
			}
			validCfg, ignored := validateBundleConfig(man.Config)
			QueuePending(&PendingInstall{
				Source:        "USB: " + dir,
				BundleName:    name,
				Apps:          pendingAppsFrom(man.Apps),
				ConfigKeys:    configKeys(&validCfg),
				ConfigIgnored: ignored,
				dir:           dir,
			})
		}
	}
	return imported
}

// loadBundleManifest reads and parses dir/aegis_bundle.json.
func loadBundleManifest(dir string) (BundleManifest, error) {
	var man BundleManifest
	raw, err := os.ReadFile(filepath.Join(dir, "aegis_bundle.json"))
	if err != nil {
		return man, fmt.Errorf("missing aegis_bundle.json: %w", err)
	}
	if err := json.Unmarshal(raw, &man); err != nil {
		return man, fmt.Errorf("invalid aegis_bundle.json: %w", err)
	}
	return man, nil
}
func readAttempts(path string) int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}
func findBundleRoot(dir string) string {
	if _, err := os.Stat(filepath.Join(dir, "aegis_bundle.json")); err == nil {
		return dir
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if e.IsDir() {
			sub := filepath.Join(dir, e.Name())
			if _, err := os.Stat(filepath.Join(sub, "aegis_bundle.json")); err == nil {
				return sub
			}
		}
	}
	return dir
}

func copyFileExact(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	_ = os.MkdirAll(filepath.Dir(dst), 0o755)
	// "No room" is said before the copy, and a disk-full error half way becomes the same plain no_space.
	if si, serr := in.Stat(); serr == nil {
		if cerr := state.CheckSpace(filepath.Dir(dst), si.Size()); cerr != nil {
			return cerr
		}
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, cerr := io.Copy(out, in)
	if e := out.Close(); e != nil && cerr == nil {
		cerr = e
	}
	if se := state.DiskFullError(cerr, filepath.Base(dst)); se != nil {
		_ = os.Remove(dst)
		return se
	}
	return cerr
}

func unzipBundle(zipPath, dstDir string) error {
	return arcade.ExtractZip(zipPath, dstDir)
}

// logWriteErr records a failed bookkeeping write (attempt counter, error list) in aegisd.log.
func logWriteErr(err error) {
	if err != nil {
		log.Printf("apps: bundle bookkeeping: %v", err)
	}
}
