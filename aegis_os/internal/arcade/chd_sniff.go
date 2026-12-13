package arcade

import (
	"encoding/binary"
	"os"
	"strings"
)

// sniffCHDSystem reads only the CHD header and its metadata chain (never the compressed data).
// It can name one console for sure: a GD-ROM metadata tag (CHGD/CHGT) means Dreamcast. A plain CD (CHT2/CHTR) is
// PlayStation, Saturn, Sega CD or PC Engine CD alike and the sectors are compressed, so it returns "" and the
// caller leaves the game unclassified.
// shortcut: no hunk decompression, so a CD .chd stays unclassified; upgrade by reading the first hunk (needs zlib/lzma/flac).
func sniffCHDSystem(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	head := make([]byte, 64)
	if n, _ := f.ReadAt(head, 0); n < 48 || string(head[:8]) != "MComprHD" {
		return ""
	}
	var meta uint64
	switch binary.BigEndian.Uint32(head[12:16]) {
	case 5:
		meta = binary.BigEndian.Uint64(head[48:56])
	case 3, 4:
		meta = binary.BigEndian.Uint64(head[36:44])
	default:
		return ""
	}
	for i := 0; i < 64 && meta != 0; i++ { // bounded: a broken file must not loop forever
		var e [16]byte
		if n, _ := f.ReadAt(e[:], int64(meta)); n < 16 {
			return ""
		}
		switch strings.ToUpper(string(e[:4])) {
		case "CHGD", "CHGT":
			return "dreamcast"
		}
		next := binary.BigEndian.Uint64(e[8:16])
		if next <= meta {
			return ""
		}
		meta = next
	}
	return ""
}
