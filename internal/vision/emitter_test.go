package vision

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"
)

func TestFindUnit(t *testing.T) {
	iface := func(n byte) []byte { return []byte{9, 4, n, 0, 1, 14, 1, 0, 0} }
	unit := func(id byte) []byte {
		return append(append([]byte{26, 0x24, 6, id}, msxu...), 0, 0, 0, 0, 0, 0)
	}
	d := bytes.Join([][]byte{iface(0), unit(4), iface(2), unit(10)}, nil)
	if id, ok := findUnit(d, 2); !ok || id != 10 {
		t.Fatal(id, ok)
	}
	if _, ok := findUnit(d, 1); ok {
		t.Fatal("found on the wrong interface")
	}
	if _, ok := findUnit([]byte{0, 0, 9}, 2); ok {
		t.Fatal("broken descriptors")
	}
}

func TestLightRequest(t *testing.T) {
	// Values read from a ThinkPad T490.
	supported := []byte{1, 3, 3, 0, 0, 0, 0, 0, 0}
	off := []byte{1, 3, 1, 0, 0, 0, 0, 0, 0}
	on := []byte{1, 3, 2, 0, 0, 0, 0, 0, 0}
	if got, err := lightRequest(supported, off); err != nil || !bytes.Equal(got, on) {
		t.Fatal(got, err)
	}
	if got, err := lightRequest(supported, on); err != nil || got != nil {
		t.Fatal("wrote although already on", got, err)
	}
	// Only off and background subtraction: leave the camera alone.
	if _, err := lightRequest([]byte{1, 3, 5, 0, 0, 0, 0, 0, 0}, off); !errors.Is(err, ErrNoEmitter) {
		t.Fatal(err)
	}
	// A count larger than the data must not read past it.
	if _, err := lightRequest([]byte{9, 3}, off); !errors.Is(err, ErrNoEmitter) {
		t.Fatal(err)
	}
}

// Run with FACEUNLOCK_CAMERA=1. It puts the camera back to its default, light
// off, and checks that EnableEmitter turns it on.
func TestEmitter(t *testing.T) {
	if os.Getenv("FACEUNLOCK_CAMERA") == "" {
		t.Skip("needs the camera")
	}
	n, err := FindIR()
	if err != nil {
		t.Fatal(err)
	}
	f, unit, value, err := control(n)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	copy(value, []byte{1, 3, 1})
	if err := query(f, unit, uvcSetCur, value); err != nil {
		t.Fatal(err)
	}
	measure := func(label string) (lit int) {
		c, err := OpenCamera(n)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		var seen []int
		img := newFrame()
		defer img.Close()
		for start := time.Now(); time.Since(start) < 2*time.Second && len(seen) < 30; {
			if !c.cap.Read(&img) {
				break
			}
			v := int(img.Mean().Val1)
			seen = append(seen, v)
			if v >= darkMean {
				lit++
			}
		}
		t.Log(label, seen)
		return lit
	}
	measure("light off:")
	if err := EnableEmitter(n); err != nil {
		t.Fatal(err)
	}
	if measure("after EnableEmitter:") == 0 {
		t.Fatal("still black")
	}
}
