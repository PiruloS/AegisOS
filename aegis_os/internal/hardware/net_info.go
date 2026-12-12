package hardware

import (
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// NetInfo is what the TV shows in "Datos de red".
type NetInfo struct {
	Iface   string   `json:"iface"`
	IP      string   `json:"ip"`
	Mask    string   `json:"mask"`
	Gateway string   `json:"gateway"`
	DNS     []string `json:"dns"`
	MAC     string   `json:"mac"`
	Kind    string   `json:"kind"` // wifi, ethernet, none
}

// NetStep is one check of the connection test.
type NetStep struct {
	Name string `json:"name"` // gateway, dns, internet
	OK   bool   `json:"ok"`
	MS   int    `json:"ms"`
}

// NetTestResult is the answer of hw_net_test. Verdict: ok, no_link, no_gateway, no_dns, no_internet.
type NetTestResult struct {
	Steps   []NetStep `json:"steps"`
	Verdict string    `json:"verdict"`
}

// ParseProcRoute finds the default route in /proc/net/route: interface and gateway ("" when there is none).
func ParseProcRoute(raw string) (iface, gateway string) {
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[1] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err != nil || flags&0x3 != 0x3 { // UP and GATEWAY
			continue
		}
		gw, err := strconv.ParseUint(f[2], 16, 32)
		if err != nil || gw == 0 {
			continue
		}
		// the kernel prints the address in host (little endian) order
		return f[0], fmt.Sprintf("%d.%d.%d.%d", gw&0xff, gw>>8&0xff, gw>>16&0xff, gw>>24&0xff)
	}
	return "", ""
}

// ParseResolvConf lists the nameservers of resolv.conf.
func ParseResolvConf(raw string) []string {
	out := []string{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "nameserver" && net.ParseIP(f[1]) != nil {
			out = append(out, f[1])
		}
	}
	return out
}

var (
	ipCIDRRe   = regexp.MustCompile(`inet (\d+\.\d+\.\d+\.\d+)/(\d+)`)
	ifcfgIPRe  = regexp.MustCompile(`inet (?:addr:)?(\d+\.\d+\.\d+\.\d+)`)
	ifcfgMaskR = regexp.MustCompile(`(?:Mask:|netmask )(\d+\.\d+\.\d+\.\d+)`)
)

// ParseIPAddr reads `ip -4 -o addr show dev X` or, as a fallback, `ifconfig X` (busybox or net-tools).
func ParseIPAddr(raw string) (ip, mask string) {
	if m := ipCIDRRe.FindStringSubmatch(raw); m != nil {
		if bits, err := strconv.Atoi(m[2]); err == nil && bits >= 0 && bits <= 32 {
			return m[1], net.IP(net.CIDRMask(bits, 32)).String()
		}
		return m[1], ""
	}
	if m := ifcfgIPRe.FindStringSubmatch(raw); m != nil {
		ip = m[1]
		if mm := ifcfgMaskR.FindStringSubmatch(raw); mm != nil {
			mask = mm[1]
		}
	}
	return ip, mask
}

// NetInfo reads the active connection: the interface of the default route, else the first one that is up.
func (m *Service) NetInfo() NetInfo {
	info := NetInfo{DNS: []string{}, Kind: "none"}
	route, _ := m.Runner.ReadFile("/proc/net/route")
	iface, gw := ParseProcRoute(route)
	if iface == "" {
		iface = m.firstUpIface()
	}
	if iface == "" {
		return info
	}
	info.Iface, info.Gateway = iface, gw
	if wl, _ := m.Runner.Glob("/sys/class/net/" + iface + "/wireless"); len(wl) > 0 {
		info.Kind = "wifi"
	} else {
		info.Kind = "ethernet"
	}
	if mac, err := m.Runner.ReadFile("/sys/class/net/" + iface + "/address"); err == nil {
		info.MAC = strings.ToUpper(strings.TrimSpace(mac))
	}
	if ipBin, err := m.Runner.LookPath("ip"); err == nil {
		if out, err := m.Runner.Run(2*time.Second, ipBin, "-4", "-o", "addr", "show", "dev", iface); err == nil {
			info.IP, info.Mask = ParseIPAddr(out)
		}
	}
	if info.IP == "" {
		if ifc, err := m.Runner.LookPath("ifconfig"); err == nil {
			if out, err := m.Runner.Run(2*time.Second, ifc, iface); err == nil {
				info.IP, info.Mask = ParseIPAddr(out)
			}
		}
	}
	if rc, err := m.Runner.ReadFile("/etc/resolv.conf"); err == nil {
		info.DNS = ParseResolvConf(rc)
	}
	return info
}

// firstUpIface is the fallback when no default route exists: a card whose link is up, wired first.
func (m *Service) firstUpIface() string {
	all, _ := m.Runner.Glob("/sys/class/net/*")
	for _, p := range all {
		name := filepath.Base(p)
		if name == "lo" {
			continue
		}
		if st, err := m.Runner.ReadFile(p + "/operstate"); err == nil && strings.TrimSpace(st) == "up" {
			return name
		}
	}
	return ""
}

// NetTest checks the gateway, the name server and the internet one after the other (at most about 8 s).
func (m *Service) NetTest() (NetTestResult, error) {
	ping, err := m.Runner.LookPath("ping")
	if err != nil {
		return NetTestResult{Steps: []NetStep{}}, ErrNotAvailable
	}
	info := m.NetInfo()
	res := NetTestResult{Steps: []NetStep{{Name: "gateway"}, {Name: "dns"}, {Name: "internet"}}}
	timed := func(step *NetStep, f func() bool) {
		t0 := time.Now()
		step.OK = f()
		step.MS = int(time.Since(t0) / time.Millisecond)
	}
	timed(&res.Steps[0], func() bool {
		if info.Gateway == "" {
			return false
		}
		_, err := m.Runner.Run(2500*time.Millisecond, ping, "-c", "1", "-W", "2", info.Gateway)
		return err == nil
	})
	timed(&res.Steps[1], func() bool {
		ns, err := m.Runner.LookPath("nslookup")
		if err != nil {
			return false
		}
		args := []string{"example.com"}
		if len(info.DNS) > 0 {
			args = append(args, info.DNS[0])
		}
		out, err := m.Runner.Run(3*time.Second, ns, args...)
		low := strings.ToLower(out)
		return err == nil && !strings.Contains(low, "can't") && !strings.Contains(low, "nxdomain") && !strings.Contains(low, "timed out")
	})
	timed(&res.Steps[2], func() bool {
		_, err := m.Runner.Run(2500*time.Millisecond, ping, "-c", "1", "-W", "2", "1.1.1.1") // by number: no DNS needed
		return err == nil
	})
	gw, dns, inet := res.Steps[0].OK, res.Steps[1].OK, res.Steps[2].OK
	switch {
	case info.Iface == "" || (info.IP == "" && info.Gateway == ""):
		res.Verdict = "no_link"
	case inet && dns:
		res.Verdict = "ok"
	case inet:
		res.Verdict = "no_dns"
	case gw:
		res.Verdict = "no_internet"
	default:
		res.Verdict = "no_gateway"
	}
	return res, nil
}
