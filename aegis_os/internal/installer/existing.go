package installer

import (
	"os"
	"strings"

	"aegis/internal/update"
)

// WipeConfirmPhrase must arrive exactly as "confirm_wipe" to erase a disk that already holds AegisOS.
const WipeConfirmPhrase = "BORRAR TODO"

// Existing describes an AegisOS already installed on a disk (found by the partition labels AEGIS_EFI + AEGIS_TCE).
type Existing struct {
	EFIDev  string `json:"efi_dev"`
	TCEDev  string `json:"tce_dev"`
	Layout  string `json:"layout"` // ab | legacy | unknown
	Active  string `json:"active_slot,omitempty"`
	Version string `json:"version,omitempty"`
	Pending bool   `json:"pending,omitempty"`
}

// partLabel returns the filesystem label of a partition ("" if unknown). Replaced in tests.
var partLabel = func(dev string) string {
	out, err := runRoot("blkid", "-s", "LABEL", "-o", "value", dev)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// inspectEFI mounts the EFI partition read only and reads its A/B state. Replaced in tests.
var inspectEFI = func(dev string) update.Inspection {
	dir, err := os.MkdirTemp("", "aegis_inspect")
	if err != nil {
		return update.Inspection{Layout: "unknown"}
	}
	defer os.Remove(dir)
	if _, err := runRoot("mount", "-o", "ro,nosuid,nodev,noexec", dev, dir); err != nil {
		return update.Inspection{Layout: "unknown"}
	}
	defer runRoot("umount", dir)
	return update.New(update.Config{EFIRoot: dir}).Inspect()
}

// DetectExisting looks for an installed AegisOS on disk (never writes). nil: none found.
// Any partition labelled AEGIS_TCE counts as existing data, even if the EFI partition is gone.
func DetectExisting(disk string) *Existing {
	var ex Existing
	found := false
	for _, p := range partitionGlob(disk) {
		switch partLabel(p) {
		case "AEGIS_EFI":
			ex.EFIDev, found = p, true
		case "AEGIS_TCE":
			ex.TCEDev, found = p, true
		}
	}
	if !found {
		return nil
	}
	ex.Layout = "unknown"
	if ex.EFIDev != "" {
		in := inspectEFI(ex.EFIDev)
		ex.Layout, ex.Active, ex.Version, ex.Pending = in.Layout, in.Active, in.Version, in.Pending
	}
	return &ex
}

// detectExisting is DetectExisting; tests replace it.
var detectExisting = DetectExisting
