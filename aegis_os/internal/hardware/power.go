package hardware

// Wave 7: energy. CPU profile (governor), Wake-on-LAN and what this machine can do (power_caps).
// Everything goes through Runner, so tests use a fake machine. Needs root or "sudo -n" (aegisd already uses sudo
// to reboot and power off).

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// PowerCaps is the answer of power_caps: the TV hides what is false.
type PowerCaps struct {
	Governor  bool     `json:"governor"`
	Governors []string `json:"governors,omitempty"`
	CEC       bool     `json:"cec"`
	Suspend   bool     `json:"suspend"` // always false: suspend is not part of wave 7
	RtcWake   bool     `json:"rtc_wake"`
	IsRoot    bool     `json:"is_root"`
	WOL       bool     `json:"wol"`
	WOLReason string   `json:"wol_reason,omitempty"` // why wol is false when it is known ("sin ethtool")
	WOLIface  string   `json:"-"`
	WOLMac    string   `json:"-"`
}

const (
	cpuGovGlob  = "/sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_governor"
	cpuGovAvail = "/sys/devices/system/cpu/cpu0/cpufreq/scaling_available_governors"
	netGlob     = "/sys/class/net/*"
)

var (
	ifaceRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)
	macRe   = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`)
)

// Power works on one machine through r.
type Power struct {
	R      Runner
	IsRoot bool
}

// NewPower is the real machine.
func NewPower() *Power { return &Power{R: OSRunner{}, IsRoot: isRoot()} }

func (p *Power) priv(timeout time.Duration, name string, args ...string) (string, error) {
	if p.IsRoot {
		return p.R.Run(timeout, name, args...)
	}
	return p.R.Run(timeout, "sudo", append([]string{"-n", name}, args...)...)
}

// Governors lists the CPU governors the kernel offers (empty when there is no cpufreq).
func (p *Power) Governors() []string {
	raw, err := p.R.ReadFile(cpuGovAvail)
	if err != nil {
		return nil
	}
	return strings.Fields(raw)
}

// governorFor picks the governor of a profile among the available ones.
func governorFor(profile string, avail []string) string {
	want := map[string][]string{
		"saver":       {"powersave"},
		"balanced":    {"schedutil", "ondemand", "conservative"},
		"performance": {"performance"},
	}[profile]
	for _, w := range want {
		for _, a := range avail {
			if a == w {
				return w
			}
		}
	}
	return ""
}

// SetProfile applies a profile ("" does nothing) and returns the governor that was set.
func (p *Power) SetProfile(profile string) (string, error) {
	if profile == "" {
		return "", nil
	}
	avail := p.Governors()
	if len(avail) == 0 {
		return "", errors.New("no_cpufreq")
	}
	gov := governorFor(profile, avail)
	if gov == "" {
		return "", errors.New("no_governor")
	}
	files, _ := p.R.Glob(cpuGovGlob)
	if len(files) == 0 {
		return "", errors.New("no_cpufreq")
	}
	var firstErr error
	for _, f := range files {
		err := p.R.WriteFile(f, []byte(gov), 0o644)
		if err != nil && !p.IsRoot {
			_, err = p.R.RunStdin(5*time.Second, gov, "sudo", "-n", "tee", f)
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return gov, firstErr
}

// WOLInterface finds the wired interface that supports Wake-on-LAN (ethtool: "Supports Wake-on: ...g...").
// It returns "" when there is none (no cable card, no ethtool, Wi-Fi only).
func (p *Power) WOLInterface() (name, mac string) {
	if _, err := p.R.LookPath("ethtool"); err != nil {
		return "", ""
	}
	dirs, _ := p.R.Glob(netGlob)
	for _, d := range dirs {
		n := filepath.Base(d)
		if n == "lo" || !ifaceRe.MatchString(n) {
			continue
		}
		skip := false
		for _, pre := range []string{"veth", "docker", "br", "virbr", "tun", "tap", "wl", "wlan"} {
			skip = skip || strings.HasPrefix(n, pre)
		}
		if w, _ := p.R.Glob(d + "/wireless"); skip || len(w) > 0 {
			continue
		}
		if dev, _ := p.R.Glob(d + "/device"); len(dev) == 0 {
			continue // virtual: no hardware behind it
		}
		if t, err := p.R.ReadFile(d + "/type"); err != nil || strings.TrimSpace(t) != "1" {
			continue
		}
		m, err := p.R.ReadFile(d + "/address")
		m = strings.ToLower(strings.TrimSpace(m))
		if err != nil || !macRe.MatchString(m) {
			continue
		}
		out, err := p.R.Run(5*time.Second, "ethtool", n)
		if err != nil && out == "" {
			continue
		}
		if supportsWakeG(out) {
			return n, m
		}
	}
	return "", ""
}

// supportsWakeG reads the "Supports Wake-on:" line of ethtool.
func supportsWakeG(out string) bool {
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimSpace(ln)
		if strings.HasPrefix(ln, "Supports Wake-on:") {
			return strings.Contains(strings.TrimPrefix(ln, "Supports Wake-on:"), "g")
		}
	}
	return false
}

// SetWOL turns Wake-on-LAN (magic packet) on or off for iface.
func (p *Power) SetWOL(iface string, on bool) error {
	if !ifaceRe.MatchString(iface) {
		return errors.New("invalid_iface")
	}
	mode := "d"
	if on {
		mode = "g"
	}
	if out, err := p.priv(8*time.Second, "ethtool", "-s", iface, "wol", mode); err != nil {
		return fmt.Errorf("ethtool: %v %s", err, strings.TrimSpace(out))
	}
	return nil
}

// ApplyWOL leaves the card as the owner chose (call at start and before every power off). It returns the
// interface used, "" when there is no card with support (then nothing is done).
func (p *Power) ApplyWOL(on bool) (string, error) {
	n, _ := p.WOLInterface()
	if n == "" {
		return "", nil
	}
	return n, p.SetWOL(n, on)
}

// Caps tells what this machine can do.
func (p *Power) Caps() PowerCaps {
	c := PowerCaps{IsRoot: p.IsRoot}
	c.Governors = p.Governors()
	c.Governor = len(c.Governors) > 0
	if m, _ := p.R.Glob("/dev/cec*"); len(m) > 0 {
		c.CEC = true
	}
	if _, err := p.R.LookPath("rtcwake"); err == nil {
		if m, _ := p.R.Glob("/sys/class/rtc/rtc0"); len(m) > 0 {
			c.RtcWake = true
		}
	}
	c.WOLIface, c.WOLMac = p.WOLInterface()
	c.WOL = c.WOLIface != ""
	if !c.WOL {
		if _, err := p.R.LookPath("ethtool"); err != nil {
			c.WOLReason = "sin ethtool"
		}
	}
	return c
}
