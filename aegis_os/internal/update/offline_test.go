package update

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The live ISO (no tce= in cmdline) updates the free slot; the active slot and the user's data stay byte for byte.
func TestApplyOfflineKeepsDataAndActive(t *testing.T) {
	r := newRig(t, "A", "A")
	r.installSlot("A", "0.9.0", "core-v1")
	r.setCmdline("quiet aegis_live") // live: Apply must refuse, ApplyOffline must work
	if _, err := r.u.Apply(makePkg(t, "0.9.1", goodFiles("0.9.1", "core-v2"))); !errors.Is(err, ErrLive) {
		t.Fatalf("Apply en live: %v", err)
	}
	for i := 0; i < 50; i++ { // fake user data in the TCE root, outside tceA/tceB
		p := filepath.Join(r.tce, "arcade", "roms", string(rune('a'+i%26)), "g"+string(rune('0'+i%10))+".rom")
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("rom"+p), 0o644)
	}
	os.WriteFile(filepath.Join(r.tce, "settings.json"), []byte("{}"), 0o644)
	data := func() map[string]string {
		m := snapshot(t, r.tce)
		for k := range m {
			if rel, _ := filepath.Rel(r.tce, k); len(rel) >= 4 && rel[:4] == "tceA" || len(rel) >= 4 && rel[:4] == "tceB" {
				delete(m, k)
			}
		}
		return m
	}
	dataBefore, activeBefore := data(), snapshot(t, filepath.Join(r.efi, "boot", "A"))
	if in := r.u.Inspect(); in.Layout != "ab" || in.Version != "0.9.0" || in.Active != "A" {
		t.Fatalf("inspect: %+v", in)
	}
	tgt, err := r.u.ApplyOffline(makePkg(t, "0.9.1", goodFiles("0.9.1", "core-v2")))
	if err != nil || tgt != "B" {
		t.Fatalf("offline: %v %s", err, tgt)
	}
	if e := r.env(); e["trial"] != "B" || e["slot"] != "A" {
		t.Fatalf("env: %v", e)
	}
	if !sameSnap(dataBefore, data()) || !sameSnap(activeBefore, snapshot(t, filepath.Join(r.efi, "boot", "A"))) {
		t.Fatal("datos o espacio activo cambiaron")
	}
	// Unconfirmed trial on B does not block a second offline update.
	if _, err := r.u.ApplyOffline(makePkg(t, "0.9.2", goodFiles("0.9.2", "core-v3"))); err != nil {
		t.Fatalf("segunda: %v", err)
	}
	// Bad package: nothing becomes valid in B, A untouched.
	bad := makePkg(t, "0.9.3", goodFiles("0.9.3", "core-v4"))
	os.WriteFile(filepath.Join(bad, "boot", "vmlinuz64"), []byte("tampered"), 0o644)
	if _, err := r.u.ApplyOffline(bad); !errors.Is(err, ErrBadPackage) {
		t.Fatalf("paquete malo: %v", err)
	}
	if !sameSnap(activeBefore, snapshot(t, filepath.Join(r.efi, "boot", "A"))) {
		t.Fatal("A cambio")
	}
}
