package arcade

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func orderPads(guidA, guidB string) []PadInfo {
	return []PadInfo{{Index: 0, Name: "Pad A", GUID: guidA}, {Index: 2, Name: "Pad B", GUID: guidB}}
}

func TestOrderPlayersMissingSavedPad(t *testing.T) {
	// M-1: saved order [A,B], only B connected -> B is player 1.
	pads := []PadInfo{{Index: 0, Name: "Pad B", GUID: gOther}}
	base := AssignPlayers(pads, nil)
	got := OrderPlayers(base, pads, nil, []string{gUnk, gOther, "", ""})
	if got[0] != 0 {
		t.Fatalf("B must be player 1: %v", got)
	}
	// Two connected, the first saved one is gone: the rest keep their relative order, packed up.
	pads = []PadInfo{{Index: 0, Name: "Pad C", GUID: "cc" + gOther[2:]}, {Index: 1, Name: "Pad B", GUID: gOther}}
	got = OrderPlayers(AssignPlayers(pads, nil), pads, nil, []string{gUnk, gOther, "cc" + gOther[2:], ""})
	if got[0] != 1 || got[1] != 0 {
		t.Fatalf("B then C expected: %v", got)
	}
}

func TestOrderPlayersKeepsPhoneSlot(t *testing.T) {
	// M-2: A=0, B=2, phone on player 2 (index 1). Saved [B]: J1=B, J2 stays the phone, A goes to J3.
	pads := []PadInfo{{Index: 0, Name: "Pad A", GUID: gUnk}, {Index: 1, Name: "Aegis Virtual Pad 2"}, {Index: 2, Name: "Pad B", GUID: gOther}}
	phone := []int{2}
	got := OrderPlayers(AssignPlayers(pads, phone), pads, phone, []string{gOther, "", "", ""})
	if got[0] != 2 || got[1] != 1 || got[2] != 0 {
		t.Fatalf("phone must stay on player 2: %v", got)
	}
}

func TestPadListCache(t *testing.T) {
	calls := 0
	now := time.Unix(1000, 0)
	l := newPadLauncher(t, orderPads(gUnk, gOther))
	l.ListPads = func() []PadInfo { calls++; return orderPads(gUnk, gOther) }
	l.padNow = func() time.Time { return now }
	if err := l.SwapPlayersOrder(1, 2); err != nil {
		t.Fatal(err)
	}
	_ = l.PadsReport()
	if calls != 1 {
		t.Fatalf("one burst must list once, got %d", calls)
	}
	now = now.Add(3 * time.Second)
	_ = l.PadsReport()
	if calls != 2 {
		t.Fatalf("after the TTL it must list again, got %d", calls)
	}
}

func TestGUIDIgnoresCRCAndVersion(t *testing.T) {
	pad := "030000005e0400008e02000014010000"
	db := "03000000" + "ffff" + "5e0400008e02" + "0000" + "0000" + "0000,x360,a:b0,platform:linux,\n"
	// pad bytes 2-3 are "0000", so build a db line whose CRC and version differ.
	db = pad[:4] + "abcd" + pad[8:24] + "7777" + pad[28:] + ",x360,a:b0,platform:linux,\n"
	if !dbHasGUID(strings.ToLower(db), pad) {
		t.Fatal("same pad with another CRC and version must be known")
	}
	if dbHasGUID(strings.ToLower(db), "030000005e0400008e03000014010000") {
		t.Fatal("another product must not match")
	}
}

func TestCustomNameCutByRunes(t *testing.T) {
	s := &PadStore{Path: t.TempDir() + "/p.json"}
	name := strings.Repeat("é", 70)
	if err := s.SetCustomMapping(gUnk, name, "a:b0,b:b1,x:b2,y:b3"); err != nil {
		t.Fatal(err)
	}
	got := s.Load().Pads[gUnk].Name
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != 60 {
		t.Fatalf("name %q", got)
	}
}
