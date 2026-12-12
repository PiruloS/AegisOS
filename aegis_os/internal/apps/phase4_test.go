package apps

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aegis/internal/arcade"
	"aegis/internal/state"
)

func TestNormalizeWebURLPicksSchemeByAddress(t *testing.T) {
	cases := map[string]string{
		"localhost:3000":        "http://localhost:3000",
		"192.168.1.5:8080/x":    "http://192.168.1.5:8080/x",
		"mediabox.local":        "http://mediabox.local",
		"nas":                   "http://nas",
		"example.com":           "https://example.com",
		"https://example.com/a": "https://example.com/a",
		"http://10.0.0.2:81":    "http://10.0.0.2:81",
		"user@example.com/p":    "https://user@example.com/p",
	}
	for in, want := range cases {
		_, got, err := NormalizeWebURL(in)
		if err != nil || got != want {
			t.Errorf("NormalizeWebURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestSafeRedirectBlocksPublicToPrivate(t *testing.T) {
	mk := func(raw string) *http.Request {
		r, _ := http.NewRequest(http.MethodGet, raw, nil)
		return r
	}
	if err := safeRedirect(mk("http://127.0.0.1/admin"), []*http.Request{mk("https://example.com/")}); err == nil {
		t.Errorf("public site redirecting to loopback must be refused")
	}
	if err := safeRedirect(mk("http://192.168.0.1/"), []*http.Request{mk("https://example.com/")}); err == nil {
		t.Errorf("public site redirecting to the LAN must be refused")
	}
	if err := safeRedirect(mk("https://cdn.example.net/"), []*http.Request{mk("https://example.com/")}); err != nil {
		t.Errorf("public to public is fine: %v", err)
	}
	if err := safeRedirect(mk("http://192.168.0.9/"), []*http.Request{mk("http://192.168.0.2/")}); err != nil {
		t.Errorf("a local server may redirect locally: %v", err)
	}
	via := make([]*http.Request, 5)
	for i := range via {
		via[i] = mk("https://example.com/")
	}
	if err := safeRedirect(mk("https://example.com/"), via); err == nil {
		t.Errorf("redirect chains must be capped")
	}
}

func manifestServer(body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
}

func TestManifestRefusesPathsQueuesNativeAndCapsSize(t *testing.T) {
	resetPending()
	tmp := t.TempDir()
	st := filepath.Join(tmp, "state.json")

	srv := manifestServer(`[
		{"name":"Evil","kind":"native","package":"/bin/sh"},
		{"name":"Up","kind":"native","package":"../../bin/sh"},
		{"name":"Gimp","kind":"native","package":"gimp"},
		{"name":"Radio","kind":"webapp","url":"https://radio.example.org"}
	]`)
	defer srv.Close()
	rep, _, err := ImportManifestURLReport(srv.URL, st, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if rep.Added != 1 || rep.Pending != 1 || rep.Failed != 2 {
		t.Fatalf("expected 1 web app, 1 pending, 2 refused paths; got %+v", rep)
	}
	pend := ListPending()
	if len(pend) != 1 || pend[0].Apps[0].Target != "gimp" {
		t.Fatalf("only the plain package name may wait for confirmation: %+v", pend)
	}
	for _, c := range state.Load(st).CustomApps {
		if c.Kind == "native" {
			t.Fatalf("a native app must not be installed before confirmation: %+v", c)
		}
	}

	big := manifestServer(`[` + strings.Repeat(`{"name":"x","url":"https://x.example.org"},`, 30000) + `{"name":"y"}]`)
	defer big.Close()
	if _, _, err := ImportManifestURLReport(big.URL, st, big.Client()); err == nil || !strings.Contains(err.Error(), "manifest_too_large") {
		t.Fatalf("expected manifest_too_large, got %v", err)
	}
}

func TestManifestRequiresHTTPSForPublicHosts(t *testing.T) {
	_, _, err := ImportManifestURLReport("http://example.com/apps.json", filepath.Join(t.TempDir(), "s.json"), nil)
	if err == nil || !strings.Contains(err.Error(), "manifest_requires_https") {
		t.Fatalf("expected manifest_requires_https, got %v", err)
	}
}

func TestInstallNativePackageRefusesPaths(t *testing.T) {
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "tool")
	_ = os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755)
	for _, p := range []string{bin, "../x", "a/b", "/bin/sh", `C:\tool.exe`} {
		if _, err := InstallNativePackage(p, "T", "", filepath.Join(tmp, "s.json")); err == nil || !strings.Contains(err.Error(), "native_path_not_allowed") {
			t.Errorf("%q should be refused, got %v", p, err)
		}
	}
}

func TestAppendOnBootIsIdempotentAndKeepsOldLines(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "onboot.lst"), []byte("openssh.tcz\nmpv.tcz"), 0o644) // no trailing newline
	for i := 0; i < 3; i++ {
		if err := appendOnBoot(dir, "gimp"); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "onboot.lst"))
	if string(raw) != "openssh.tcz\nmpv.tcz\ngimp.tcz\n" {
		t.Fatalf("unexpected onboot.lst: %q", raw)
	}
	if err := appendOnBoot(t.TempDir(), "gimp"); err != nil {
		t.Fatalf("a missing onboot.lst must be created: %v", err)
	}
}

func withFakeTceLoad(t *testing.T, fn func(args ...string) error) {
	t.Helper()
	old := runTceLoad
	runTceLoad = fn
	t.Cleanup(func() { runTceLoad = old })
}

func TestInstallTczUsesLocalFirstThenInternetAndSavesForReboot(t *testing.T) {
	tce := t.TempDir()
	t.Setenv("AEGIS_TCEDIR", tce)

	var calls []string
	withFakeTceLoad(t, func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	})
	warn, err := installTcz("gimp")
	if err != nil || warn != "" {
		t.Fatalf("local install: %q %v", warn, err)
	}
	if len(calls) != 1 || calls[0] != "-i gimp" {
		t.Fatalf("the local copy must be tried first, calls=%v", calls)
	}
	if raw, _ := os.ReadFile(filepath.Join(tce, "onboot.lst")); !strings.Contains(string(raw), "gimp.tcz") {
		t.Fatalf("installed package must be saved for the next boot: %q", raw)
	}

	calls = nil
	withFakeTceLoad(t, func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return errors.New("fallo")
	})
	_, err = installTcz("other")
	if err == nil || !strings.Contains(err.Error(), "necesita_internet") || len(calls) != 2 {
		t.Fatalf("expected necesita_internet after -i and -wi, got err=%v calls=%v", err, calls)
	}
}

func TestStageTczCopiesDepsAndChecksMD5(t *testing.T) {
	src := t.TempDir()
	tce := t.TempDir()
	app := []byte("app squashfs")
	lib := []byte("lib squashfs")
	sum := func(b []byte) string { s := md5.Sum(b); return hex.EncodeToString(s[:]) }
	_ = os.WriteFile(filepath.Join(src, "myapp.tcz"), app, 0o644)
	_ = os.WriteFile(filepath.Join(src, "myapp.tcz.dep"), []byte("mylib.tcz\nnot-shipped.tcz\n"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "myapp.tcz.md5.txt"), []byte(sum(app)+"  myapp.tcz\n"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "mylib.tcz"), lib, 0o644)

	if err := stageTcz(filepath.Join(src, "myapp.tcz"), tce); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"myapp.tcz", "myapp.tcz.dep", "myapp.tcz.md5.txt", "mylib.tcz"} {
		if _, err := os.Stat(filepath.Join(tce, "optional", f)); err != nil {
			t.Errorf("%s not staged: %v", f, err)
		}
	}

	_ = os.WriteFile(filepath.Join(src, "myapp.tcz.md5.txt"), []byte(strings.Repeat("0", 32)+"  myapp.tcz\n"), 0o644)
	if err := stageTcz(filepath.Join(src, "myapp.tcz"), t.TempDir()); err == nil || !strings.Contains(err.Error(), "tcz_md5_mismatch") {
		t.Fatalf("a damaged package must be refused, got %v", err)
	}
}

func TestBundleNativeEntriesCannotPointOutsideTheBundle(t *testing.T) {
	resetPending()
	tmp := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	st := filepath.Join(tmp, "state.json")
	dir := filepath.Join(tmp, "usb", "AegisBundle")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "aegis_bundle.json"), []byte(`{"name":"Mal","apps":[
		{"name":"Up","kind":"native","package":"../../../bin/sh"},
		{"name":"Abs","kind":"native","package":"/bin/sh"}]}`), 0o644)
	rep, err := ImportBundle(dir, st, repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if rep.AppsAdded != 0 || rep.Failed != 2 {
		t.Fatalf("both entries must be refused, got %+v", rep)
	}
	for _, c := range state.Load(st).CustomApps {
		t.Fatalf("nothing may be registered, found %+v", c)
	}
}

func TestBundleTczWorksOfflineAndApprovalInstallsIt(t *testing.T) {
	resetPending()
	tce := t.TempDir()
	t.Setenv("AEGIS_TCEDIR", tce)
	var calls []string
	withFakeTceLoad(t, func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil // -i succeeds: the package is already staged, so no internet is needed
	})

	tmp := t.TempDir()
	repo := arcade.NewRepository(filepath.Join(tmp, "arcade"), filepath.Join(tmp, "cores"))
	st := filepath.Join(tmp, "state.json")
	usb := filepath.Join(tmp, "usb")
	dir := filepath.Join(usb, "AegisBundle")
	_ = os.MkdirAll(filepath.Join(dir, "apps"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "apps", "myapp.tcz"), []byte("squash"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "aegis_bundle.json"), []byte(`{"name":"Offline","apps":[{"name":"MyApp","kind":"native","package":"apps/myapp.tcz"}]}`), 0o644)

	_ = AutoImportUSBBundles([]string{usb}, st, repo)
	if len(calls) != 0 {
		t.Fatalf("nothing may be installed before the user accepts, calls=%v", calls)
	}
	pend := ListPending()
	if len(pend) != 1 || pend[0].Apps[0].Kind != "native" || pend[0].Apps[0].Target != "apps/myapp.tcz" {
		t.Fatalf("expected the native app to wait for confirmation: %+v", pend)
	}
	rep, err := ApprovePending(pend[0].ID, st, repo)
	if err != nil || rep.Failed != 0 || rep.AppsAdded != 1 {
		t.Fatalf("approve: %+v %v", rep, err)
	}
	if len(calls) != 1 || calls[0] != "-i myapp" {
		t.Fatalf("expected a local install only, calls=%v", calls)
	}
	if _, err := os.Stat(filepath.Join(tce, "optional", "myapp.tcz")); err != nil {
		t.Fatalf("package must be staged in the extensions folder: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(tce, "onboot.lst")); !strings.Contains(string(raw), "myapp.tcz") {
		t.Fatalf("package must be saved for the next boot: %q", raw)
	}
}
