package system

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"aegis/internal/state"
)

type fakeRun struct {
	bins  map[string]bool
	out   map[string]string
	errs  map[string]error
	calls []string
}

func (f *fakeRun) LookPath(n string) (string, error) {
	if f.bins[n] {
		return "/bin/" + n, nil
	}
	return "", fmt.Errorf("missing %s", n)
}

func (f *fakeRun) Run(_ time.Duration, name string, args ...string) (string, error) {
	key := filepath.Base(name) + " " + strings.Join(args, " ")
	f.calls = append(f.calls, strings.TrimSpace(key))
	return f.out[strings.TrimSpace(key)], f.errs[strings.TrimSpace(key)]
}

func newSys(t *testing.T, r *fakeRun) *Sys {
	t.Helper()
	t.Setenv("TZ", "")
	dir := t.TempDir()
	s := New(r, filepath.Join(dir, "state", "state.json"), "9.9.9")
	s.IsRoot = true
	s.ProcDir, s.EtcDir, s.TmpDir = filepath.Join(dir, "proc"), filepath.Join(dir, "etc"), filepath.Join(dir, "tmp")
	for _, d := range []string{s.ProcDir, s.EtcDir, s.TmpDir, s.StateDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s.Hostname = func() string { return "aegis" }
	s.Net = func() (string, string, string) { return "192.168.0.5", "AA:BB:CC:DD:EE:01", "192.168.0.1" }
	s.GPU = func() string { return "i915" }
	s.Now = func() time.Time { return time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC) }
	return s
}

func write(t *testing.T, p, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAboutFieldsAndNoSecrets(t *testing.T) {
	s := newSys(t, &fakeRun{})
	write(t, filepath.Join(s.ProcDir, "cmdline"), "quiet tce=LABEL=AEGIS/tceB aegis_slot=B")
	write(t, filepath.Join(s.ProcDir, "cpuinfo"), "processor\t: 0\nmodel name\t: Intel(R)  Core(TM) i3\n")
	write(t, filepath.Join(s.ProcDir, "meminfo"), "MemTotal:        4096000 kB\nMemFree: 1 kB\n")
	write(t, filepath.Join(s.ProcDir, "uptime"), "123.45 99.0\n")
	write(t, filepath.Join(s.EtcDir, "aegis-build"), "iso-27EB\n")
	a := s.About()
	if a.Version != "9.9.9" || a.Space != "B" || a.LiveMedia || a.CPU != "Intel(R) Core(TM) i3" || a.RAMMB != 4000 ||
		a.UptimeS != 123 || a.Hostname != "aegis" || a.IP != "192.168.0.5" || a.MAC == "" || a.GPU != "i915" || a.Build != "iso-27EB" || a.Arch == "" {
		t.Fatalf("about: %+v", a)
	}
	b, _ := json.Marshal(a)
	for _, bad := range []string{"psk", "pin", "password", "ssid"} {
		if strings.Contains(strings.ToLower(string(b)), bad) {
			t.Fatalf("about must not mention %q: %s", bad, b)
		}
	}
	if live, slot := ParseCmdline("quiet aegis_live"); !live || slot != "" {
		t.Fatalf("live: %v %q", live, slot)
	}
	if live, _ := ParseCmdline("quiet"); !live {
		t.Fatal("no tce= means live")
	}
}

func TestStorageAndEject(t *testing.T) {
	s := newSys(t, &fakeRun{})
	games := filepath.Join(t.TempDir(), "roms")
	write(t, filepath.Join(games, "a.bin"), strings.Repeat("x", 3<<20))
	write(t, filepath.Join(games, "sub", "b.bin"), strings.Repeat("x", 1<<20))
	vols, usage := s.Storage([]VolumeIn{{Mount: t.TempDir(), Label: "Disco", Removable: false}}, UsageDirs{Games: games, Saves: filepath.Join(t.TempDir(), "nada")})
	if usage.GamesMB != 4 || usage.SavesMB != 0 || usage.AppsMB != 0 || len(vols) != 1 || vols[0].Label != "Disco" {
		t.Fatalf("storage: %+v %+v", vols, usage)
	}

	r := &fakeRun{bins: map[string]bool{"sync": true}, out: map[string]string{}, errs: map[string]error{}}
	s = newSys(t, r)
	in := []VolumeIn{{Mount: "/media/usb1", Removable: true}, {Mount: "/mnt/sda1", Removable: false}}
	cases := map[string]string{"": "invalid_mount", "/media/otro": "not_found", "/mnt/sda1": "not_removable", "/media/usb1\nx": "invalid_mount"}
	for mount, want := range cases {
		if err := s.Eject(mount, in, nil); err == nil || err.Error() != want {
			t.Fatalf("%q: want %s, got %v", mount, want, err)
		}
	}
	if err := s.Eject("/media/usb1", in, func() string { return "backup" }); err == nil || err.Error() != "busy" {
		t.Fatalf("busy: %v", err)
	}
	if len(r.calls) != 0 {
		t.Fatalf("nothing may run on a refusal: %v", r.calls)
	}
	if err := s.Eject("/media/usb1/", in, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.calls, "|"); got != "sync|umount /media/usb1" {
		t.Fatalf("calls: %s", got)
	}
	r.errs["umount /media/usb1"] = errors.New("exit 1")
	r.out["umount /media/usb1"] = "umount: can't unmount /media/usb1: Device or resource busy"
	if err := s.Eject("/media/usb1", in, nil); err == nil || err.Error() != "busy" {
		t.Fatalf("umount busy: %v", err)
	}
}

func TestLogs(t *testing.T) {
	r := &fakeRun{bins: map[string]bool{"dmesg": true}, out: map[string]string{"dmesg": "[1.0] boot\n[2.0] wlan0: psk=abc123secret\n"}}
	s := newSys(t, r)
	var sb strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&sb, "line %d\n", i)
	}
	sb.WriteString("wifi psk=\"MiClaveSecreta\" PIN 123456 pin=9999 " + strings.Repeat("ab", 40) + "\x1b[31m\n")
	write(t, filepath.Join(s.TmpDir, "aegisd.log"), sb.String())
	got, err := s.Logs("aegisd", 5000)
	if err != nil || len(got) != 200 {
		t.Fatalf("limit: %d %v", len(got), err)
	}
	last := got[len(got)-1]
	for _, secret := range []string{"MiClaveSecreta", "123456", "9999", strings.Repeat("ab", 40), "\x1b"} {
		if strings.Contains(last, secret) {
			t.Fatalf("secret %q leaked: %s", secret, last)
		}
	}
	if got, _ := s.Logs("aegisd", 1); len(got) != 10 {
		t.Fatalf("minimum is 10 lines, got %d", len(got))
	}
	if _, err := s.Logs("passwd", 20); err == nil || err.Error() != "invalid_source" {
		t.Fatalf("source: %v", err)
	}
	if got, err := s.Logs("ui", 20); err != nil || len(got) != 0 {
		t.Fatalf("no log yet is an empty list: %v %v", got, err)
	}
	k, err := s.Logs("kernel", 20)
	if err != nil || len(k) != 2 || strings.Contains(k[1], "abc123secret") {
		t.Fatalf("kernel: %v %v", k, err)
	}
	delete(r.bins, "dmesg")
	if _, err := s.Logs("kernel", 20); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("want not_available, got %v", err)
	}
}

func TestResetSettings(t *testing.T) {
	s := newSys(t, &fakeRun{})
	st := state.Load(s.StatePath)
	st.Boots, st.UITheme, st.UIScalePct, st.SetupDone, st.RequirePIN = 7, "synthwave", 120, true, true
	st.Favorites = []string{"snes/a.sfc"}
	st.CustomApps = []state.CustomWebApp{{ID: "x", Name: "X", URL: "https://x.test"}}
	if err := state.SaveAtomic(st, s.StatePath); err != nil {
		t.Fatal(err)
	}
	sd := s.StateDir()
	write(t, filepath.Join(sd, "pads.json"), `{"swap_ab":true}`)
	write(t, filepath.Join(sd, "remaps", "snes.json"), `{}`)
	write(t, filepath.Join(sd, "wpa_supplicant.conf"), "network={}")
	roms := filepath.Join(t.TempDir(), "roms", "a.sfc")
	write(t, roms, "rom")

	before, _ := os.ReadFile(s.StatePath)
	for _, bad := range []string{"", "reset", "RESET "} {
		if _, err := s.ResetSettings(bad); err == nil || err.Error() != "confirm_required" {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if after, _ := os.ReadFile(s.StatePath); string(after) != string(before) {
		t.Fatal("without confirm nothing may change")
	}
	if _, err := os.Stat(filepath.Join(sd, "reset_backup")); err == nil {
		t.Fatal("without confirm no copy may be made")
	}

	res, err := s.ResetSettings("RESET")
	if err != nil || !res.Restart {
		t.Fatalf("reset: %+v %v", res, err)
	}
	for _, f := range []string{"state.json", "pads.json", "remaps/snes.json"} {
		if _, err := os.Stat(filepath.Join(res.BackupDir, filepath.FromSlash(f))); err != nil {
			t.Fatalf("copy missing %s: %v", f, err)
		}
	}
	now := state.Load(s.StatePath)
	if now.UITheme != "aegis" || now.UIScalePct != 100 || now.SetupDone || now.RequirePIN {
		t.Fatalf("settings must be factory: %+v", now)
	}
	if now.Boots != 7 || len(now.Favorites) != 1 || len(now.CustomApps) != 1 {
		t.Fatalf("user things must stay: %+v", now)
	}
	for _, gone := range []string{"pads.json", "remaps"} {
		if _, err := os.Stat(filepath.Join(sd, gone)); err == nil {
			t.Fatalf("%s must be removed", gone)
		}
	}
	for _, kept := range []string{"wpa_supplicant.conf"} {
		if _, err := os.Stat(filepath.Join(sd, kept)); err != nil {
			t.Fatalf("%s must stay", kept)
		}
	}
	if _, err := os.Stat(roms); err != nil {
		t.Fatal("ROMs must stay")
	}
}

func TestTimeZonesPrefsAndDefaults(t *testing.T) {
	s := newSys(t, &fakeRun{})
	if p := s.LoadPrefs(); p.TZ != "UTC" || p.Format != "24" {
		t.Fatalf("defaults: %+v", p)
	}
	write(t, filepath.Join(s.StateDir(), PrefsFile), `{"tz":"Mars/Olympus","format":"7"}`)
	if p := s.LoadPrefs(); p.TZ != "UTC" || p.Format != "24" {
		t.Fatalf("old values: %+v", p)
	}
	write(t, filepath.Join(s.StateDir(), PrefsFile), `not json`)
	if p := s.LoadPrefs(); p.TZ != "UTC" {
		t.Fatalf("broken file: %+v", p)
	}
	if _, err := s.TimeSet("Mars/Olympus", ""); err == nil || err.Error() != "invalid_tz" {
		t.Fatalf("invalid_tz: %v", err)
	}
	if _, err := s.TimeSet("", "13"); err == nil || err.Error() != "invalid_format" {
		t.Fatalf("invalid_format: %v", err)
	}
	ti, err := s.TimeSet("America/Santiago", "12")
	if err != nil || ti.TZ != "America/Santiago" || ti.Format != "12" || ti.TZPOSIX != "<-04>4<-03>,M9.1.6/24,M4.1.6/24" {
		t.Fatalf("set: %+v %v", ti, err)
	}
	if got := strings.TrimSpace(readFile(filepath.Join(s.EtcDir, "TZ"))); got != ti.TZPOSIX {
		t.Fatalf("/etc/TZ: %q", got)
	}
	if got := strings.TrimSpace(readFile(filepath.Join(s.StateDir(), "TZ"))); got != ti.TZPOSIX {
		t.Fatalf("state TZ copy: %q", got)
	}
	if os.Getenv("TZ") != ti.TZPOSIX {
		t.Fatalf("TZ env: %q", os.Getenv("TZ"))
	}
	if z, _ := FindZone("America/Punta_Arenas"); z.POSIX != "<-03>3" {
		t.Fatalf("fixed -03 zone: %q", z.POSIX)
	}
	if len(ti.Zones) < 30 || ti.NTP.State != "never" || ti.Now != "2026-12-11T20:00:00Z" {
		t.Fatalf("info: %+v", ti)
	}
	// 12 stays when only the zone changes
	if ti, _ = s.TimeSet("UTC", ""); ti.Format != "12" {
		t.Fatalf("format lost: %+v", ti)
	}
	for _, z := range Zones {
		if z.ID == "" || z.Label == "" || z.POSIX == "" {
			t.Fatalf("bad zone %+v", z)
		}
	}
}

func TestSyncTime(t *testing.T) {
	r := &fakeRun{bins: map[string]bool{"ntpd": true, "hwclock": true}, out: map[string]string{}, errs: map[string]error{}}
	s := newSys(t, r)
	s.Net = func() (string, string, string) { return "", "", "" }
	if err := s.SyncTime(); err == nil || err.Error() != "no_network" {
		t.Fatalf("no_network: %v", err)
	}
	if len(r.calls) != 0 {
		t.Fatalf("without network ntpd must not run: %v", r.calls)
	}
	if st := s.TimeGet().NTP.State; st != "no_network" {
		t.Fatalf("state: %s", st)
	}
	s.Net = func() (string, string, string) { return "1.2.3.4", "", "1.2.3.1" }
	if err := s.SyncTime(); err != nil {
		t.Fatal(err)
	}
	if got := r.calls[0]; got != "ntpd -q -n -p pool.ntp.org -p time.cloudflare.com" {
		t.Fatalf("ntpd call: %s", got)
	}
	if ti := s.TimeGet(); ti.NTP.State != "ok" || ti.NTP.LastOK != "2026-12-11T20:00:00Z" {
		t.Fatalf("ntp: %+v", ti.NTP)
	}
	r.errs["ntpd -q -n -p pool.ntp.org -p time.cloudflare.com"] = errors.New("exit 1")
	if err := s.SyncTime(); err == nil || err.Error() != "failed" {
		t.Fatalf("failed: %v", err)
	}
	delete(r.bins, "ntpd")
	if err := s.SyncTime(); !errors.Is(err, ErrNotAvailable) {
		t.Fatalf("want not_available, got %v", err)
	}
	// not root: the clock is set through sudo -n
	r2 := &fakeRun{bins: map[string]bool{"ntpd": true, "sudo": true}}
	s2 := newSys(t, r2)
	s2.IsRoot = false
	if err := s2.SyncTime(); err != nil || !strings.HasPrefix(r2.calls[0], "sudo -n /bin/ntpd -q") {
		t.Fatalf("sudo: %v %v", err, r2.calls)
	}
}
