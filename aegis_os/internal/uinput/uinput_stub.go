//go:build !linux

package uinput

import "errors"

// OpenLinux returns an error on non-Linux hosts (used when compiling host unit tests).
func OpenLinux() (Sink, error) {
	return nil, errors.New("uinput solo disponible en Linux")
}
