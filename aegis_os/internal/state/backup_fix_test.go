package state

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// L-1: a backup made with the PIN off turns it off on restore: the plan says so.
func TestPlanWarnsWhenRestoreChangesRequirePIN(t *testing.T) {
	f := newBackupFixture(t)
	res, err := RunBackup(f.cfg, f.usb)
	if err != nil {
		t.Fatal(err)
	}
	SetRequirePIN(f.cfg.StatePath, true)
	plan, err := PlanRestore(f.cfg, res.Dir)
	if err != nil || plan.PinChange != "off" {
		t.Fatalf("want off, got %q %v", plan.PinChange, err)
	}
	SetRequirePIN(f.cfg.StatePath, false)
	if plan, err = PlanRestore(f.cfg, res.Dir); err != nil || plan.PinChange != "" {
		t.Fatalf("no change expected, got %q %v", plan.PinChange, err)
	}
}

// L-3: a file that appears between the plan and the apply still goes into the undo copy.
func TestApplyRestoreLooksAgainAtWhatExists(t *testing.T) {
	f := newBackupFixture(t)
	res, err := RunBackup(f.cfg, f.usb)
	if err != nil {
		t.Fatal(err)
	}
	srm := filepath.Join(f.saves, "nes", "Demo.srm")
	_ = os.Remove(srm)
	plan, err := PlanRestore(f.cfg, res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	write(t, srm, "APPEARED-LATER")
	rr, err := ApplyRestore(f.cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(rr.UndoDir, "saves", "nes", "Demo.srm")); got != "APPEARED-LATER" {
		t.Fatalf("undo copy has %q", got)
	}
	if read(t, srm) != "SAVE-A" {
		t.Fatal("not restored")
	}
}

// L-4: the undo copy and the restored file land on one disk here (a temp folder), so both sizes must fit together.
func TestRestoreSumsUndoAndDestinationOnOneDisk(t *testing.T) {
	f := newBackupFixture(t)
	res, err := RunBackup(f.cfg, f.usb)
	if err != nil {
		t.Fatal(err)
	}
	srm := filepath.Join(f.saves, "nes", "Demo.srm")
	write(t, srm, "SAVE-B")
	plan, err := PlanRestore(f.cfg, res.Dir)
	if err != nil {
		t.Fatal(err)
	}
	old := FreeBytes
	defer func() { FreeBytes = old }()
	// The margin is 16 MB: room for one 6-byte file plus margin, but not for two.
	FreeBytes = func(string) (uint64, error) { return minMargin + 8, nil }
	if _, err := ApplyRestore(f.cfg, plan); ErrCode(err) != "no_space" {
		t.Fatalf("want no_space for the sum, got %v", err)
	}
	if read(t, srm) != "SAVE-B" {
		t.Fatal("nothing may change")
	}
	FreeBytes = func(string) (uint64, error) { return 1 << 30, nil }
	if _, err := ApplyRestore(f.cfg, plan); err != nil {
		t.Fatal(err)
	}
}

// L-5: a file too big for FAT32 is a no_space with its own text.
func TestDiskFullErrorTextsAndLstat(t *testing.T) {
	if se := DiskFullError(syscall.ENOSPC, "a.srm"); se == nil || se.Code != "no_space" {
		t.Fatalf("%v", se)
	}
	se := DiskFullError(&os.PathError{Op: "write", Path: "x", Err: syscall.EFBIG}, "big.iso")
	if se == nil || se.Code != "no_space" || !strings.Contains(se.Detail, "FAT32") {
		t.Fatalf("EFBIG: %v", se)
	}
	if DiskFullError(errors.New("other"), "x") != nil {
		t.Fatal("other errors are not disk full")
	}
	if err := classify(syscall.EFBIG, "big.iso"); ErrCode(err) != "no_space" {
		t.Fatalf("classify: %v", err)
	}
}
