//go:build !linux

package arcade

import (
	"os"
	"strings"
)

func freeMBForPath(p string) int64 {
	return 10240
}

func ensureWritableDir(dir string) error {
	return os.MkdirAll(dir, 0o755)
}

func discoverLinuxBlockVolumes(primaryBase string) []StorageVolume {
	return nil
}

func ensureMountRW(vol StorageVolume) error {
	return nil
}

// EnsureExtraDisksMounted is a no-op outside Linux.
func EnsureExtraDisksMounted(dirs []string) {}

func importDiskImage(imgPath, destRomsRoot string, scanDir func(dir string)) error {
	rawPath := imgPath
	if strings.HasSuffix(strings.ToLower(imgPath), ".img.gz") {
		tmpRaw, cleanup, err := decompressGzipToTemp(imgPath, destRomsRoot)
		if err != nil {
			return err
		}
		defer cleanup()
		rawPath = tmpRaw
	}
	tmpDir, err := pickWorkDir(destRomsRoot, fileSizeMB(rawPath)+64, workDirPrefix)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)
	if err := extractSevenZipArchive(rawPath, tmpDir); err != nil {
		return err
	}
	for _, root := range collectImageRomRoots(tmpDir) {
		scanDir(root)
	}
	return nil
}
