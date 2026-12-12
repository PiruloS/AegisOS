//go:build !linux

package update

import "errors"

// DiskFree solo existe en Linux; en otros sistemas las pruebas inyectan Config.FreeBytes.
func DiskFree(string) (uint64, error) { return 0, errors.New("DiskFree: solo Linux") }
