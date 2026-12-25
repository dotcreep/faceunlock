package vision

import (
	"os"
	"testing"
	"time"

	"faceunlock/internal/core"
)

// Run with FACEUNLOCK_CAMERA=1 while sitting in front of the laptop. Nothing is
// saved.
func TestCamera(t *testing.T) {
	if os.Getenv("FACEUNLOCK_CAMERA") == "" {
		t.Skip("needs the camera and a face")
	}
	n, err := FindIR()
	if err != nil {
		t.Fatal(err)
	}
	e, err := NewEngine("../../models")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	c, err := OpenCamera(n)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var shots [][]float32
	frames := 0
	for time.Since(start) < 8*time.Second && len(shots) < 12 {
		f, err := e.Next(c, false)
		if err != nil {
			t.Fatal(err)
		}
		frames++
		if f.Shot != nil {
			if len(shots) == 0 {
				t.Logf("first face after %d ms", time.Since(start).Milliseconds())
			}
			shots = append(shots, f.Shot)
		}
	}
	t.Logf("/dev/video%d: %d lit frames, %d with one face, %d ms", n, frames, len(shots), time.Since(start).Milliseconds())
	if len(shots) < 2 {
		t.Fatal("no face found")
	}
	low := 1.0
	for _, s := range shots[1:] {
		low = min(low, core.Cosine(shots[0], s))
	}
	t.Logf("vector length %d, lowest similarity to the first shot %.2f", len(shots[0]), low)
}
