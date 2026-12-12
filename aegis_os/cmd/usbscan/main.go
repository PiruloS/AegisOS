// usbscan lists what the smart USB scan of aegisd would take from a folder or drive. It only reads the source.
//
//	usbscan -vol E:\ROMs -out D:\AegisOS\.tmp_iso\scan_roms        (list only)
//	usbscan -vol E:\BIOs -out D:\AegisOS\.tmp_iso\scan_bios -copy  (also copies the firmware into <out>/bios)
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"aegis/internal/arcade"
)

func main() {
	vol := flag.String("vol", "", "folder or drive to scan (read only)")
	out := flag.String("out", "", "folder that receives the listing (never the source)")
	cp := flag.Bool("copy", false, "also install into <out>/arcade (bios and roms)")
	flag.Parse()
	if *vol == "" || *out == "" {
		fmt.Fprintln(os.Stderr, "usage: usbscan -vol <dir> -out <dir> [-copy]")
		os.Exit(2)
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	l := arcade.ListUSB(*vol)
	sort.Strings(l.Bios)
	b, _ := json.MarshalIndent(l, "", "  ")
	_ = os.WriteFile(filepath.Join(*out, "listing.json"), b, 0o644)
	roms := 0
	for _, n := range l.Roms {
		roms += n
	}
	fmt.Printf("visited=%d bios=%d machines=%q roms=%d systems=%d\n", l.Visited, len(l.Bios), l.Machines, roms, len(l.Roms))
	for _, s := range l.Bios {
		fmt.Println("  BIOS", s)
	}
	keys := make([]string, 0, len(l.Roms))
	for k := range l.Roms {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("  ROMS %-14s %d\n", k, l.Roms[k])
	}
	if *cp {
		repo := arcade.NewRepository(filepath.Join(*out, "arcade"), "")
		rep := arcade.ImportFromUSBReport(repo, []string{*vol})
		fmt.Println(rep.Summary)
		fmt.Printf("copied=%d failed=%d warnings=%d\n", rep.Copied, rep.Failed, len(rep.Warnings))
		for _, e := range rep.Errors {
			fmt.Println("  ERR", e)
		}
	}
}
