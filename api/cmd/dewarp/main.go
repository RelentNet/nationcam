// Command dewarp applies a camera projection (videos.projection, DAN-567) to
// a still on disk, so a profile or a camera's tuning can be checked without a
// deploy:
//
//	go run ./cmd/dewarp -in frame.jpg -out flat.jpg \
//	    -projection '{"profile":"axis-p3807-pve","tilt":12}'
//
// With -fit it instead searches the lens numbers (focal, k1, k2, spacing) that
// make neighbouring sensors agree where they overlap, and prints them. Use a
// frame of a distant, detailed scene: nearby objects sit at different angles
// in two sensors (parallax) and pull the fit off.
//
// Add -fit-sensors to also fit each sensor's own yaw, pitch, roll and focal
// scale (the profile's sensor_cal), for a head whose sensors are not mounted
// alike. It prints a sensor_cal array ready to paste into a projection.
package main

import (
	"flag"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"math"
	"os"

	"github.com/brandon-relentnet/nationcam/api/internal/dewarp"
)

func main() {
	in := flag.String("in", "", "source still (JPEG or PNG)")
	out := flag.String("out", "", "output JPEG")
	proj := flag.String("projection", `{"profile":"axis-p3807-pve"}`, "projection JSON")
	fit := flag.Bool("fit", false, "fit focal/k1/k2/spacing to the seams and print them")
	fitSensors := flag.Bool("fit-sensors", false, "with -fit: also fit each sensor's yaw, pitch, roll and scale")
	flag.Parse()
	if *in == "" || (*out == "" && !*fit) {
		flag.Usage()
		os.Exit(2)
	}
	p, err := dewarp.Parse([]byte(*proj))
	if err != nil || p == nil {
		fail("projection: %v", err)
	}
	f, err := os.Open(*in)
	if err != nil {
		fail("%v", err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		fail("decode: %v", err)
	}
	params, _ := p.Params()

	if *fit {
		best, start, cost := fitSeams(img, params, *fitSensors)
		fmt.Printf("seam cost %.3f (was %.3f)\n", cost, start)
		fmt.Printf(`"focal":%.4f,"k1":%.4f,"k2":%.4f,"spacing":%.3f,"sensor_pitch":%.3f`+"\n",
			best.Focal, best.K1, best.K2, best.Spacing*180/math.Pi, best.SensorPitch*180/math.Pi)
		if *fitSensors {
			fmt.Print(`"sensor_cal":[`)
			for i := 0; i < best.Sensors; i++ {
				c := best.Cal[i]
				if i > 0 {
					fmt.Print(",")
				}
				fmt.Printf(`{"yaw":%.3f,"pitch":%.3f,"roll":%.3f,"scale":%.4f}`,
					c.Yaw*180/math.Pi, c.Pitch*180/math.Pi, c.Roll*180/math.Pi, c.Scale)
			}
			fmt.Println("]")
		}
		params = best
		if *out == "" {
			return
		}
	}

	o, err := os.Create(*out)
	if err != nil {
		fail("%v", err)
	}
	defer o.Close()
	if err := jpeg.Encode(o, dewarp.Remap(img, params), &jpeg.Options{Quality: 90}); err != nil {
		fail("encode: %v", err)
	}
}

func fail(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	os.Exit(1)
}

// fitSeams is a coordinate descent on the lens numbers, minimising how much
// two neighbouring sensors disagree about the strip of sky they both see.
//
// With perSensor it also moves each sensor on its own. The seams only say how
// neighbours sit relative to each other, so a small pull toward zero keeps the
// four from drifting together (which the shared numbers already describe).
func fitSeams(img image.Image, start dewarp.Params, perSensor bool) (dewarp.Params, float64, float64) {
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)

	cost := func(p dewarp.Params) float64 {
		c := seamCost(rgba, p)
		for i := 0; i < p.Sensors; i++ {
			k := p.Cal[i]
			c += 2 * (k.Yaw*k.Yaw + k.Pitch*k.Pitch + k.Roll*k.Roll + k.Scale*k.Scale)
		}
		return c
	}
	best, bestCost := start, cost(start)
	startCost := seamCost(rgba, start)
	type knob struct {
		get  func(*dewarp.Params) *float64
		step float64
	}
	knobs := []knob{
		{func(p *dewarp.Params) *float64 { return &p.Focal }, 0.08},
		{func(p *dewarp.Params) *float64 { return &p.K1 }, 0.08},
		{func(p *dewarp.Params) *float64 { return &p.K2 }, 0.04},
		{func(p *dewarp.Params) *float64 { return &p.Spacing }, 0.02},
		{func(p *dewarp.Params) *float64 { return &p.SensorPitch }, 0.03},
	}
	if perSensor {
		for i := 0; i < start.Sensors; i++ {
			knobs = append(knobs,
				knob{func(p *dewarp.Params) *float64 { return &p.Cal[i].Yaw }, 0.01},
				knob{func(p *dewarp.Params) *float64 { return &p.Cal[i].Pitch }, 0.01},
				knob{func(p *dewarp.Params) *float64 { return &p.Cal[i].Roll }, 0.01},
				knob{func(p *dewarp.Params) *float64 { return &p.Cal[i].Scale }, 0.01},
			)
		}
	}
	for round := 0; round < 200; round++ {
		improved := false
		for i := range knobs {
			for _, dir := range []float64{1, -1} {
				try := best
				*knobs[i].get(&try) += dir * knobs[i].step
				if try.Focal < 0.3 || try.Spacing < 0.35 {
					continue
				}
				if c := cost(try); c < bestCost {
					best, bestCost, improved = try, c, true
				}
			}
		}
		if !improved {
			for i := range knobs {
				knobs[i].step /= 2
			}
			if knobs[0].step < 0.0005 {
				break
			}
		}
	}
	return best, startCost, seamCost(rgba, best)
}

// seamCost samples a grid of rays around each seam through both sensors and
// returns the mean absolute colour difference where both see the ray, plus a
// penalty when they barely overlap (otherwise "no overlap" would score best).
func seamCost(img *image.RGBA, p dewarp.Params) float64 {
	q := p
	q.Tilt, q.Roll, q.VShift = 0, 0, 0
	q.HFov = float64(q.Sensors) * q.Spacing
	q.VFov = 100 * math.Pi / 180
	q.Blend = 12 * math.Pi / 180
	var sum float64
	var n, tried int
	for s := 1; s < q.Sensors; s++ {
		uSeam := float64(s) / float64(q.Sensors)
		for dy := 0; dy < 160; dy++ {
			v := 0.05 + 0.9*float64(dy)/159
			for dx := -12; dx <= 12; dx++ {
				u := uSeam + float64(dx)/12*(q.Blend/2/q.HFov)*0.98
				m := q.Map(u, v)
				tried++
				if !m.AOK || !m.BOK {
					continue
				}
				ar, ag, ab := at(img, m.AX, m.AY)
				br, bg, bb := at(img, m.BX, m.BY)
				sum += math.Abs(ar-br) + math.Abs(ag-bg) + math.Abs(ab-bb)
				n++
			}
		}
	}
	if n < tried/4 {
		return math.Inf(1)
	}
	return sum / float64(n) / 3
}

func at(img *image.RGBA, u, v float64) (r, g, b float64) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	x := min(max(int(u*float64(w)), 0), w-1)
	y := min(max(int(v*float64(h)), 0), h-1)
	px := img.Pix[y*img.Stride+x*4:]
	return float64(px[0]), float64(px[1]), float64(px[2])
}
