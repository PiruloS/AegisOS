package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func autoCall(t *testing.T, line string) AutoView {
	t.Helper()
	var r struct {
		OK   bool      `json:"ok"`
		Auto *AutoView `json:"auto"`
	}
	if err := json.Unmarshal(updateAutoCommand(line), &r); err != nil || r.Auto == nil {
		t.Fatalf("%v %+v", err, r)
	}
	return *r.Auto
}

func TestAutoCheckAtBoot(t *testing.T) {
	t.Setenv("AEGIS_DATA_DIR", t.TempDir())
	var hits int32
	var path atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		path.Store(r.URL.Path)
		fmt.Fprint(w, `{"tag_name":"v0.10.0","body":"n","assets":[{"name":"aegis.tar","size":5,"browser_download_url":"http://x/dl"}]}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	oa, oi, oc := netAPIBase, netInsecure, netCurrent
	defer func() { netAPIBase, netInsecure, netCurrent = oa, oi, oc }()
	netAPIBase, netInsecure = srv.URL, true
	netCurrent = func() string { return "0.9.0" }

	if v := autoCall(t, `{"cmd":"update_auto_get"}`); !v.Enabled || v.Checked {
		t.Fatalf("por defecto debe estar encendida y sin consultar: %+v", v)
	}
	runAutoCheck()
	v := *autoUpdateView()
	if !v.Checked || !v.Newer || v.Latest != "0.10.0" || v.Current != "0.9.0" || v.Error != "" {
		t.Fatalf("0.10.0 debe ser mayor que 0.9.0: %+v", v)
	}
	if p, _ := path.Load().(string); p != "/repos/PiruloS/AegisOS/releases/latest" {
		t.Fatalf("ruta %q", p)
	}
	// off: no request is made and the setting survives
	if v := autoCall(t, `{"cmd":"update_auto_set","enabled":false}`); v.Enabled {
		t.Fatal("no se apago")
	}
	n := atomic.LoadInt32(&hits)
	runAutoCheck()
	if atomic.LoadInt32(&hits) != n || autoEnabled() {
		t.Fatal("apagada: no debe consultar")
	}
	if r := autoCall(t, `{"cmd":"update_auto_set","enabled":true}`); !r.Enabled {
		t.Fatal("no se encendio")
	}
}
