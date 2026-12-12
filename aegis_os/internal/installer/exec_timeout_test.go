package installer

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestExecTimeoutSlowTools(t *testing.T) {
	for _, b := range []string{"mkfs.ext4", "grub-install", "parted", "dd", "tce-load"} {
		if execTimeout(b) != slowExecTimeout {
			t.Fatalf("%s deberia usar el plazo largo", b)
		}
	}
	if execTimeout("blkid") != defaultExecTimeout {
		t.Fatal("blkid deberia usar el plazo normal")
	}
}

func TestRunWithTimeoutKillsHungCommand(t *testing.T) {
	bin, args := "sleep", []string{"5"}
	if runtime.GOOS == "windows" {
		bin, args = "powershell", []string{"-NoProfile", "-Command", "Start-Sleep 5"}
	}
	if _, err := exec.LookPath(bin); err != nil {
		t.Skip("no hay " + bin)
	}
	t0 := time.Now()
	_, err := runWithTimeout(300*time.Millisecond, bin, args...)
	if err == nil || !strings.HasPrefix(err.Error(), "timeout:") {
		t.Fatalf("se esperaba timeout, vino %v", err)
	}
	if time.Since(t0) > 4*time.Second {
		t.Fatalf("el plazo no corto el comando: %s", time.Since(t0))
	}
}

func TestInstalledGrubHasSafeMode(t *testing.T) {
	cfg := BuildInstalledGrubCfg("1111-2222", false)
	if strings.Count(cfg, "menuentry") != 3 {
		t.Fatalf("se esperaban 3 entradas:\n%s", cfg)
	}
	i := strings.Index(cfg, `menuentry "Aegis OS (modo seguro)"`)
	if i < 0 {
		t.Fatal("falta la entrada de modo seguro")
	}
	entry := cfg[i:]
	entry = entry[:strings.Index(entry, "}")]
	if !strings.Contains(entry, "aegis_safe=1") || !strings.Contains(entry, "tce=UUID=1111-2222") {
		t.Fatalf("entrada de modo seguro mal formada:\n%s", entry)
	}
	if strings.Contains(strings.Split(cfg, "menuentry")[1], "aegis_safe") {
		t.Fatal("la entrada normal no debe llevar aegis_safe")
	}
}

func TestPickStageBase(t *testing.T) {
	t.Setenv("AEGIS_STAGE_DIR", t.TempDir())
	d, err := pickStageBase(1 << 20)
	if err != nil || d == "" {
		t.Fatalf("pickStageBase = %q, %v", d, err)
	}
	if _, err := pickStageBase(^uint64(0) >> 2); err == nil && runtime.GOOS == "linux" {
		t.Fatal("se esperaba sin_espacio_temporal con una necesidad enorme")
	}
}

func TestKernelNotInformed(t *testing.T) {
	if !kernelNotInformed("Error: Partition(s) 3 on /dev/sdb have been written, but we have been unable to inform the kernel") {
		t.Fatal("deberia tolerarse")
	}
	if kernelNotInformed("Error: Could not stat device") {
		t.Fatal("no deberia tolerarse")
	}
}
