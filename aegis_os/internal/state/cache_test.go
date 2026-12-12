package state

import (
	"path/filepath"
	"testing"
)

func TestLoadCacheSeesSaveAndIsolatesCopies(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	st := Load(p)
	st.Favorites = []string{"nes:a.nes"}
	if err := SaveAtomic(st, p); err != nil {
		t.Fatal(err)
	}
	a := Load(p)
	a.Favorites[0] = "changed"
	b := Load(p)
	if len(b.Favorites) != 1 || b.Favorites[0] != "nes:a.nes" {
		t.Fatalf("cache leaked a caller edit: %v", b.Favorites)
	}
	b.Favorites = []string{"x", "y"}
	if err := SaveAtomic(b, p); err != nil {
		t.Fatal(err)
	}
	if got := Load(p); len(got.Favorites) != 2 {
		t.Fatalf("stale cache after save: %v", got.Favorites)
	}
}
