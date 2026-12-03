package dewarp

import (
	"image"
	"math"
	"sort"
)

// Colour matching. Every sensor of a multi-sensor head runs its own exposure
// and white balance, so the pictures differ in brightness and tint and the
// panorama reads as stripes. Neighbouring sensors overlap by a few degrees;
// there they look at the same thing, so the ratio of their colours is how far
// apart they are.
//
// One gain per sensor is not enough: the difference changes along a seam
// (ceiling against wall), and a single number per sensor makes fixing one
// seam push the error onto the next. So each seam is measured in a few bands
// from top to bottom, each side takes half of the difference, and the
// correction ramps across the sensor from what its left seam needs to what
// its right seam needs. Every seam then agrees, and the middle of each sensor
// is barely touched.
//
// The correction is measured from each frame, not stored: the camera's
// exposure follows the scene, so yesterday's numbers are wrong today. The
// player does the same sums on a small copy of the video frame
// (web-next/src/lib/dewarp/colour.ts); change one, change both.

const (
	// GainBands is the number of bands a seam is measured in, top to bottom.
	GainBands = 4

	seamRows = 40 // sample rows per seam
	seamCols = 7  // sample columns per seam
	// A band with fewer usable pairs than this takes the whole seam's value;
	// a seam with fewer is left alone.
	seamMinPairs = 10
	// Dark pixels and clipped ones carry no usable ratio (noise, clipping).
	seamLumaLo, seamLumaHi = 48.0, 240.0
	// A pair whose two sides differ by more than this is not the same thing
	// seen twice (a near object in front of a far one) and is dropped.
	seamMaxLog = 0.35
	// White balance differs far less between sensors than exposure does, so
	// a channel may stray only this far (in log) from the brightness change.
	seamMaxTint = 0.06
	// The correction is bounded so a wild measurement cannot blow a picture
	// out. The player stores gains in 8 bits over 0..2, so stay inside that.
	gainMin, gainMax = 0.6, 1.6
)

// GainMap is the colour correction for one frame: for each band and each
// sensor, the gain per channel at the sensor's left seam and at its right
// seam. Between the two it is interpolated; see At.
//
// Layout: [band][2*sensor + side][channel], side 0 = left, 1 = right. This is
// also the pixel layout of the texture the player's shader reads.
type GainMap [GainBands][2 * MaxSensors][3]float64

// UnitGainMap changes nothing.
func UnitGainMap() GainMap {
	var g GainMap
	for b := range g {
		for i := range g[b] {
			g[b][i] = [3]float64{1, 1, 1}
		}
	}
	return g
}

// At is the gain for a sample of sensor i: frac is how far across the sensor
// the output point is in yaw (0 at its left seam, 1 at its right, clamped),
// y how far down the source frame the sample is (0..1).
func (g *GainMap) At(i int, frac, y float64) [3]float64 {
	frac = math.Min(math.Max(frac, 0), 1)
	// Band centres sit at (b+0.5)/GainBands, like texel centres.
	fb := math.Min(math.Max(y*GainBands-0.5, 0), GainBands-1)
	b0 := int(fb)
	b1 := min(b0+1, GainBands-1)
	tb := fb - float64(b0)
	var out [3]float64
	for c := 0; c < 3; c++ {
		top := g[b0][2*i][c]*(1-frac) + g[b0][2*i+1][c]*frac
		bot := g[b1][2*i][c]*(1-frac) + g[b1][2*i+1][c]*frac
		out[c] = top*(1-tb) + bot*tb
	}
	return out
}

// SeamPair is one direction both sensors at a seam can see: where it lands in
// the sensor left of the seam and in the one right of it (positions in the
// whole source frame, 0..1). Seam s lies between sensors s-1 and s.
type SeamPair struct {
	Seam int     `json:"seam"`
	LX   float64 `json:"lx"`
	LY   float64 `json:"ly"`
	RX   float64 `json:"rx"`
	RY   float64 `json:"ry"`
}

// SeamPairs lists the sample directions for colour matching: a grid across
// the overlap at every seam, in the head's own frame (the mount's tilt and
// roll do not move the overlap in the source frame).
func (p Params) SeamPairs() []SeamPair {
	q := p
	q.Tilt, q.Roll, q.VShift = 0, 0, 0
	q.HFov = float64(q.Sensors) * q.Spacing
	q.VFov = deg(84)
	q.Blend = deg(8)
	var out []SeamPair
	for s := 1; s < q.Sensors; s++ {
		uSeam := float64(s) / float64(q.Sensors)
		for r := 0; r < seamRows; r++ {
			v := 0.04 + 0.92*float64(r)/float64(seamRows-1)
			for c := 0; c < seamCols; c++ {
				off := float64(c-seamCols/2) / float64(seamCols/2)
				m := q.Map(uSeam+off*(q.Blend/2/q.HFov)*0.9, v)
				if !m.AOK || !m.BOK {
					continue
				}
				pair := SeamPair{Seam: s, LX: m.AX, LY: m.AY, RX: m.BX, RY: m.BY}
				if m.BX < m.AX {
					pair.LX, pair.LY, pair.RX, pair.RY = m.BX, m.BY, m.AX, m.AY
				}
				out = append(out, pair)
			}
		}
	}
	return out
}

// GainMapFromPairs turns colour samples into the correction. sample returns
// the colour (0..255 per channel) of the source frame at a position 0..1.
func GainMapFromPairs(pairs []SeamPair, sensors int, sample func(x, y float64) (r, g, b float64)) GainMap {
	out := UnitGainMap()
	if sensors < 2 || sensors > MaxSensors {
		return out
	}
	// logs[seam][band][channel]: every usable pair's log(left / right).
	// Band GainBands collects the whole seam.
	var logs [MaxSensors][GainBands + 1][3][]float64
	luma := func(c [3]float64) float64 { return 0.299*c[0] + 0.587*c[1] + 0.114*c[2] }
	for _, p := range pairs {
		if p.Seam < 1 || p.Seam >= sensors {
			continue
		}
		var l, r [3]float64
		l[0], l[1], l[2] = sample(p.LX, p.LY)
		r[0], r[1], r[2] = sample(p.RX, p.RY)
		if ll, lr := luma(l), luma(r); ll < seamLumaLo || ll > seamLumaHi || lr < seamLumaLo || lr > seamLumaHi {
			continue
		}
		var d [3]float64
		same := true
		for c := 0; c < 3; c++ {
			// +1 keeps a zero channel finite and damps noise in the dark.
			d[c] = math.Log((l[c] + 1) / (r[c] + 1))
			same = same && math.Abs(d[c]) <= seamMaxLog
		}
		if !same {
			continue
		}
		band := min(max(int((p.LY+p.RY)/2*GainBands), 0), GainBands-1)
		for c := 0; c < 3; c++ {
			logs[p.Seam][band][c] = append(logs[p.Seam][band][c], d[c])
			logs[p.Seam][GainBands][c] = append(logs[p.Seam][GainBands][c], d[c])
		}
	}
	for s := 1; s < sensors; s++ {
		for b := 0; b < GainBands; b++ {
			// The median shrugs off the pairs that do not really see the same
			// thing (a near object sits at different angles in two sensors).
			var d [3]float64
			src := b
			if len(logs[s][b][0]) < seamMinPairs {
				src = GainBands
			}
			if len(logs[s][src][0]) >= seamMinPairs {
				for c := 0; c < 3; c++ {
					d[c] = median(logs[s][src][c])
				}
			}
			mean := (d[0] + d[1] + d[2]) / 3
			for c := 0; c < 3; c++ {
				dc := mean + math.Min(math.Max(d[c]-mean, -seamMaxTint), seamMaxTint)
				clamp := func(g float64) float64 { return math.Min(math.Max(g, gainMin), gainMax) }
				// Each side moves half way: the left sensor's right edge
				// down by d/2, the right sensor's left edge up by d/2.
				out[b][2*(s-1)+1][c] = clamp(math.Exp(-dc / 2))
				out[b][2*s][c] = clamp(math.Exp(dc / 2))
			}
		}
	}
	return out
}

func median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	if n := len(s); n%2 == 1 {
		return s[n/2]
	} else {
		return (s[n/2-1] + s[n/2]) / 2
	}
}

// SeamGainMap measures the correction that matches src's sensors.
func SeamGainMap(src *image.RGBA, p Params) GainMap {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	return GainMapFromPairs(p.SeamPairs(), p.Sensors, func(x, y float64) (r, g, b float64) {
		// A small box, not one pixel: JPEG noise would otherwise dominate.
		px := min(max(int(x*float64(w)), 1), w-2)
		py := min(max(int(y*float64(h)), 1), h-2)
		for dy := -1; dy <= 1; dy++ {
			o := src.Pix[(py+dy)*src.Stride+(px-1)*4:]
			for dx := 0; dx < 3; dx++ {
				r += float64(o[dx*4])
				g += float64(o[dx*4+1])
				b += float64(o[dx*4+2])
			}
		}
		return r / 9, g / 9, b / 9
	})
}
