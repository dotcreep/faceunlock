package vision

// Many infrared cameras made for Windows Hello keep their light off until the
// host asks for it. This file asks, with the one control Microsoft documents for
// it: MSXU_CONTROL_FACE_AUTHENTICATION.
// https://learn.microsoft.com/windows-hardware/drivers/stream/uvc-extensions-1-5

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// msxu is {0F3F95DC-2632-4C4E-92C9-A04782F43BC8} as it is stored in USB.
var msxu, _ = hex.DecodeString("dc953f0f32264e4c92c9a04782f43bc8")

const (
	faceAuthSelector = 0x06
	alternateFrames  = 0x02 // light on every other frame
	entrySize        = 8    // interface number and 7 bytes of flags

	uvcSetCur = 0x01
	uvcGetCur = 0x81
	uvcGetMax = 0x83
	uvcGetLen = 0x85

	uvciocCtrlQuery = 0xC0107521
)

// ErrNoEmitter means the camera has no standard light control. Many such cameras
// light up on their own.
var ErrNoEmitter = errors.New("camera has no standard infrared light control")

// findUnit looks in USB descriptors for Microsoft's extension unit on the video
// control interface with this number.
func findUnit(descriptors []byte, iface byte) (byte, bool) {
	inside := false
	for i := 0; i+2 <= len(descriptors); {
		n := int(descriptors[i])
		if n < 2 || i+n > len(descriptors) {
			break
		}
		d := descriptors[i : i+n]
		switch {
		case d[1] == 4 && n >= 9: // interface: video (14), control (1)
			inside = d[2] == iface && d[5] == 14 && d[6] == 1
		case inside && d[1] == 0x24 && n >= 20 && d[2] == 6 && bytes.Equal(d[4:20], msxu):
			return d[3], true
		}
		i += n
	}
	return 0, false
}

// lightRequest turns what the camera supports and uses now into the value to
// set. It returns nil when nothing has to change.
func lightRequest(supported, current []byte) ([]byte, error) {
	entries := func(p []byte) map[byte]byte {
		m := map[byte]byte{}
		for i := 0; len(p) > 0 && i < int(p[0]) && 1+(i+1)*entrySize <= len(p); i++ {
			e := p[1+i*entrySize:]
			m[e[0]] = e[1]
		}
		return m
	}
	now := entries(current)
	out := make([]byte, len(supported))
	capable, change := 0, false
	for i := 0; len(supported) > 0 && i < int(supported[0]) && 1+(i+1)*entrySize <= len(supported); i++ {
		iface, flags := supported[1+i*entrySize], supported[2+i*entrySize]
		if flags&alternateFrames == 0 {
			continue
		}
		e := out[1+capable*entrySize:]
		e[0], e[1] = iface, alternateFrames
		capable++
		change = change || now[iface] != alternateFrames
	}
	switch {
	case capable == 0:
		return nil, ErrNoEmitter
	case !change:
		return nil, nil
	}
	out[0] = byte(capable)
	return out, nil
}

type xuQuery struct {
	unit, selector, query byte
	size                  uint16
	data                  *byte
}

func query(f *os.File, unit, request byte, data []byte) error {
	q := xuQuery{unit: unit, selector: faceAuthSelector, query: request, size: uint16(len(data)), data: &data[0]}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), uvciocCtrlQuery, uintptr(unsafe.Pointer(&q)))
	runtime.KeepAlive(data)
	if errno != 0 {
		return errno
	}
	return nil
}

// control opens video device n and finds its light control.
func control(n int) (*os.File, byte, []byte, error) {
	dev, err := filepath.EvalSymlinks(fmt.Sprintf("/sys/class/video4linux/video%d/device", n))
	if err != nil {
		return nil, 0, nil, err
	}
	number, err := os.ReadFile(filepath.Join(dev, "bInterfaceNumber"))
	if err != nil {
		return nil, 0, nil, ErrNoEmitter // not a USB camera
	}
	iface, err := strconv.ParseUint(strings.TrimSpace(string(number)), 16, 8)
	if err != nil {
		return nil, 0, nil, err
	}
	descriptors, err := os.ReadFile(filepath.Join(filepath.Dir(dev), "descriptors"))
	if err != nil {
		return nil, 0, nil, err
	}
	unit, ok := findUnit(descriptors, byte(iface))
	if !ok {
		return nil, 0, nil, ErrNoEmitter
	}
	f, err := os.OpenFile(fmt.Sprintf("/dev/video%d", n), os.O_RDWR, 0)
	if err != nil {
		return nil, 0, nil, err
	}
	var length [2]byte
	if err := query(f, unit, uvcGetLen, length[:]); err != nil {
		f.Close()
		return nil, 0, nil, ErrNoEmitter
	}
	size := int(binary.LittleEndian.Uint16(length[:]))
	if size < 1+entrySize || size > 1024 {
		f.Close()
		return nil, 0, nil, ErrNoEmitter
	}
	return f, unit, make([]byte, size), nil
}

// HasEmitter reports whether EnableEmitter can work, without changing anything.
func HasEmitter(n int) bool {
	f, unit, supported, err := control(n)
	if err != nil {
		return false
	}
	defer f.Close()
	if query(f, unit, uvcGetMax, supported) != nil {
		return false
	}
	_, err = lightRequest(supported, nil)
	return err == nil
}

// EnableEmitter switches the infrared light on for streaming. The camera forgets
// it after power loss, so call it each time before opening the camera.
func EnableEmitter(n int) error {
	f, unit, supported, err := control(n)
	if err != nil {
		return err
	}
	defer f.Close()
	current := make([]byte, len(supported))
	if err := query(f, unit, uvcGetMax, supported); err != nil {
		return err
	}
	if err := query(f, unit, uvcGetCur, current); err != nil {
		return err
	}
	value, err := lightRequest(supported, current)
	if err != nil || value == nil {
		return err
	}
	return query(f, unit, uvcSetCur, value)
}
