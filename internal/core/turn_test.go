package core

import (
	"math"
	"math/rand/v2"
	"testing"
)

// view projects a head, in eye distances, turned by yaw and pitch (degrees) and
// seen from a distance. noseDepth 0 is a flat print of it.
func view(yaw, pitch, noseDepth, shift float64, jitter *rand.Rand) Points {
	head := [5][3]float64{{-0.5, 0, 0}, {0.5, 0, 0}, {0, 0.55, -noseDepth}, {-0.4, 1.1, 0}, {0.4, 1.1, 0}}
	sy, cy := math.Sincos(yaw * math.Pi / 180)
	sp, cp := math.Sincos(pitch * math.Pi / 180)
	var out Points
	for i, p := range head {
		x, y, z := p[0], p[1]-0.55, p[2]
		x, z = x*cy+z*sy, -x*sy+z*cy
		y, z = y*cp-z*sp, y*sp+z*cp
		scale := 60 * 6 / (6 + z)
		out[i] = [2]float64{320 + shift + x*scale, 180 + y*scale}
		if jitter != nil {
			out[i][0] += jitter.NormFloat64() * 0.7
			out[i][1] += jitter.NormFloat64() * 0.7
		}
	}
	return out
}

func turned(noseDepth float64, pose func(i int) (yaw, pitch, shift float64)) bool {
	r := rand.New(rand.NewPCG(1, 2))
	var t Turn
	for i := range 120 {
		yaw, pitch, shift := pose(i)
		if t.Add(view(yaw, pitch, noseDepth, shift, r)) {
			return true
		}
	}
	return false
}

func TestTurn(t *testing.T) {
	// Waved about, tilted and swung much further than a head turns.
	waved := func(i int) (float64, float64, float64) {
		a := float64(i) / 9
		return 40 * math.Sin(a), 30 * math.Sin(a*1.7), 80 * math.Sin(a*2.3)
	}
	if turned(0, waved) {
		t.Fatal("a flat picture passed")
	}
	still := func(int) (float64, float64, float64) { return 0, 0, 0 }
	if turned(0.45, still) {
		t.Fatal("landmark noise passed")
	}
	look := func(i int) (float64, float64, float64) { return min(float64(i), 22), 0, 0 }
	if !turned(0.45, look) {
		t.Fatal("a real turn was missed")
	}
}
