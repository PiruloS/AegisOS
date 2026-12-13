package arcade

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ClassifyInto copies one file the import left unclassified into roms/<system>/ (a .cue also brings its tracks, an
// .m3u its discs). The TV asks the person for the console, then calls this (R3, command arcade_classify).
// Errors: repo_nil, path_required, invalid_system, source_missing, or the copy error.
func ClassifyInto(repo *Repository, statePath, srcPath, system, targetDisk string) (ImportReport, error) {
	if repo == nil {
		return ImportReport{}, errors.New("repo_nil")
	}
	src := filepath.Clean(strings.TrimSpace(srcPath))
	if strings.TrimSpace(srcPath) == "" {
		return ImportReport{}, errors.New("path_required")
	}
	spec, ok := GetSystemSpec(system)
	if !ok {
		return ImportReport{}, errors.New("invalid_system")
	}
	if st, err := os.Stat(src); err != nil || !st.Mode().IsRegular() {
		return ImportReport{}, errors.New("source_missing")
	}
	root, err := resolveDestRomsRoot(repo, statePath, targetDisk)
	if err != nil {
		return ImportReport{}, err
	}
	rep := ImportReport{TargetRoot: root}
	var firstErr error
	fail := func(name string, e error) {
		rep.Failed++
		rep.Errors = append(rep.Errors, name+": "+e.Error())
		if firstErr == nil {
			firstErr = e
		}
	}
	dstDir := filepath.Join(root, spec.Key)
	if copied, cerr := copyFile(src, filepath.Join(dstDir, filepath.Base(src))); cerr != nil {
		fail(filepath.Base(src), cerr)
	} else if copied {
		rep.ImportedRoms++
		rep.DetectedSystems = []string{spec.Key}
	} else {
		rep.Skipped++
	}
	switch strings.ToLower(filepath.Ext(src)) {
	case ".cue":
		copyCueTracks(src, dstDir, fail)
	case ".m3u":
		copyM3UDiscs(src, dstDir, fail)
	}
	repo.InvalidateCache()
	return rep, firstErr
}
