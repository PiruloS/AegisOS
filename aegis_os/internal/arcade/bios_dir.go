package arcade

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Import the firmware found in one folder (0.8.7): "Importar BIOS de esta carpeta".
// It reuses the USB scan (usbscan.go): firmware by name in any case, or by MD5 when renamed, up to 3 folders deep.

const biosDirMaxDepth = 3

// ignoredBiosExt are program files that sit inside many BIOS packs; they are never copied.
var ignoredBiosExt = map[string]bool{".exe": true, ".dll": true, ".jar": true, ".bat": true, ".scr": true}

// BiosDirReport is what ImportBiosDir found and did.
type BiosDirReport struct {
	Dir            string   `json:"dir"`
	Copied         int      `json:"copied"`
	AlreadyPresent int      `json:"already_present"`
	SkippedUnknown int      `json:"skipped_unknown"`
	Ignored        int      `json:"ignored"`
	BadMD5         int      `json:"bad_md5"`
	BadMD5Files    []string `json:"bad_md5_files"`
	Failed         int      `json:"failed"`
	Errors         []string `json:"errors"`
	Warnings       []string `json:"warnings"`
	// MissingNeeded lists firmware still missing for consoles the user already has games for.
	MissingNeeded []BiosGap `json:"missing_needed_for_your_roms"`
	Canceled      bool      `json:"canceled"`
}

func checkBiosDir(dir string) (string, error) {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("not_a_directory")
	}
	if st, err := os.Stat(clean); err != nil || !st.IsDir() {
		return "", errors.New("not_a_directory")
	}
	return clean, nil
}

// ImportBiosDir installs the known firmware under dir and waits for the end. Progress is live (phase "bios").
func ImportBiosDir(repo *Repository, dir string) (BiosDirReport, error) {
	clean, err := checkBiosDir(dir)
	if err != nil {
		return BiosDirReport{}, err
	}
	run, err := beginImport("bios")
	if err != nil {
		return BiosDirReport{}, err
	}
	defer run.end()
	rep := runBiosDir(repo, clean, run)
	run.mu.Lock()
	run.result = &rep
	run.mu.Unlock()
	return rep, nil
}

// StartImportBiosDir is ImportBiosDir in the background: it returns at once, the TV reads the progress and the
// final bios_result from ImportProgressNow.
func StartImportBiosDir(repo *Repository, dir string) error {
	clean, err := checkBiosDir(dir)
	if err != nil {
		return err
	}
	run, err := beginImport("bios")
	if err != nil {
		return err
	}
	go func() {
		defer run.end()
		rep := runBiosDir(repo, clean, run)
		run.mu.Lock()
		run.result = &rep
		run.mu.Unlock()
	}()
	return nil
}

func runBiosDir(repo *Repository, dir string, run *importRun) BiosDirReport {
	rep := BiosDirReport{Dir: filepath.Base(dir), BadMD5Files: []string{}, Errors: []string{}, Warnings: []string{}, MissingNeeded: []BiosGap{}}
	fail := func(name string, err error) {
		if errors.Is(err, ErrImportCanceled) {
			return
		}
		rep.Failed++
		run.err(name, err)
		if len(rep.Errors) < maxReportErrors {
			rep.Errors = append(rep.Errors, name+": "+err.Error())
		}
	}
	if err := os.MkdirAll(repo.BiosDir(), 0o755); err != nil {
		fail("bios", err)
		return rep
	}

	// Pass 1: list the files (3 levels), then plan which are firmware. Nothing is copied yet.
	run.setPhase("contando", "")
	var files []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || run.canceled.Load() {
			return nil
		}
		if p == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		depth := strings.Count(rel, string(filepath.Separator))
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), ".") || depth >= biosDirMaxDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if ignoredBiosExt[strings.ToLower(filepath.Ext(d.Name()))] {
			rep.Ignored++
			return nil
		}
		files = append(files, p)
		return nil
	})
	plan := newPlan(true)
	plan.maxDepth = biosDirMaxDepth
	plan.walk(dir, 0, "", true)
	plan.finish()

	var bytes int64
	for _, b := range plan.Bios {
		bytes += fileSizeBytes(b.Src)
	}
	run.addTotal(int64(len(plan.Bios)+plan.MachinesFiles), bytes)

	// Pass 2: copy.
	run.setPhase("bios", "")
	taken := map[string]bool{}
	for _, b := range plan.Bios {
		if run.canceled.Load() {
			break
		}
		taken[b.Src] = true
		progPhase("bios", b.Src)
		if ent, known := findBiosEntry(strings.ToLower(filepath.Base(b.Src))); known && !b.ByMD5 && len(ent.MD5) > 0 && b.Checked && !b.Valid {
			rep.BadMD5++
			rep.BadMD5Files = append(rep.BadMD5Files, filepath.Base(b.Src))
			progFileDonePath(b.Src)
			continue
		}
		res, err := repo.InstallBiosAs(b.Src, b.Hint, b.As)
		progFileDonePath(b.Src)
		switch {
		case err != nil:
			fail(filepath.Base(b.Src), err)
		case res.Copied:
			rep.Copied++
		default:
			rep.AlreadyPresent++
		}
		if res.Warning != "" && len(rep.Warnings) < maxReportErrors {
			rep.Warnings = append(rep.Warnings, res.Warning)
		}
	}
	if plan.Machines != "" && !run.canceled.Load() {
		c, f := repo.copyBiosFolder(plan.Machines, filepath.Join(repo.BiosDir(), "Machines"))
		rep.Copied += c
		run.filesDone.Add(int64(plan.MachinesFiles))
		for _, e := range f {
			fail("Machines", errors.New(e))
		}
	}
	for _, f := range files {
		if taken[f] {
			continue
		}
		if plan.Machines != "" && strings.HasPrefix(f, plan.Machines+string(filepath.Separator)) {
			continue
		}
		rep.SkippedUnknown++
	}

	repo.InvalidateCache()
	counts := map[string]int{}
	for _, g := range repo.ScanGames() {
		counts[g.SystemKey]++
	}
	if gaps := BiosGaps(repo, counts); gaps != nil {
		rep.MissingNeeded = gaps
	}
	rep.Canceled = run.canceled.Load()
	return rep
}
