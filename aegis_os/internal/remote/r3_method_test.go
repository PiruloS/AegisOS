package remote

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// R3 (B-2): every route in postOnlyAPIs answers 405 to GET and HEAD, and the guarded handler never runs.
func TestPostOnlyAPIsRefuseGET(t *testing.T) {
	ran := false
	h := crossSiteGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ran = true }))
	for p := range postOnlyAPIs {
		for _, m := range []string{http.MethodGet, http.MethodHead} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(m, p, nil))
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s = %d, want 405", m, p, rec.Code)
			}
		}
	}
	if ran {
		t.Fatal("handler ran for a GET on a post-only route")
	}
}

func TestSnapshotListsPairedPhones(t *testing.T) {
	s := &Server{writers: map[*tcpClient]struct{}{}}
	s.writers[&tcpClient{ip: "192.168.1.33", since: 20}] = struct{}{}
	s.writers[&tcpClient{ip: "192.168.1.9", since: 10}] = struct{}{}
	snap := s.Snapshot()
	if len(snap.PairedPhones) != 2 || snap.PairedPhones[0].IP != "192.168.1.9" || snap.PairedPhones[1].Since != 20 {
		t.Fatalf("paired_phones = %+v", snap.PairedPhones)
	}
}
