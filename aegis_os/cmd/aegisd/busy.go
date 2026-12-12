package main

// busyReasons: everything that must stop an idle power off. One list, used both to refuse a countdown and to cancel
// one that is running (power_cmds.go). Each reason is a short fixed word the TV can show.
//
//	game, app          a game or a (web) app is open: watching a film does not touch the pad, so it counts as use
//	import, scrape     ROM import (USB or web) and cover download
//	backup             backup or restore of the settings
//	install            installation to a disk
//	download, update   update download, update check/apply
//	upload             a web upload to AegisRemote is running
//	extract            a child process of aegisd that unpacks or copies (7z, unzip, tar, cp, wget ...)
//	audio              some sound card plays (/proc/asound/card*/pcm*p/sub*/status says "state: RUNNING")

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"aegis/internal/apps"
	"aegis/internal/arcade"
	"aegis/internal/installer"
	"aegis/internal/remote"
)

// Replaced by tests.
var (
	powerArc  *arcade.Launcher
	powerApp  *apps.Launcher
	powerInst *installer.Service
	procRoot  = "/proc"
	asoundDir = "/proc/asound"
	selfPID   = os.Getpid
)

// workTools are the children of aegisd that mean "files are being moved or unpacked".
var workTools = map[string]bool{
	"7z": true, "7za": true, "7zr": true, "7zz": true, "unzip": true, "tar": true, "unrar": true, "gzip": true,
	"gunzip": true, "xz": true, "cp": true, "mv": true, "rsync": true, "wget": true, "curl": true, "yt-dlp": true,
	"dd": true, "sync": true, "mkfs.ext4": true, "mkfs.vfat": true, "parted": true, "resize2fs": true,
}

func busyReasons() []string {
	var out []string
	add := func(on bool, why string) {
		if on {
			out = append(out, why)
		}
	}
	add(powerArc != nil && powerArc.Session().Active, "game")
	add(powerApp != nil && powerApp.Session().Active, "app")
	importTracker.mu.Lock()
	imp := importTracker.state.Importing
	importTracker.mu.Unlock()
	add(imp, "import")
	scrapeTracker.mu.Lock()
	scr := scrapeTracker.state.Scraping
	scrapeTracker.mu.Unlock()
	add(scr, "scrape")
	add(backupSnapshot().Running, "backup")
	add(powerInst != nil && powerInst.Status().Active, "install")
	netSvc.mu.Lock()
	dl := netSvc.job.Running
	netSvc.mu.Unlock()
	add(dl, "download")
	updSvc.mu.Lock()
	up := updSvc.job.Running
	updSvc.mu.Unlock()
	add(up, "update")
	add(remote.ActiveUploads() > 0, "upload")
	add(workChildRunning(), "extract")
	add(audioPlaying(), "audio")
	return out
}

// workChildRunning looks for a child of this process whose name is in workTools.
func workChildRunning() bool {
	me := strconv.Itoa(selfPID())
	dirs, _ := filepath.Glob(filepath.Join(procRoot, "[0-9]*"))
	for _, d := range dirs {
		raw, err := os.ReadFile(filepath.Join(d, "stat"))
		if err != nil {
			continue
		}
		s := string(raw)
		l, r := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
		if l < 0 || r < l {
			continue
		}
		f := strings.Fields(s[r+1:]) // state, ppid, ...
		if len(f) < 2 || f[1] != me {
			continue
		}
		if workTools[s[l+1:r]] {
			return true
		}
	}
	return false
}

// audioPlaying is true when any playback substream is RUNNING.
func audioPlaying() bool {
	files, _ := filepath.Glob(filepath.Join(asoundDir, "card*", "pcm*p", "sub*", "status"))
	for _, f := range files {
		if raw, err := os.ReadFile(f); err == nil && strings.Contains(string(raw), "state: RUNNING") {
			return true
		}
	}
	return false
}
