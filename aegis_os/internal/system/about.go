package system

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// About is the "Acerca de" screen. It never holds keys, PINs or Wi-Fi names.
type About struct {
	Version   string `json:"version"`
	Build     string `json:"build"` // ISO build id, from <etc>/aegis-build (empty when the ISO does not write it)
	Space     string `json:"space"` // A or B on an installed disk, "" otherwise
	Arch      string `json:"arch"`
	CPU       string `json:"cpu"`
	GPU       string `json:"gpu"`
	RAMMB     int    `json:"ram_mb"`
	UptimeS   int64  `json:"uptime_s"`
	Hostname  string `json:"hostname"`
	IP        string `json:"ip"`
	MAC       string `json:"mac"`
	LiveMedia bool   `json:"live_media"`
}

// ParseCmdline reads /proc/cmdline: live is true for a live ISO or USB (aegis_live, or no tce= option);
// slot is the update space (aegis_slot=X, or the tceA / tceB suffix).
func ParseCmdline(cmdline string) (live bool, slot string) {
	hasTce := false
	for _, f := range strings.Fields(cmdline) {
		switch {
		case f == "aegis_live" || f == "aegis_live=1":
			live = true
		case strings.HasPrefix(f, "aegis_slot="):
			slot = strings.TrimPrefix(f, "aegis_slot=")
		case strings.HasPrefix(f, "tce="):
			hasTce = true
			if slot == "" && (strings.HasSuffix(f, "/tceA") || strings.HasSuffix(f, "/tceB")) {
				slot = f[len(f)-1:]
			}
		}
	}
	if slot != "A" && slot != "B" {
		slot = ""
	}
	return live || !hasTce, slot
}

// parseMemTotalMB returns MemTotal in MB (0 when unknown).
func parseMemTotalMB(raw string) int {
	for _, line := range strings.Split(raw, "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				if kb, err := strconv.Atoi(f[1]); err == nil {
					return kb / 1024
				}
			}
		}
	}
	return 0
}

func parseCPUModel(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(k) == "model name" {
			return strings.Join(strings.Fields(v), " ")
		}
	}
	return ""
}

func parseUptime(raw string) int64 {
	if f := strings.Fields(raw); len(f) > 0 {
		if v, err := strconv.ParseFloat(f[0], 64); err == nil && v >= 0 {
			return int64(v)
		}
	}
	return 0
}

// About collects the data. Missing sources leave their field empty.
func (s *Sys) About() About {
	a := About{Version: s.Version, Arch: runtime.GOARCH}
	a.LiveMedia, a.Space = ParseCmdline(readFile(filepath.Join(s.ProcDir, "cmdline")))
	if a.LiveMedia {
		a.Space = ""
	}
	a.Build = strings.TrimSpace(readFile(filepath.Join(s.EtcDir, "aegis-build")))
	a.CPU = parseCPUModel(readFile(filepath.Join(s.ProcDir, "cpuinfo")))
	a.RAMMB = parseMemTotalMB(readFile(filepath.Join(s.ProcDir, "meminfo")))
	a.UptimeS = parseUptime(readFile(filepath.Join(s.ProcDir, "uptime")))
	if s.Hostname != nil {
		a.Hostname = s.Hostname()
	}
	if s.GPU != nil {
		a.GPU = s.GPU()
	}
	if s.Net != nil {
		a.IP, a.MAC, _ = s.Net()
	}
	return a
}
