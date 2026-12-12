package installer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const partedOut = `BYT;
/dev/sdb:20971520s:scsi:512:512:gpt:QEMU HARDDISK:;
1:2048s:4095s:2048s::primary:bios_grub;
2:4096s:266239s:262144s:fat32:ESP:boot, esp;
3:266240s:20969471s:20703232s:ext4:AEGIS_TCE:;
`

func fakeSys(t *testing.T, disk string, parts map[string][2]string) string {
	root := t.TempDir()
	for name, g := range parts {
		d := filepath.Join(root, disk, name)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(d, "start"), []byte(g[0]+"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(d, "size"), []byte(g[1]+"\n"), 0o644)
		_ = os.WriteFile(filepath.Join(d, "partition"), []byte("1\n"), 0o644)
	}
	return root
}

func TestParsePartedTable(t *testing.T) {
	p, err := parsePartedTable(partedOut)
	if err != nil || len(p) != 3 || p[2].Start != 266240 || p[2].Size != 20703232 {
		t.Fatalf("parse: %v %+v", err, p)
	}
	if _, err := parsePartedTable("Error: nada"); err == nil {
		t.Fatal("se esperaba error sin particiones")
	}
	p, _ = parsePartedTable("/dev/x:100s:scsi:4096:4096:gpt:X:;\n1:2s:3s:2s::a:;\n")
	if p[0].Start != 16 || p[0].Size != 16 {
		t.Fatalf("sector de 4096 mal escalado: %+v", p)
	}
}

func TestKernelTableMismatch(t *testing.T) {
	want, _ := parsePartedTable(partedOut)
	good := map[string][2]string{"sdb1": {"2048", "2048"}, "sdb2": {"4096", "262144"}, "sdb3": {"266240", "20703232"}}
	if m := kernelTableMismatch(fakeSys(t, "sdb", good), "/dev/sdb", want); m != "" {
		t.Fatalf("no deberia haber diferencia: %s", m)
	}
	// An old install of another shape: sdb3 starts elsewhere and an old sdb4 is still there.
	old := map[string][2]string{"sdb1": {"2048", "2048"}, "sdb2": {"4096", "262144"}, "sdb3": {"266240", "1000000"}, "sdb4": {"2000000", "100"}}
	if m := kernelTableMismatch(fakeSys(t, "sdb", old), "/dev/sdb", want); m == "" {
		t.Fatal("se esperaba diferencia con la tabla vieja")
	}
	extra := map[string][2]string{"sdb1": {"2048", "2048"}, "sdb2": {"4096", "262144"}, "sdb3": {"266240", "20703232"}, "sdb4": {"2000000", "100"}}
	if m := kernelTableMismatch(fakeSys(t, "sdb", extra), "/dev/sdb", want); !strings.Contains(m, "sdb4") {
		t.Fatalf("se esperaba la particion vieja sdb4: %q", m)
	}
	if m := kernelTableMismatch(t.TempDir(), "/dev/sdb", want); m == "" {
		t.Fatal("sin particiones en sysfs debe fallar")
	}
}

func TestMountedOnDisk(t *testing.T) {
	m := "/dev/sdb2 /mnt/a vfat rw 0 0\n/dev/sdba1 /mnt/b ext4 rw 0 0\n/dev/sda1 / ext4 rw 0 0\n/dev/sdb /x ext4 rw 0 0\n"
	got := mountedOnDisk(m, "/dev/sdb")
	if len(got) != 2 {
		t.Fatalf("se esperaban sdb2 y sdb, vino %v", got)
	}
	if len(mountedOnDisk("/dev/nvme0n1p2 /m ext4 rw 0 0\n", "/dev/nvme0n1")) != 1 {
		t.Fatal("falta nvme0n1p2")
	}
	if len(mountedOnDisk("/dev/sda1 / ext4 rw 0 0\n", "/dev/sdb")) != 0 {
		t.Fatal("sdb no esta montado")
	}
}

func TestSlowToolsM4(t *testing.T) {
	for _, b := range []string{"sync", "chown", "umount", "mount"} {
		if execTimeout(b) != slowExecTimeout {
			t.Fatalf("%s deberia usar el plazo largo", b)
		}
	}
}
