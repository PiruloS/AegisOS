package qr

import "testing"

func TestQREncodeFinderPatternsAndSizes(t *testing.T) {
	sz1, bits1, err := Encode("http://10.0.2.15:8765")
	if err != nil {
		t.Fatal(err)
	}
	if sz1 != 25 || len(bits1) != sz1*sz1 {
		t.Fatalf("unexpected size=%d len=%d", sz1, len(bits1))
	}
	at := func(sz int, b string, x, y int) byte {
		return b[y*sz+x]
	}
	// Verify all three 7x7 finder corners have outer black border & center 3x3 black
	for _, corner := range [][2]int{{0, 0}, {sz1 - 7, 0}, {0, sz1 - 7}} {
		cx, cy := corner[0], corner[1]
		if at(sz1, bits1, cx, cy) != '1' || at(sz1, bits1, cx+3, cy+3) != '1' || at(sz1, bits1, cx+1, cy+1) != '0' {
			t.Fatalf("broken finder pattern at %d,%d", cx, cy)
		}
	}
	// Dark module at (8, size-8)
	if at(sz1, bits1, 8, sz1-8) != '1' {
		t.Fatalf("missing dark module")
	}

	sz2, bits2, err := Encode("http://192.168.100.254:8765/download/AegisRemote.apk")
	if err != nil {
		t.Fatal(err)
	}
	if sz2 != 33 || len(bits2) != 33*33 {
		t.Fatalf("expected version 4 (33x33), got %d", sz2)
	}
}
