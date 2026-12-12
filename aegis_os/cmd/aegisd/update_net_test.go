package main

import (
	"archive/tar"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"aegis/internal/updatenet"
)

func netCall(t *testing.T, line string) NetResponse {
	t.Helper()
	var r NetResponse
	if err := json.Unmarshal(updateNetCommand(line), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func netPkg(priv ed25519.PrivateKey, ver string, tamper bool) []byte {
	man := []byte(`{"version":"` + ver + `","files":[]}`)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, man))
	if tamper {
		man = []byte(`{"version":"` + ver + `","files":[1]}`)
	}
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for n, d := range map[string][]byte{"manifest.json": man, "manifest.sig": []byte(sig), "boot/vmlinuz64": []byte("k")} {
		tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(d)), Typeflag: tar.TypeReg})
		tw.Write(d)
	}
	tw.Close()
	return b.Bytes()
}

func TestUpdateNetCommands(t *testing.T) {
	data := t.TempDir()
	t.Setenv("AEGIS_DATA_DIR", data)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	pkg := netPkg(priv, "9.0.0", false)
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/open/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"tag_name":"v9.0.0","body":"n","assets":[{"name":"aegis.tar","size":%d,"browser_download_url":"http://%s/dl"}]}`, len(pkg), r.Host)
	})
	mux.HandleFunc("/dl", func(w http.ResponseWriter, r *http.Request) { w.Write(pkg) })
	mux.HandleFunc("/repos/acme/secret/releases/latest", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	oa, oi, oc, ob, ofb, oap := netAPIBase, netInsecure, netCurrent, netClient, netFreeBytes, netApply
	defer func() {
		netAPIBase, netInsecure, netCurrent, netClient, netFreeBytes, netApply = oa, oi, oc, ob, ofb, oap
	}()
	netAPIBase, netInsecure = srv.URL, true
	netCurrent = func() string { return "1.2.0" }
	netFreeBytes = func(string) (uint64, error) { return 1 << 30, nil }
	var applied string
	netApply = func(dir string) (UpdateJob, bool) { applied = dir; return UpdateJob{Kind: "apply"}, true }
	// the real key is not the test key: a package signed by the test key must be refused
	r := netCall(t, `{"cmd":"update_source_set","owner":"acme","repo":"open"}`)
	if !r.OK || r.Source.Repo != "open" {
		t.Fatalf("%+v", r)
	}
	if r := netCall(t, `{"cmd":"update_source_set","owner":"a/b","repo":"x"}`); r.OK || r.Error != "bad_source" {
		t.Fatalf("%+v", r)
	}
	if r := netCall(t, `{"cmd":"update_net_check"}`); !r.OK || r.Check == nil || r.Check.Latest != "9.0.0" || !r.Check.Newer || r.Check.URL == "" {
		t.Fatalf("%+v", r)
	}
	waitJob := func() NetJob {
		for i := 0; i < 200; i++ {
			if j := netCall(t, `{"cmd":"update_net_status"}`).Job; j != nil && j.Done {
				return *j
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("el trabajo no termino")
		return NetJob{}
	}
	netSvc.mu.Lock()
	netSvc.job = NetJob{}
	netSvc.mu.Unlock()
	netCall(t, `{"cmd":"update_net_download"}`)
	if j := waitJob(); j.OK || j.Code != "bad_signature" || applied != "" {
		t.Fatalf("firma de otra clave debia fallar: %+v", j) // embedded key != test key
	}
	netPubKey = pub
	defer func() { netPubKey = nil }()
	netCall(t, `{"cmd":"update_net_download"}`)
	if j := waitJob2(t); !j.OK || !j.Applying || applied == "" || j.Version != "9.0.0" {
		t.Fatalf("bajar y aplicar: %+v applied=%q", j, applied)
	}
	// private repo
	netCall(t, `{"cmd":"update_source_set","owner":"acme","repo":"secret"}`)
	if r := netCall(t, `{"cmd":"update_net_check"}`); r.OK || r.Error != "source_private" {
		t.Fatalf("%+v", r)
	}
	// unsigned USB package
	root := filepath.Join(data, updPackageDirName, "usbpkg")
	os.MkdirAll(root, 0o755)
	os.WriteFile(filepath.Join(root, "manifest.json"), []byte("{}"), 0o644)
	if r := netCall(t, `{"cmd":"update_pkg_sig","path":"`+filepath.ToSlash(root)+`"}`); !r.OK || r.Signature != updatenet.SigUnsigned {
		t.Fatalf("%+v", r)
	}
	if r := netCall(t, `{"cmd":"update_pkg_sig","path":"/etc"}`); r.OK || r.Error != "not_allowed" {
		t.Fatalf("%+v", r)
	}
}

func waitJob2(t *testing.T) NetJob {
	time.Sleep(50 * time.Millisecond)
	for i := 0; i < 200; i++ {
		netSvc.mu.Lock()
		j := netSvc.job
		netSvc.mu.Unlock()
		if j.Done {
			return j
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no termino")
	return NetJob{}
}

func TestUpdateNetDefaultSource(t *testing.T) {
	t.Setenv("AEGIS_DATA_DIR", t.TempDir())
	if s := loadNetSource(); s.Owner != "PiruloS" || s.Repo != "AegisOS" {
		t.Fatalf("%+v", s)
	}
}
