package installer

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// partGeom is one partition as parted wrote it, in 512-byte sectors (the unit of /sys/block/<disk>/<part>/start and size).
type partGeom struct {
	Num         int
	Start, Size uint64
}

// parsePartedTable reads the output of `parted -m -s <disk> unit s print`.
func parsePartedTable(out string) ([]partGeom, error) {
	scale := uint64(1)
	var parts []partGeom
	for _, ln := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimSpace(ln), ":")
		if len(f) >= 4 && strings.HasPrefix(f[0], "/") { // disk line: path:size:transport:logical:physical:...
			if lg, err := strconv.ParseUint(f[3], 10, 64); err == nil && lg >= 512 {
				scale = lg / 512
			}
			continue
		}
		n, err := strconv.Atoi(f[0])
		if err != nil || len(f) < 4 {
			continue
		}
		st, e1 := strconv.ParseUint(strings.TrimSuffix(f[1], "s"), 10, 64)
		sz, e2 := strconv.ParseUint(strings.TrimSuffix(f[3], "s"), 10, 64)
		if e1 != nil || e2 != nil {
			return nil, fmt.Errorf("tabla_ilegible: linea de parted no valida: %q", ln)
		}
		parts = append(parts, partGeom{Num: n, Start: st * scale, Size: sz * scale})
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("tabla_ilegible: parted no mostro particiones. No se formateo nada")
	}
	return parts, nil
}

// readPartedTable asks parted what it wrote on targetDev.
func readPartedTable(targetDev string) ([]partGeom, error) {
	out, err := runRoot("parted", "-m", "-s", targetDev, "unit", "s", "print")
	if err != nil {
		return nil, fmt.Errorf("parted print: %v (%s). No se formateo nada", err, strings.TrimSpace(out))
	}
	return parsePartedTable(out)
}

func readSysUint(path string) (uint64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return v, err == nil
}

// kernelTableMismatch compares what the kernel sees under sysRoot/<disk> with what parted wrote.
// It returns "" when they are the same, otherwise a short reason.
func kernelTableMismatch(sysRoot, targetDev string, want []partGeom) string {
	disk := filepath.Base(targetDev)
	dir := filepath.Join(sysRoot, disk)
	known := map[string]bool{}
	for _, p := range want {
		name := filepath.Base(PartitionPath(targetDev, p.Num))
		known[name] = true
		st, ok1 := readSysUint(filepath.Join(dir, name, "start"))
		sz, ok2 := readSysUint(filepath.Join(dir, name, "size"))
		if !ok1 || !ok2 {
			return fmt.Sprintf("falta %s", name)
		}
		if st != p.Start || sz != p.Size {
			return fmt.Sprintf("%s: el sistema ve inicio %d y tamano %d, parted escribio %d y %d", name, st, sz, p.Start, p.Size)
		}
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if known[e.Name()] {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, e.Name(), "partition")); err == nil {
			return fmt.Sprintf("el sistema aun ve la particion vieja %s", e.Name())
		}
	}
	return ""
}

// mountedOnDisk lists "dev en punto" for every mount in /proc/mounts text whose device is targetDev or one of its partitions.
func mountedOnDisk(mounts, targetDev string) []string {
	var busy []string
	for _, ln := range strings.Split(mounts, "\n") {
		f := strings.Fields(ln)
		if len(f) < 2 || !strings.HasPrefix(f[0], targetDev) {
			continue
		}
		rest := strings.TrimPrefix(strings.TrimPrefix(f[0], targetDev), "p")
		if rest != "" && strings.Trim(rest, "0123456789") != "" {
			continue // another disk such as sdaa
		}
		busy = append(busy, f[0]+" en "+f[1])
	}
	return busy
}
