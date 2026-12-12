//go:build linux

package uinput

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"
)

const (
	uiDevCreate  = 0x5501
	uiDevDestroy = 0x5502
	uiSetEvBit   = 0x40045564
	uiSetKeyBit  = 0x40045565
	uiSetRelBit  = 0x40045566
	uiSetAbsBit  = 0x40045567
	uiSetPropBit = 0x4004556E

	busUSB           = 0x03
	inputPropPointer = 0x00
)

type inputEvent struct {
	Sec   int64
	Usec  int64
	Type  uint16
	Code  uint16
	Value int32
}

type inputID struct {
	Bustype uint16
	Vendor  uint16
	Product uint16
	Version uint16
}

type uinputUserDev struct {
	Name         [80]byte
	ID           inputID
	FFEffectsMax uint32
	Absmax       [64]int32
	Absmin       [64]int32
	Absfuzz      [64]int32
	Absflat      [64]int32
}

// LinuxSink writes input events directly to /dev/uinput virtual devices.
type LinuxSink struct {
	mu      sync.Mutex
	mouseFD int
	kbdFD   int
	padFDs  [PadSlots]int
}

// OpenLinux creates virtual AirMouse, Keyboard, and 4 Gamepad devices via /dev/uinput.
func OpenLinux() (*LinuxSink, error) {
	s := &LinuxSink{mouseFD: -1, kbdFD: -1}
	for i := range s.padFDs {
		s.padFDs[i] = -1
	}

	mfd, err := createMouseDev()
	if err != nil {
		return nil, err
	}
	s.mouseFD = mfd

	if kfd, err := createKbdDev(); err == nil {
		s.kbdFD = kfd
	}
	for slot := 1; slot <= PadSlots; slot++ {
		if pfd, err := createPadDev(slot); err == nil {
			s.padFDs[slot-1] = pfd
		}
	}
	return s, nil
}

func ioctl(fd int, req uintptr, val uintptr) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, val)
	if errno != 0 {
		return errno
	}
	return nil
}

func writeUserDev(fd int, dev *uinputUserDev) error {
	buf := (*(*[unsafe.Sizeof(*dev)]byte)(unsafe.Pointer(dev)))[:]
	if _, err := syscall.Write(fd, buf); err != nil {
		return err
	}
	return ioctl(fd, uiDevCreate, 0)
}

func createMouseDev() (int, error) {
	fd, err := syscall.Open("/dev/uinput", syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return -1, err
	}
	_ = ioctl(fd, uiSetEvBit, EvKey)
	_ = ioctl(fd, uiSetKeyBit, BtnLeft)
	_ = ioctl(fd, uiSetKeyBit, BtnRight)
	_ = ioctl(fd, uiSetEvBit, EvRel)
	_ = ioctl(fd, uiSetRelBit, RelX)
	_ = ioctl(fd, uiSetRelBit, RelY)
	_ = ioctl(fd, uiSetRelBit, RelWheel)
	_ = ioctl(fd, uiSetPropBit, inputPropPointer)

	var dev uinputUserDev
	copy(dev.Name[:], "Aegis AirMouse")
	dev.ID = inputID{Bustype: busUSB, Vendor: 0x18D1, Product: 0xAE00, Version: 1}
	if err := writeUserDev(fd, &dev); err != nil {
		_ = syscall.Close(fd)
		return -1, err
	}
	return fd, nil
}

func createKbdDev() (int, error) {
	fd, err := syscall.Open("/dev/uinput", syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return -1, err
	}
	_ = ioctl(fd, uiSetEvBit, EvKey)
	for _, code := range KeyboardKeys {
		_ = ioctl(fd, uiSetKeyBit, uintptr(code))
	}
	var dev uinputUserDev
	copy(dev.Name[:], "Aegis Keyboard")
	dev.ID = inputID{Bustype: busUSB, Vendor: 0x18D1, Product: 0xAE10, Version: 1}
	if err := writeUserDev(fd, &dev); err != nil {
		_ = syscall.Close(fd)
		return -1, err
	}
	return fd, nil
}

func createPadDev(slot int) (int, error) {
	fd, err := syscall.Open("/dev/uinput", syscall.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return -1, err
	}
	_ = ioctl(fd, uiSetEvBit, EvKey)
	for _, code := range PadKeys {
		_ = ioctl(fd, uiSetKeyBit, uintptr(code))
	}
	_ = ioctl(fd, uiSetEvBit, EvAbs)
	_ = ioctl(fd, uiSetAbsBit, AbsX)
	_ = ioctl(fd, uiSetAbsBit, AbsY)
	_ = ioctl(fd, uiSetAbsBit, AbsRX)
	_ = ioctl(fd, uiSetAbsBit, AbsRY)
	_ = ioctl(fd, uiSetAbsBit, AbsHat0X)
	_ = ioctl(fd, uiSetAbsBit, AbsHat0Y)

	var dev uinputUserDev
	copy(dev.Name[:], fmt.Sprintf("Aegis Virtual Pad %d", slot))
	dev.ID = inputID{Bustype: busUSB, Vendor: 0x18D1, Product: uint16(0xAE01 + slot - 1), Version: 1}
	dev.Absmin[AbsX], dev.Absmax[AbsX] = -32767, 32767
	dev.Absmin[AbsY], dev.Absmax[AbsY] = -32767, 32767
	dev.Absmin[AbsRX], dev.Absmax[AbsRX] = -32767, 32767
	dev.Absmin[AbsRY], dev.Absmax[AbsRY] = -32767, 32767
	dev.Absmin[AbsHat0X], dev.Absmax[AbsHat0X] = -1, 1
	dev.Absmin[AbsHat0Y], dev.Absmax[AbsHat0Y] = -1, 1
	if err := writeUserDev(fd, &dev); err != nil {
		_ = syscall.Close(fd)
		return -1, err
	}
	return fd, nil
}

func emit(fd int, typ, code uint16, val int32) {
	if fd < 0 {
		return
	}
	ev := inputEvent{Type: typ, Code: code, Value: val}
	buf := (*(*[unsafe.Sizeof(ev)]byte)(unsafe.Pointer(&ev)))[:]
	_, _ = syscall.Write(fd, buf)
}

func emitSync(fd int) {
	emit(fd, EvSyn, SynReport, 0)
}

func (s *LinuxSink) MoveMouse(dx, dy int32) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if dx != 0 {
		emit(s.mouseFD, EvRel, RelX, dx)
	}
	if dy != 0 {
		emit(s.mouseFD, EvRel, RelY, dy)
	}
	if dx != 0 || dy != 0 {
		emitSync(s.mouseFD)
	}
}

func (s *LinuxSink) MouseWheel(dy int32) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if dy != 0 {
		emit(s.mouseFD, EvRel, RelWheel, dy)
		emitSync(s.mouseFD)
	}
}

func (s *LinuxSink) MouseBtn(btn int, down bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	code := uint16(BtnLeft)
	if btn == 1 {
		code = BtnRight
	}
	v := int32(0)
	if down {
		v = 1
	}
	emit(s.mouseFD, EvKey, code, v)
	emitSync(s.mouseFD)
}

func (s *LinuxSink) MouseClick(btn int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	code := uint16(BtnLeft)
	if btn == 1 {
		code = BtnRight
	}
	emit(s.mouseFD, EvKey, code, 1)
	emitSync(s.mouseFD)
	emit(s.mouseFD, EvKey, code, 0)
	emitSync(s.mouseFD)
}

func (s *LinuxSink) padFD(slot int) int {
	if slot < 1 || slot > PadSlots {
		return -1
	}
	return s.padFDs[slot-1]
}

func (s *LinuxSink) PadBtn(slot int, code uint16, down bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fd := s.padFD(slot)
	if fd < 0 {
		return
	}
	v := int32(0)
	if down {
		v = 1
	}
	emit(fd, EvKey, code, v)
	emitSync(fd)
}

func (s *LinuxSink) PadHat(slot int, hx, hy int32) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fd := s.padFD(slot)
	if fd < 0 {
		return
	}
	emit(fd, EvAbs, AbsHat0X, hx)
	emit(fd, EvAbs, AbsHat0Y, hy)
	emitSync(fd)
}

func (s *LinuxSink) PadAxis(slot int, ax, ay int32) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fd := s.padFD(slot)
	if fd < 0 {
		return
	}
	emit(fd, EvAbs, AbsX, ax)
	emit(fd, EvAbs, AbsY, ay)
	emitSync(fd)
}

func (s *LinuxSink) PadAxis2(slot int, rx, ry int32) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fd := s.padFD(slot)
	if fd < 0 {
		return
	}
	emit(fd, EvAbs, AbsRX, rx)
	emit(fd, EvAbs, AbsRY, ry)
	emitSync(fd)
}

func (s *LinuxSink) PadReleaseAll(slot int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fd := s.padFD(slot)
	if fd < 0 {
		return
	}
	for _, code := range PadKeys {
		emit(fd, EvKey, code, 0)
	}
	emit(fd, EvAbs, AbsHat0X, 0)
	emit(fd, EvAbs, AbsHat0Y, 0)
	emit(fd, EvAbs, AbsX, 0)
	emit(fd, EvAbs, AbsY, 0)
	emit(fd, EvAbs, AbsRX, 0)
	emit(fd, EvAbs, AbsRY, 0)
	emitSync(fd)
}

func (s *LinuxSink) KeyTap(code uint16) {
	s.KeyChord(false, code)
}

func (s *LinuxSink) KeyChord(shift bool, code uint16) {
	if shift {
		s.KeyCombo([]uint16{KeyLeftShift}, code)
		return
	}
	s.KeyCombo(nil, code)
}

// KeyCombo presses mods in order, taps code, then releases the modifiers in reverse order.
func (s *LinuxSink) KeyCombo(mods []uint16, code uint16) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kbdFD < 0 || code == 0 {
		return
	}
	for _, m := range mods {
		emit(s.kbdFD, EvKey, m, 1)
		emitSync(s.kbdFD)
	}
	emit(s.kbdFD, EvKey, code, 1)
	emitSync(s.kbdFD)
	emit(s.kbdFD, EvKey, code, 0)
	emitSync(s.kbdFD)
	for i := len(mods) - 1; i >= 0; i-- {
		emit(s.kbdFD, EvKey, mods[i], 0)
		emitSync(s.kbdFD)
	}
}

func (s *LinuxSink) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	closeDev := func(fd *int) {
		if *fd >= 0 {
			_ = ioctl(*fd, uiDevDestroy, 0)
			_ = syscall.Close(*fd)
			*fd = -1
		}
	}
	closeDev(&s.mouseFD)
	closeDev(&s.kbdFD)
	for i := range s.padFDs {
		closeDev(&s.padFDs[i])
	}
}
