package core

import "math"

// CropSize is the side of the aligned grey face crop. Alignment puts the eyes at
// fixed places in it.
const CropSize = 112

const (
	eyeHalfW, eyeHalfH = 8, 5
	eyeY               = 52
	// Likeness of an eye to the same eye when first seen. Measured on an
	// infrared camera: open eyes stay near 0.73, closed lids near 0.
	eyeShut, eyeOpen = 0.35, 0.55
	// Longer than this many frames is not a blink.
	maxShut = 30
)

var eyeX = [2]int{38, 74}

// Blink sees eyes change and come back, which a printed photo cannot do.
type Blink struct {
	ref  [2][]float64
	shut int
}

// Reset forgets the face, for when it is lost or is someone else's.
func (b *Blink) Reset() { *b = Blink{} }

// eye returns one eye area with brightness and contrast taken out.
func eye(img []byte, cx int) []float64 {
	out := make([]float64, 0, 4*eyeHalfW*eyeHalfH)
	var sum float64
	for y := eyeY - eyeHalfH; y < eyeY+eyeHalfH; y++ {
		for x := cx - eyeHalfW; x < cx+eyeHalfW; x++ {
			v := float64(img[y*CropSize+x])
			out = append(out, v)
			sum += v
		}
	}
	mean := sum / float64(len(out))
	var vary float64
	for i := range out {
		out[i] -= mean
		vary += out[i] * out[i]
	}
	dev := math.Sqrt(vary/float64(len(out))) + 1
	for i := range out {
		out[i] /= dev
	}
	return out
}

func likeness(a, b []float64) (s float64) {
	for i := range a {
		s += a[i] * b[i]
	}
	return s / float64(len(a))
}

// Add takes the next aligned crop of one face and reports a finished blink.
func (b *Blink) Add(crop []byte) bool {
	if len(crop) != CropSize*CropSize {
		return false
	}
	now := [2][]float64{eye(crop, eyeX[0]), eye(crop, eyeX[1])}
	if b.ref[0] == nil {
		b.ref = now
		return false
	}
	left, right := likeness(b.ref[0], now[0]), likeness(b.ref[1], now[1])
	switch {
	case max(left, right) < eyeShut: // both eyes, not a shadow over one
		b.shut++
	case min(left, right) > eyeOpen:
		done := b.shut > 0 && b.shut <= maxShut
		b.shut = 0
		return done
	}
	return false
}
