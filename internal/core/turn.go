package core

import "math"

// Points are the five landmarks of one face, in picture coordinates: the two
// eyes, the nose tip and the two mouth corners.
type Points [5][2]float64

const nose = 2

var flatPoints = [4]int{0, 1, 3, 4} // eyes and mouth corners lie almost flat

const (
	// How far the nose must leave the place a flat face would put it, as a
	// share of the distance between the eyes. A turn of about 15 degrees.
	turnDepth = 0.10
	// Frames in a row, so that one badly placed landmark is not enough.
	turnFrames = 3
)

// Turn sees that a face has depth. Eyes and mouth give the mapping a flat
// picture would follow when moved or tilted; only a real nose leaves it.
type Turn struct {
	ref  *Points
	seen int
}

// Reset forgets the face.
func (t *Turn) Reset() { *t = Turn{} }

// Add takes the landmarks of the next frame and reports a turn of a real head.
func (t *Turn) Add(p Points) bool {
	if t.ref == nil {
		t.ref = &p
		return false
	}
	if Depth(*t.ref, p) < turnDepth {
		t.seen = 0
		return false
	}
	t.seen++
	return t.seen >= turnFrames
}

// Depth is how much the nose of now differs from a flat transform of then,
// divided by the distance between the eyes.
func Depth(then, now Points) float64 {
	h, ok := homography(then, now)
	if !ok {
		return 0
	}
	x, y := then[nose][0], then[nose][1]
	w := h[6]*x + h[7]*y + 1
	eyes := math.Hypot(now[1][0]-now[0][0], now[1][1]-now[0][1])
	if math.Abs(w) < 1e-9 || eyes < 1 {
		return 0
	}
	return math.Hypot((h[0]*x+h[1]*y+h[2])/w-now[nose][0], (h[3]*x+h[4]*y+h[5])/w-now[nose][1]) / eyes
}

// homography solves for the plane transform taking the four flat points of a to
// those of b, by elimination.
func homography(a, b Points) (h [8]float64, ok bool) {
	var m [8][9]float64
	for i, k := range flatPoints {
		x, y, u, v := a[k][0], a[k][1], b[k][0], b[k][1]
		m[2*i] = [9]float64{x, y, 1, 0, 0, 0, -u * x, -u * y, u}
		m[2*i+1] = [9]float64{0, 0, 0, x, y, 1, -v * x, -v * y, v}
	}
	for col := range 8 {
		pivot := col
		for r := col + 1; r < 8; r++ {
			if math.Abs(m[r][col]) > math.Abs(m[pivot][col]) {
				pivot = r
			}
		}
		if math.Abs(m[pivot][col]) < 1e-9 {
			return h, false
		}
		m[col], m[pivot] = m[pivot], m[col]
		for r := range 8 {
			if r == col {
				continue
			}
			f := m[r][col] / m[col][col]
			for c := col; c < 9; c++ {
				m[r][c] -= f * m[col][c]
			}
		}
	}
	for i := range 8 {
		h[i] = m[i][8] / m[i][i]
	}
	return h, true
}
