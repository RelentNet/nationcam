package dewarp

import (
	"image"
	"image/draw"
	"math"
	"runtime"
	"sync"
)

// MaxOutputWidth caps a remapped still. Source frames are at most 8 MP; this
// keeps one remap to a few hundred milliseconds whatever the camera sends.
const MaxOutputWidth = 4320

// OutputSize is the size of the dewarped picture for a source of the given
// width: same width (capped), height from the projection's natural aspect.
func (p Params) OutputSize(srcWidth int) (w, h int) {
	w = srcWidth
	if w > MaxOutputWidth {
		w = MaxOutputWidth
	}
	h = int(math.Round(float64(w) / p.Aspect()))
	h -= h % 2
	if h < 2 {
		h = 2
	}
	return w, h
}

// Remap draws the dewarped picture of src: one bilinear lookup per output
// pixel per contributing sensor, black where no sensor sees. It is the still
// counterpart of the player's fragment shader and uses the same Map.
func Remap(src image.Image, p Params) *image.RGBA {
	b := src.Bounds()
	in, ok := src.(*image.RGBA)
	if !ok || b.Min != (image.Point{}) {
		in = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(in, in.Bounds(), src, b.Min, draw.Src)
	}
	w, h := p.OutputSize(b.Dx())
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	var gains GainMap
	if p.MatchColor {
		gains = SeamGainMap(in, p)
	}
	// gain is the colour correction for a sample: which sensor it came from
	// and how far across that sensor the output point is.
	gain := func(s Sample, x, y float64) [3]float64 {
		if !p.MatchColor {
			return [3]float64{1, 1, 1}
		}
		i := min(max(int(x*float64(p.Sensors)), 0), p.Sensors-1)
		return gains.At(i, s.F-float64(i), y)
	}
	clamp := func(c float64) uint8 {
		if c >= 254.5 {
			return 255
		}
		return uint8(c + 0.5)
	}

	workers := runtime.GOMAXPROCS(0)
	if workers > h {
		workers = h
	}
	var wg sync.WaitGroup
	for k := 0; k < workers; k++ {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			for y := k; y < h; y += workers {
				row := out.Pix[y*out.Stride : y*out.Stride+w*4]
				v := (float64(y) + 0.5) / float64(h)
				for x := 0; x < w; x++ {
					s := p.Map((float64(x)+0.5)/float64(w), v)
					var r, g, bl float64
					if s.AOK && s.WB < 1 {
						ar, ag, ab := bilinear(in, s.AX, s.AY)
						k := gain(s, s.AX, s.AY)
						r, g, bl = ar*k[0]*(1-s.WB), ag*k[1]*(1-s.WB), ab*k[2]*(1-s.WB)
					}
					if s.BOK && s.WB > 0 {
						br, bg, bb := bilinear(in, s.BX, s.BY)
						k := gain(s, s.BX, s.BY)
						r, g, bl = r+br*k[0]*s.WB, g+bg*k[1]*s.WB, bl+bb*k[2]*s.WB
					}
					o := row[x*4 : x*4+4 : x*4+4]
					o[0], o[1], o[2], o[3] = clamp(r), clamp(g), clamp(bl), 255
				}
			}
		}(k)
	}
	wg.Wait()
	return out
}

// bilinear samples img at (u, v) in 0..1, clamping at the edges like the
// shader's CLAMP_TO_EDGE texture.
func bilinear(img *image.RGBA, u, v float64) (r, g, b float64) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	fx := u*float64(w) - 0.5
	fy := v*float64(h) - 0.5
	x0, y0 := int(math.Floor(fx)), int(math.Floor(fy))
	tx, ty := fx-float64(x0), fy-float64(y0)
	x1, y1 := x0+1, y0+1
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > w-1 {
		x1 = w - 1
	}
	if y1 > h-1 {
		y1 = h - 1
	}
	if x0 > w-1 {
		x0 = w - 1
	}
	if y0 > h-1 {
		y0 = h - 1
	}
	p00 := img.Pix[y0*img.Stride+x0*4:]
	p10 := img.Pix[y0*img.Stride+x1*4:]
	p01 := img.Pix[y1*img.Stride+x0*4:]
	p11 := img.Pix[y1*img.Stride+x1*4:]
	mix := func(c int) float64 {
		top := float64(p00[c])*(1-tx) + float64(p10[c])*tx
		bot := float64(p01[c])*(1-tx) + float64(p11[c])*tx
		return top*(1-ty) + bot*ty
	}
	return mix(0), mix(1), mix(2)
}
