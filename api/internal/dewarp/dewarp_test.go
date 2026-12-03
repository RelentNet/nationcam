package dewarp

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// update rewrites the files under testdata from the current code:
//
//	go test ./internal/dewarp -update
//
// vectors.json is also read by the vitest suite of the TypeScript mirror
// (web-next/src/lib/dewarp), so regenerating it is a deliberate act: the
// frontend tests fail until that mirror follows.
var update = flag.Bool("update", false, "rewrite testdata (goldens and vectors.json)")

func mustParse(t testing.TB, raw string) *Projection {
	t.Helper()
	p, err := Parse([]byte(raw))
	if err != nil || p == nil {
		t.Fatalf("Parse(%s) = %v, %v", raw, p, err)
	}
	return p
}

// geomParams is mustParams with colour matching off, for tests that check
// where pixels land using frames whose panels are deliberately different
// colours.
func geomParams(t testing.TB, raw string) Params {
	t.Helper()
	p := mustParams(t, raw)
	p.MatchColor = false
	return p
}

func mustParams(t testing.TB, raw string) Params {
	t.Helper()
	q, err := mustParse(t, raw).Params()
	if err != nil {
		t.Fatal(err)
	}
	return q
}

const defaultProjection = `{"profile":"axis-p3807-pve"}`

// ── Parse ─────────────────────────────────────────────────────────

func TestParseEmptyIsNoProjection(t *testing.T) {
	for _, raw := range []string{"", "   ", "null", " null\n"} {
		p, err := Parse([]byte(raw))
		if p != nil || err != nil {
			t.Errorf("Parse(%q) = %v, %v; want nil, nil", raw, p, err)
		}
	}
	if p, err := Parse(nil); p != nil || err != nil {
		t.Errorf("Parse(nil) = %v, %v; want nil, nil", p, err)
	}
}

func TestParseRejects(t *testing.T) {
	for name, tc := range map[string]struct {
		raw, want string
	}{
		"unknown profile":  {`{"profile":"axis-q9999"}`, "unknown projection profile"},
		"missing profile":  {`{}`, "unknown projection profile"},
		"unknown field":    {`{"profile":"axis-p3807-pve","tlit":3}`, "unknown field"},
		"tilt too large":   {`{"profile":"axis-p3807-pve","tilt":81}`, "tilt must be between -80 and 80"},
		"roll too small":   {`{"profile":"axis-p3807-pve","roll":-31}`, "roll must be between -30 and 30"},
		"hfov too small":   {`{"profile":"axis-p3807-pve","hfov":10}`, "hfov must be between 30 and 200"},
		"vfov too large":   {`{"profile":"axis-p3807-pve","vfov":121}`, "vfov must be between 20 and 120"},
		"vshift":           {`{"profile":"axis-p3807-pve","vshift":46}`, "vshift must be between -45 and 45"},
		"focal":            {`{"profile":"axis-p3807-pve","focal":0}`, "focal must be between 0.3 and 3"},
		"k1":               {`{"profile":"axis-p3807-pve","k1":2}`, "k1 must be between -1 and 1"},
		"k2":               {`{"profile":"axis-p3807-pve","k2":-2}`, "k2 must be between -1 and 1"},
		"spacing":          {`{"profile":"axis-p3807-pve","spacing":10}`, "spacing must be between 20 and 90"},
		"sensor_pitch":     {`{"profile":"axis-p3807-pve","sensor_pitch":61}`, "sensor_pitch must be between -60 and 60"},
		"center_y":         {`{"profile":"axis-p3807-pve","center_y":0.9}`, "center_y must be between 0.2 and 0.8"},
		"blend":            {`{"profile":"axis-p3807-pve","blend":16}`, "blend must be between 0 and 15"},
		"wrong value type": {`{"profile":"axis-p3807-pve","tilt":"12"}`, "projection:"},
		"not an object":    {`"axis-p3807-pve"`, "projection:"},
		"array":            {`[1]`, "projection:"},
		"trailing data":    {`{"profile":"axis-p3807-pve"} {}`, "trailing data"},
		"broken JSON":      {`{"profile":`, "projection:"},
	} {
		p, err := Parse([]byte(tc.raw))
		if err == nil || p != nil {
			t.Errorf("%s: Parse(%s) = %v, %v; want an error", name, tc.raw, p, err)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %q does not mention %q", name, err, tc.want)
		}
	}
	if _, err := Parse([]byte(`{"profile":"nope"}`)); !errors.Is(err, ErrUnknownProfile) {
		t.Errorf("unknown profile error = %v, want ErrUnknownProfile", err)
	}
}

func TestParseAcceptsRangeEdges(t *testing.T) {
	for _, raw := range []string{
		`{"profile":"axis-p3807-pve","tilt":80,"roll":-30,"hfov":200,"vfov":20,"vshift":-45}`,
		`{"profile":"axis-p3807-pve","focal":3,"k1":-1,"k2":1,"spacing":90,"sensor_pitch":60,"center_y":0.2,"blend":0}`,
		`{"profile":"axis-p3807-pve","tilt":null}`,
	} {
		if p, err := Parse([]byte(raw)); err != nil || p == nil {
			t.Errorf("Parse(%s) = %v, %v", raw, p, err)
		}
	}
}

func TestCanonicalRoundTrip(t *testing.T) {
	p := mustParse(t, ` { "vshift": 22, "tilt": -45 ,"profile":"axis-p3807-pve", "roll": null } `)
	const want = `{"profile":"axis-p3807-pve","tilt":-45,"vshift":22}`
	got := string(p.Canonical())
	if got != want {
		t.Fatalf("Canonical = %s, want %s", got, want)
	}
	again := mustParse(t, got)
	if string(again.Canonical()) != want {
		t.Errorf("Canonical is not stable: %s", again.Canonical())
	}
	a, _ := p.Params()
	b, _ := again.Params()
	if a != b {
		t.Errorf("Params changed across the round trip: %+v vs %+v", a, b)
	}
	if got := string(mustParse(t, defaultProjection).Canonical()); got != defaultProjection {
		t.Errorf("Canonical of the bare profile = %s", got)
	}
}

func TestResolveIsInDegrees(t *testing.T) {
	r, err := mustParse(t, `{"profile":"axis-p3807-pve","tilt":-45,"roll":3,"blend":4}`).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	want := Resolved{
		Profile: ProfileAxisP3807, Sensors: 4, PanelAspect: 16.0 / 9.0,
		Spacing: 45, Focal: 1.08, K1: 0.079, K2: -0.086, SensorPitch: 2.2,
		CenterY: 0.5, Blend: 4, Tilt: -45, Roll: 3, HFov: 180, VFov: 90,
		VShift: 2.2,
	}
	want.SensorPitch, want.VShift = 0.48, 0.48
	want.SensorCal = r.SensorCal // checked on its own in TestSensorCal
	want.MatchColor = true
	if !reflect.DeepEqual(r, want) {
		t.Errorf("Resolve = %+v\nwant      %+v", r, want)
	}
	// Every known profile resolves with no overrides.
	for _, name := range Profiles() {
		if _, err := (&Projection{Profile: name}).Params(); err != nil {
			t.Errorf("profile %s: %v", name, err)
		}
	}
}

// ── Map ───────────────────────────────────────────────────────────

// ideal returns raw with every sensor exactly as the profile's shared
// geometry says, for the tests that check that geometry. (The real profile
// carries a per-sensor calibration, so its sensors are not quite alike.)
func ideal(raw string) string {
	return strings.TrimSuffix(raw, "}") + `,"sensor_cal":[{},{},{},{}]}`
}

// ── per-sensor calibration ────────────────────────────────────────

func TestSensorCal(t *testing.T) {
	// The profile's own calibration resolves to one entry per sensor.
	r, err := mustParse(t, defaultProjection).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.SensorCal) != r.Sensors {
		t.Fatalf("resolved sensor_cal has %d entries, want %d", len(r.SensorCal), r.Sensors)
	}
	if r.SensorCal[0] == (SensorCal{}) {
		t.Error("the P3807 profile should carry its fitted per-sensor calibration")
	}

	// A camera's own calibration replaces the profile's entirely, in degrees.
	own := `{"profile":"axis-p3807-pve","sensor_cal":[{"yaw":1},{"pitch":-2},{"roll":0.5,"cx":0.01,"cy":-0.02},{"scale":0.03}]}`
	p := mustParams(t, own)
	want := [MaxSensors]SensorCal{
		{Yaw: deg(1)}, {Pitch: deg(-2)}, {Roll: deg(0.5), CX: 0.01, CY: -0.02}, {Scale: 0.03},
	}
	if p.Cal != want {
		t.Errorf("Cal = %+v\nwant  %+v", p.Cal, want)
	}
	if got := string(mustParse(t, own).Canonical()); got != own {
		t.Errorf("Canonical = %s\nwant        %s", got, own)
	}

	for name, raw := range map[string]string{
		"too few":       `{"profile":"axis-p3807-pve","sensor_cal":[{},{},{}]}`,
		"too many":      `{"profile":"axis-p3807-pve","sensor_cal":[{},{},{},{},{}]}`,
		"empty":         `{"profile":"axis-p3807-pve","sensor_cal":[]}`,
		"yaw range":     `{"profile":"axis-p3807-pve","sensor_cal":[{"yaw":11},{},{},{}]}`,
		"pitch range":   `{"profile":"axis-p3807-pve","sensor_cal":[{},{"pitch":-10.5},{},{}]}`,
		"roll range":    `{"profile":"axis-p3807-pve","sensor_cal":[{},{},{"roll":12},{}]}`,
		"centre range":  `{"profile":"axis-p3807-pve","sensor_cal":[{},{},{},{"cx":0.3}]}`,
		"scale range":   `{"profile":"axis-p3807-pve","sensor_cal":[{"scale":-0.5},{},{},{}]}`,
		"unknown field": `{"profile":"axis-p3807-pve","sensor_cal":[{"tilt":1},{},{},{}]}`,
	} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("%s: accepted %s", name, raw)
		}
	}
}

// Each calibration knob moves its own sensor's picture the way its comment
// says, and leaves the other sensors alone.
func TestSensorCalMovesOnlyItsSensor(t *testing.T) {
	base := mustParams(t, ideal(defaultProjection))
	n := float64(base.Sensors)
	centre := func(p Params, i int) Sample {
		yaw := (float64(i) - (n-1)/2) * p.Spacing
		return p.Map(0.5+yaw/p.HFov, 0.5-(p.SensorPitch-p.VShift)/p.VFov)
	}
	off := func(p Params, i int) Sample { // a point up and to the right of centre
		yaw := (float64(i)-(n-1)/2)*p.Spacing + deg(8)
		return p.Map(0.5+yaw/p.HFov, 0.5-(p.SensorPitch-p.VShift+deg(8))/p.VFov)
	}
	for i := 0; i < base.Sensors; i++ {
		b := centre(base, i)

		p := base
		p.Cal[i].Yaw = deg(2) // sensor turned right: the same ray lands further left
		if s := centre(p, i); !(s.AX < b.AX) || !near(s.AY, b.AY, 1e-4) {
			t.Errorf("sensor %d yaw: %+v vs %+v", i, s, b)
		}
		p = base
		p.Cal[i].Pitch = deg(2) // sensor tipped up: the same ray lands lower
		if s := centre(p, i); !(s.AY > b.AY) || !near(s.AX, b.AX, 1e-9) {
			t.Errorf("sensor %d pitch: %+v vs %+v", i, s, b)
		}
		p = base
		p.Cal[i].CX, p.Cal[i].CY = 0.02, 0.03
		if s := centre(p, i); !near(s.AX, b.AX+0.02/n, 1e-9) || !near(s.AY, b.AY+0.03/p.PanelAspect, 1e-9) {
			t.Errorf("sensor %d centre shift: %+v vs %+v", i, s, b)
		}
		p = base
		p.Cal[i].Roll = deg(3) // the optical axis itself does not move
		if s := centre(p, i); !near(s.AX, b.AX, 1e-9) || !near(s.AY, b.AY, 1e-9) {
			t.Errorf("sensor %d roll moved the axis: %+v vs %+v", i, s, b)
		}
		o := off(base, i)
		if s := off(p, i); near(s.AX, o.AX, 1e-6) && near(s.AY, o.AY, 1e-6) {
			t.Errorf("sensor %d roll did nothing off axis", i)
		}
		p = base
		p.Cal[i].Scale = 0.05 // longer lens: off-axis points land further out
		if s := off(p, i); !(s.AX > o.AX) || !(s.AY < o.AY) {
			t.Errorf("sensor %d scale: %+v vs %+v", i, s, o)
		}

		// Every knob at once leaves the other sensors' centres untouched.
		p = base
		p.Cal[i] = SensorCal{Yaw: deg(1), Pitch: deg(1), Roll: deg(1), CX: 0.01, CY: 0.01, Scale: 0.02}
		for j := 0; j < base.Sensors; j++ {
			if j != i && centre(p, j) != centre(base, j) {
				t.Errorf("sensor %d calibration moved sensor %d", i, j)
			}
		}
	}
}

// The default window is filled edge to edge: no point without a picture.
func TestDefaultProfileHasNoEmptyEdge(t *testing.T) {
	p := mustParams(t, defaultProjection)
	for iu := 0; iu <= 400; iu++ {
		for iv := 0; iv <= 200; iv++ {
			u, v := float64(iu)/400, float64(iv)/200
			if s := p.Map(u, v); !s.AOK && !s.BOK {
				t.Fatalf("(%v, %v) is not covered by any sensor", u, v)
			}
		}
	}
}

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// The ray down each sensor's optical axis lands on that panel's optical
// centre: the middle of its quarter of the frame, CenterY down.
func TestMapSensorCentres(t *testing.T) {
	for _, raw := range []string{
		defaultProjection,
		`{"profile":"axis-p3807-pve","sensor_pitch":0}`,
		`{"profile":"axis-p3807-pve","center_y":0.42,"spacing":40,"hfov":150,"vfov":60}`,
	} {
		raw = ideal(raw)
		p := mustParams(t, raw)
		n := float64(p.Sensors)
		for i := 0; i < p.Sensors; i++ {
			yaw := (float64(i) - (n-1)/2) * p.Spacing
			u := 0.5 + yaw/p.HFov
			// The sensor's own pitch lifts its axis off the horizon.
			v := 0.5 - (p.SensorPitch-p.VShift)/p.VFov
			s := p.Map(u, v)
			if !s.AOK {
				t.Fatalf("%s sensor %d: centre is not visible: %+v", raw, i, s)
			}
			if !near(s.AX, (float64(i)+0.5)/n, 1e-12) || !near(s.AY, p.CenterY, 1e-12) {
				t.Errorf("%s sensor %d: centre maps to (%v, %v), want (%v, %v)",
					raw, i, s.AX, s.AY, (float64(i)+0.5)/n, p.CenterY)
			}
			if s.BOK || s.WB != 0 {
				t.Errorf("%s sensor %d: centre is blended: %+v", raw, i, s)
			}
		}
	}
}

// On a seam both neighbours contribute half; outside the blend band only one
// sensor is read.
func TestMapSeamBlend(t *testing.T) {
	p := mustParams(t, ideal(defaultProjection))
	n := float64(p.Sensors)
	panel := func(x float64) int { return int(math.Floor(x * n)) }
	for k := 1; k < p.Sensors; k++ {
		u := float64(k) / n // tilt 0, hfov = sensors * spacing: seams at 1/4, 1/2, 3/4
		for _, v := range []float64{0.2, 0.5, 0.8} {
			s := p.Map(u, v)
			if !s.AOK || !s.BOK {
				t.Fatalf("seam %d v=%v: both sensors should see it: %+v", k, v, s)
			}
			if !near(s.WB, 0.5, 1e-9) {
				t.Errorf("seam %d v=%v: WB = %v, want 0.5", k, v, s.WB)
			}
			a, b := panel(s.AX), panel(s.BX)
			if !(a == k-1 && b == k) && !(a == k && b == k-1) {
				t.Errorf("seam %d v=%v: sensors %d and %d, want %d and %d", k, v, a, b, k-1, k)
			}
			// Both sensors agree on the height of a ray on the seam.
			if !near(s.AY, s.BY, 1e-9) {
				t.Errorf("seam %d v=%v: AY %v != BY %v", k, v, s.AY, s.BY)
			}
		}

		// The mix falls off monotonically on both sides and is gone at the
		// edge of the band (blend/2 either side of the seam).
		band := p.Blend / 2 / p.HFov
		prev := 0.5
		for step := 1; step <= 10; step++ {
			d := band * float64(step) / 10
			l, r := p.Map(u-d, 0.5), p.Map(u+d, 0.5)
			if !near(l.WB, r.WB, 1e-9) {
				t.Errorf("seam %d: blend is not symmetric at ±%v: %v vs %v", k, d, l.WB, r.WB)
			}
			if l.WB > prev+1e-12 {
				t.Errorf("seam %d: WB rises away from the seam: %v after %v", k, l.WB, prev)
			}
			prev = l.WB
			if panel(l.AX) != k-1 || panel(r.AX) != k {
				t.Errorf("seam %d: primary sensors %d | %d, want %d | %d", k, panel(l.AX), panel(r.AX), k-1, k)
			}
		}
		for _, side := range []float64{-1, 1} {
			s := p.Map(u+side*band*1.01, 0.5)
			if s.WB != 0 || s.BOK {
				t.Errorf("seam %d: still blended outside the band: %+v", k, s)
			}
		}
	}

	// blend 0 never reads a second sensor, even on the seam.
	hard := mustParams(t, `{"profile":"axis-p3807-pve","blend":0}`)
	if s := hard.Map(0.25, 0.5); s.BOK || s.WB != 0 || !s.AOK {
		t.Errorf("blend 0 on a seam: %+v", s)
	}
}

// With no roll the mapping is mirror-symmetric about the centre line.
func TestMapMirrorSymmetry(t *testing.T) {
	for _, raw := range []string{
		defaultProjection,
		`{"profile":"axis-p3807-pve","tilt":-45}`,
		`{"profile":"axis-p3807-pve","tilt":42,"vshift":22,"vfov":80}`,
		`{"profile":"axis-p3807-pve","focal":1.2,"k1":0.05,"k2":-0.02,"spacing":44,"blend":6}`,
	} {
		raw = ideal(raw)
		p := mustParams(t, raw)
		for iu := 0; iu < 23; iu++ {
			for iv := 0; iv < 11; iv++ {
				u := 0.013 + 0.0207*float64(iu) // 0.013 .. 0.468, never on a seam
				v := 0.03 + 0.094*float64(iv)
				l, r := p.Map(u, v), p.Map(1-u, v)
				if l.AOK != r.AOK || l.BOK != r.BOK || !near(l.WB, r.WB, 1e-9) {
					t.Fatalf("%s (%v, %v): %+v vs mirrored %+v", raw, u, v, l, r)
				}
				if l.AOK && (!near(l.AX, 1-r.AX, 1e-9) || !near(l.AY, r.AY, 1e-9)) {
					t.Errorf("%s (%v, %v): A (%v, %v) vs mirrored (%v, %v)", raw, u, v, l.AX, l.AY, r.AX, r.AY)
				}
				if l.BOK && (!near(l.BX, 1-r.BX, 1e-9) || !near(l.BY, r.BY, 1e-9)) {
					t.Errorf("%s (%v, %v): B (%v, %v) vs mirrored (%v, %v)", raw, u, v, l.BX, l.BY, r.BX, r.BY)
				}
			}
		}
	}
}

// Tilt is undone about the horizontal axis: looking along the tilted head's
// own forward axis lands on the same source point as the untilted centre.
func TestMapTiltMovesTheHorizon(t *testing.T) {
	flat := mustParams(t, `{"profile":"axis-p3807-pve","sensor_pitch":0,"spacing":45,"vfov":100}`)
	tilted := mustParams(t, `{"profile":"axis-p3807-pve","sensor_pitch":0,"spacing":45,"vfov":100,"tilt":20}`)
	// u = 0.5 is the seam between sensors 1 and 2; both rays lie in the
	// vertical plane through it, so compare heights on sensor 2 (A or B).
	height := func(s Sample) float64 {
		if math.Floor(s.AX*4) == 2 {
			return s.AY
		}
		return s.BY
	}
	want := height(flat.Map(0.5, 0.5))
	// The head's forward axis sits 20° above the world horizon.
	v := 0.5 - deg(20)/flat.VFov
	if got := height(tilted.Map(0.5, v)); !near(got, want, 1e-9) {
		t.Errorf("tilted forward axis reads height %v, want %v", got, want)
	}
	if got := height(tilted.Map(0.5, 0.5)); near(got, want, 1e-3) {
		t.Errorf("tilt did not move the picture: %v", got)
	}
}

func TestMapOutsideEverySensor(t *testing.T) {
	p := mustParams(t, `{"profile":"axis-p3807-pve","hfov":200}`)
	for _, u := range []float64{0.001, 0.999} {
		if s := p.Map(u, 0.5); s.AOK || s.BOK || s.WB != 0 || s.AX != 0 || s.AY != 0 {
			t.Errorf("u=%v (100° off centre) should be unseen: %+v", u, s)
		}
	}
}

// ── Remap ─────────────────────────────────────────────────────────

var panelColours = [4]color.RGBA{
	{200, 60, 50, 255},  // red
	{60, 170, 70, 255},  // green
	{50, 90, 210, 255},  // blue
	{220, 190, 60, 255}, // yellow
}

// syntheticFrame is a deterministic stand-in for the camera's frame: four
// portrait panels side by side, each its own colour, with a checkerboard, a
// pale band along the top and a dark stripe down the left edge of every
// panel, so a mirrored, flipped or reordered result is obvious in a golden.
func syntheticFrame(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	pw := w / 4
	cell := pw / 9
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			panel := x / pw
			if panel > 3 {
				panel = 3
			}
			c := panelColours[panel]
			px := x - panel*pw
			switch {
			case px < cell/2: // left stripe
				c = color.RGBA{c.R / 4, c.G / 4, c.B / 4, 255}
			case y < cell: // top band
				c = color.RGBA{c.R/2 + 127, c.G/2 + 127, c.B/2 + 127, 255}
			case (px/cell+y/cell)%2 == 1:
				c = color.RGBA{uint8(int(c.R) * 3 / 5), uint8(int(c.G) * 3 / 5), uint8(int(c.B) * 3 / 5), 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func flatPanels(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, c := range panelColours {
		draw.Draw(img, image.Rect(i*w/4, 0, (i+1)*w/4, h), image.NewUniform(c), image.Point{}, draw.Src)
	}
	return img
}

func TestOutputSize(t *testing.T) {
	p := geomParams(t, defaultProjection)
	w, h := p.OutputSize(1008)
	// 180° wide over 90° tall: half as high as it is wide.
	if w != 1008 || h != 504 {
		t.Errorf("OutputSize(1008) = %dx%d, want 1008x504", w, h)
	}
	if w, h := p.OutputSize(10000); w != MaxOutputWidth || h%2 != 0 {
		t.Errorf("OutputSize(10000) = %dx%d, want width capped at %d and an even height", w, h, MaxOutputWidth)
	}
	for _, srcW := range []int{1, 2, 3, 639, 2016, 4320} {
		w, h := p.OutputSize(srcW)
		if w != srcW || h < 2 || h%2 != 0 {
			t.Errorf("OutputSize(%d) = %dx%d", srcW, w, h)
		}
	}
	// A narrow, tall window is taller than it is wide.
	tall := geomParams(t, `{"profile":"axis-p3807-pve","hfov":30,"vfov":120}`)
	if w, h := tall.OutputSize(400); w != 400 || h != 1600 {
		t.Errorf("OutputSize(400) tall = %dx%d, want 400x1600", w, h)
	}
}

func TestRemapPanelOrderAndSize(t *testing.T) {
	p := geomParams(t, defaultProjection)
	src := flatPanels(1008, 448)
	out := Remap(src, p)
	w, h := p.OutputSize(1008)
	if out.Bounds() != image.Rect(0, 0, w, h) {
		t.Fatalf("bounds = %v, want %dx%d", out.Bounds(), w, h)
	}
	// The middle of each quarter of the output shows that sensor's colour.
	for i, want := range panelColours {
		got := out.RGBAAt(w*(2*i+1)/8, h/2)
		if got != want {
			t.Errorf("sensor %d: output colour %v, want %v", i, got, want)
		}
	}
	// A pixel on the seam is the 50/50 mix of its two neighbours (the two
	// pixels astride it are each just short of half).
	left, right := panelColours[0], panelColours[1]
	got := out.RGBAAt(w/4, h/2)
	for c, pair := range [3][2]uint8{{left.R, right.R}, {left.G, right.G}, {left.B, right.B}} {
		mid := (int(pair[0]) + int(pair[1])) / 2
		v := int([3]uint8{got.R, got.G, got.B}[c])
		if v < mid-12 || v > mid+12 {
			t.Errorf("seam pixel channel %d = %d, want about %d", c, v, mid)
		}
	}
	// Every pixel is opaque.
	for i := 3; i < len(out.Pix); i += 4 {
		if out.Pix[i] != 255 {
			t.Fatalf("pixel %d is not opaque", i/4)
		}
	}
}

func TestRemapBlackWhereUnseen(t *testing.T) {
	p := geomParams(t, `{"profile":"axis-p3807-pve","hfov":200}`)
	out := Remap(flatPanels(400, 178), p)
	_, h := p.OutputSize(400)
	for _, x := range []int{0, 399} {
		if got := out.RGBAAt(x, h/2); got != (color.RGBA{0, 0, 0, 255}) {
			t.Errorf("x=%d: %v, want opaque black", x, got)
		}
	}
	if got := out.RGBAAt(200-25, h/2); got != panelColours[1] {
		t.Errorf("centre-left: %v, want %v", got, panelColours[1])
	}
}

// A uniform source stays uniform wherever any sensor sees: the blend weights
// sum to one.
func TestRemapUniformSource(t *testing.T) {
	grey := color.RGBA{97, 133, 181, 255}
	src := image.NewRGBA(image.Rect(0, 0, 504, 224))
	draw.Draw(src, src.Bounds(), image.NewUniform(grey), image.Point{}, draw.Src)
	out := Remap(src, geomParams(t, `{"profile":"axis-p3807-pve","tilt":20,"roll":4,"blend":10}`))
	var covered int
	for y := 0; y < out.Rect.Dy(); y++ {
		for x := 0; x < out.Rect.Dx(); x++ {
			switch got := out.RGBAAt(x, y); got {
			case grey:
				covered++
			case color.RGBA{0, 0, 0, 255}:
			default:
				t.Fatalf("(%d, %d) = %v: neither the source colour nor black", x, y, got)
			}
		}
	}
	if total := out.Rect.Dx() * out.Rect.Dy(); covered < total/2 {
		t.Errorf("only %d of %d pixels covered", covered, total)
	}
}

// Remap accepts any image type and any origin (a decoded JPEG is YCbCr).
func TestRemapSourceTypes(t *testing.T) {
	p := geomParams(t, `{"profile":"axis-p3807-pve","tilt":-10}`)
	rgba := syntheticFrame(504, 224)
	want := Remap(rgba, p)

	nrgba := image.NewNRGBA(rgba.Bounds())
	draw.Draw(nrgba, nrgba.Bounds(), rgba, image.Point{}, draw.Src)
	if got := Remap(nrgba, p); !bytes.Equal(got.Pix, want.Pix) {
		t.Error("NRGBA source gives a different picture")
	}

	shifted := image.NewRGBA(image.Rect(40, 30, 40+504, 30+224))
	draw.Draw(shifted, shifted.Bounds(), rgba, image.Point{}, draw.Src)
	got := Remap(shifted, p)
	if got.Bounds() != want.Bounds() || !bytes.Equal(got.Pix, want.Pix) {
		t.Error("a source with a non-zero origin gives a different picture")
	}
}

// ── Golden images ─────────────────────────────────────────────────

func TestRemapGolden(t *testing.T) {
	src := syntheticFrame(1008, 448)
	for name, raw := range map[string]string{
		"default":   defaultProjection,
		"tilt-down": `{"profile":"axis-p3807-pve","tilt":-30}`,
		"tilt-roll": `{"profile":"axis-p3807-pve","tilt":42,"vshift":22,"roll":5}`,
	} {
		t.Run(name, func(t *testing.T) {
			got := Remap(src, geomParams(t, raw))
			path := filepath.Join("testdata", "golden-"+name+".png")
			if *update {
				var buf bytes.Buffer
				if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, got); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatalf("%v (run go test ./internal/dewarp -update)", err)
			}
			defer f.Close()
			decoded, err := png.Decode(f)
			if err != nil {
				t.Fatal(err)
			}
			if decoded.Bounds() != got.Bounds() {
				t.Fatalf("size %v, golden is %v", got.Bounds(), decoded.Bounds())
			}
			want := image.NewRGBA(decoded.Bounds())
			draw.Draw(want, want.Bounds(), decoded, decoded.Bounds().Min, draw.Src)
			// Two levels of slack: floating point differs by a few ulps
			// between CPUs (fused multiply-add), which can move a rounding.
			const tolerance = 2
			worst, bad := 0, 0
			for i := range got.Pix {
				d := int(got.Pix[i]) - int(want.Pix[i])
				if d < 0 {
					d = -d
				}
				if d > worst {
					worst = d
				}
				if d > tolerance {
					bad++
				}
			}
			if bad > 0 {
				t.Errorf("%d channel values differ from %s by more than %d (worst %d)", bad, path, tolerance, worst)
			}
		})
	}
}

// ── vectors.json: the contract with the TypeScript mirror ─────────

type vectorPoint struct {
	U   float64 `json:"u"`
	V   float64 `json:"v"`
	AX  float64 `json:"ax"`
	AY  float64 `json:"ay"`
	AOK bool    `json:"aok"`
	BX  float64 `json:"bx"`
	BY  float64 `json:"by"`
	BOK bool    `json:"bok"`
	WB  float64 `json:"wb"`
}

type vectorCase struct {
	Name       string          `json:"name"`
	Projection json.RawMessage `json:"projection"`
	Resolved   Resolved        `json:"resolved"`
	Aspect     float64         `json:"aspect"`
	Points     []vectorPoint   `json:"points"`
}

type vectorFile struct {
	Cases []vectorCase `json:"cases"`
}

// round9 rounds to nine decimals (and turns -0 into 0).
func round9(x float64) float64 { return math.Round(x*1e9)/1e9 + 0 }

var vectorProjections = []struct{ name, raw string }{
	{"defaults", `{"profile":"axis-p3807-pve"}`},
	{"tilt-up-shifted", `{"profile":"axis-p3807-pve","tilt":42,"vfov":80,"vshift":22}`},
	{"tilt-down-rolled", `{"profile":"axis-p3807-pve","tilt":-45,"roll":3}`},
	{"lens-overrides", `{"profile":"axis-p3807-pve","focal":1.2,"k1":0.05,"k2":-0.02,"spacing":44,"blend":6}`},
	{"window-and-mount", `{"profile":"axis-p3807-pve","roll":-4,"hfov":120,"vfov":60,"vshift":-8,"sensor_pitch":-5,"center_y":0.45,"blend":0}`},
	{"own-sensor-cal", `{"profile":"axis-p3807-pve","tilt":10,"sensor_cal":[{"yaw":1.2,"pitch":-0.8,"roll":0.6},{"cx":0.01,"cy":-0.015,"scale":0.02},{},{"yaw":-0.7,"roll":-1.1,"scale":-0.01}]}`},
	{"ideal-sensors", `{"profile":"axis-p3807-pve","sensor_cal":[{},{},{},{}]}`},
}

func buildVectors(t testing.TB) vectorFile {
	var file vectorFile
	for _, c := range vectorProjections {
		proj := mustParse(t, c.raw)
		params, err := proj.Params()
		if err != nil {
			t.Fatal(err)
		}
		resolved, err := proj.Resolve()
		if err != nil {
			t.Fatal(err)
		}

		// A 15x9 grid over the picture, then points on and around each seam
		// (where the two-sensor blend happens). u and v are rounded first so
		// the file holds exactly the inputs the outputs were computed from.
		var uv [][2]float64
		for iv := 0; iv < 9; iv++ {
			for iu := 0; iu < 15; iu++ {
				uv = append(uv, [2]float64{0.02 + 0.96*float64(iu)/14, 0.02 + 0.96*float64(iv)/8})
			}
		}
		n := float64(params.Sensors)
		for k := 1; k < params.Sensors; k++ {
			seam := 0.5 + (float64(k)-n/2)*params.Spacing/params.HFov
			if seam <= 0.01 || seam >= 0.99 {
				continue
			}
			for _, v := range []float64{0.3, 0.5, 0.7} {
				for _, du := range []float64{-0.012, -0.004, -0.0015, 0, 0.0015, 0.004, 0.012} {
					uv = append(uv, [2]float64{seam + du, v})
				}
			}
		}

		vc := vectorCase{
			Name:       c.name,
			Projection: proj.Canonical(),
			Resolved:   resolved,
			Aspect:     round9(params.Aspect()),
		}
		for _, p := range uv {
			u, v := round9(p[0]), round9(p[1])
			s := params.Map(u, v)
			pt := vectorPoint{U: u, V: v, AOK: s.AOK, BOK: s.BOK, WB: round9(s.WB)}
			if s.AOK {
				pt.AX, pt.AY = round9(s.AX), round9(s.AY)
			}
			if s.BOK {
				pt.BX, pt.BY = round9(s.BX), round9(s.BY)
			}
			vc.Points = append(vc.Points, pt)
		}
		file.Cases = append(file.Cases, vc)
	}
	return file
}

// encodeVectors writes one point per line, so a change to the maths reads as
// a line diff.
func encodeVectors(file vectorFile) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("{\"cases\":[\n")
	for i, c := range file.Cases {
		name, _ := json.Marshal(c.Name)
		resolved, err := json.Marshal(c.Resolved)
		if err != nil {
			return nil, err
		}
		aspect, _ := json.Marshal(c.Aspect)
		fmt.Fprintf(&b, "{\"name\":%s,\n \"projection\":%s,\n \"resolved\":%s,\n \"aspect\":%s,\n \"points\":[\n", name, c.Projection, resolved, aspect)
		for j, p := range c.Points {
			line, err := json.Marshal(p)
			if err != nil {
				return nil, err
			}
			b.WriteString("  ")
			b.Write(line)
			if j < len(c.Points)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(" ]}")
		if i < len(file.Cases)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("]}\n")
	return b.Bytes(), nil
}

func TestVectors(t *testing.T) {
	path := filepath.Join("testdata", "vectors.json")
	got := buildVectors(t)
	if *update {
		b, err := encodeVectors(got)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/dewarp -update)", err)
	}
	var want vectorFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&want); err != nil {
		t.Fatal(err)
	}
	if len(want.Cases) != len(got.Cases) || len(want.Cases) < 4 {
		t.Fatalf("%d cases in %s, code produces %d", len(want.Cases), path, len(got.Cases))
	}
	// The file is rounded to 1e-9; allow one unit of that rounding plus the
	// few ulps by which CPUs differ.
	const tol = 2e-9
	for i, w := range want.Cases {
		g := got.Cases[i]
		if w.Name != g.Name || string(w.Projection) != string(g.Projection) || !reflect.DeepEqual(w.Resolved, g.Resolved) || !near(w.Aspect, g.Aspect, tol) {
			t.Errorf("case %d header: file %s %s %+v %v, code %s %s %+v %v",
				i, w.Name, w.Projection, w.Resolved, w.Aspect, g.Name, g.Projection, g.Resolved, g.Aspect)
			continue
		}
		// The stored projection must itself be valid and resolve to what the
		// file says: that is how the TypeScript side gets its parameters.
		stored, err := Parse(w.Projection)
		if err != nil || stored == nil {
			t.Errorf("case %s: stored projection does not parse: %v", w.Name, err)
			continue
		}
		if len(w.Points) != len(g.Points) || len(w.Points) < 135 {
			t.Errorf("case %s: %d points in file, code produces %d", w.Name, len(w.Points), len(g.Points))
			continue
		}
		var blended, unseen int
		for j, wp := range w.Points {
			gp := g.Points[j]
			if wp.U != gp.U || wp.V != gp.V || wp.AOK != gp.AOK || wp.BOK != gp.BOK ||
				!near(wp.AX, gp.AX, tol) || !near(wp.AY, gp.AY, tol) ||
				!near(wp.BX, gp.BX, tol) || !near(wp.BY, gp.BY, tol) || !near(wp.WB, gp.WB, tol) {
				t.Errorf("case %s point %d: file %+v, code %+v", w.Name, j, wp, gp)
			}
			if !wp.AOK && (wp.AX != 0 || wp.AY != 0) || !wp.BOK && (wp.BX != 0 || wp.BY != 0) {
				t.Errorf("case %s point %d: coordinates of an unusable sample must be 0: %+v", w.Name, j, wp)
			}
			if wp.BOK && wp.WB > 0 {
				blended++
			}
			if !wp.AOK && !wp.BOK {
				unseen++
			}
		}
		t.Logf("case %s: %d points, %d blended, %d unseen", w.Name, len(w.Points), blended, unseen)
	}
}

// ── Benchmark ─────────────────────────────────────────────────────

// BenchmarkRemap is the cost of dewarping one still (decode, watermark and
// encode are extra): 2016x896 is the camera's substream, 4320x1920 its full
// client-dewarp frame.
func BenchmarkRemap(b *testing.B) {
	p := geomParams(b, `{"profile":"axis-p3807-pve","tilt":-20}`)
	for _, size := range [][2]int{{2016, 896}, {4320, 1920}} {
		src := syntheticFrame(size[0], size[1])
		b.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				Remap(src, p)
			}
		})
	}
}

// ── colour matching ───────────────────────────────────────────────

// exposedFrame is a mid-grey frame whose panels are each multiplied
// by their own gain per channel, as four sensors with their own exposure and
// white balance would deliver it.
func exposedFrame(w, h int, gains [4][3]float64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	pw := w / 4
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			panel := min(x/pw, 3)
			base := 128.0
			k := gains[panel]
			img.SetRGBA(x, y, color.RGBA{uint8(base * k[0]), uint8(base * k[1]), uint8(base * k[2]), 255})
		}
	}
	return img
}

func TestMatchColorDefaultsAndOverride(t *testing.T) {
	if !mustParams(t, defaultProjection).MatchColor {
		t.Error("the P3807 profile should match colours by default")
	}
	off := `{"profile":"axis-p3807-pve","match_color":false}`
	if mustParams(t, off).MatchColor {
		t.Error("match_color:false was ignored")
	}
	if got := string(mustParse(t, off).Canonical()); got != off {
		t.Errorf("Canonical = %s, want %s", got, off)
	}
	if _, err := Parse([]byte(`{"profile":"axis-p3807-pve","match_color":1}`)); err == nil {
		t.Error("match_color must be a boolean")
	}
}

// Every seam pair is one direction seen by the sensor on each side of it.
func TestSeamPairs(t *testing.T) {
	p := mustParams(t, defaultProjection)
	pairs := p.SeamPairs()
	n := float64(p.Sensors)
	count := map[int]int{}
	for _, q := range pairs {
		count[q.Seam]++
		if l, r := int(q.LX*n), int(q.RX*n); l != q.Seam-1 || r != q.Seam {
			t.Fatalf("seam %d pair lands in panels %d and %d: %+v", q.Seam, l, r, q)
		}
	}
	for s := 1; s < p.Sensors; s++ {
		if count[s] < seamRows*seamCols/2 {
			t.Errorf("seam %d has only %d pairs", s, count[s])
		}
	}
	// The mount does not move the overlap in the source frame.
	tilted := mustParams(t, `{"profile":"axis-p3807-pve","tilt":-40,"roll":5,"vshift":10}`)
	if !reflect.DeepEqual(tilted.SeamPairs(), pairs) {
		t.Error("tilt/roll/vshift changed the seam pairs")
	}
}

// Sensors that differ in exposure and tint come out as one picture.
func TestRemapMatchesColour(t *testing.T) {
	src := exposedFrame(1440, 640, [4][3]float64{
		{0.85, 0.85, 0.85}, {1.0, 1.0, 1.0}, {1.15, 1.12, 1.18}, {0.95, 0.97, 0.93},
	})
	on := mustParams(t, defaultProjection)
	off := geomParams(t, defaultProjection)
	// step is the largest jump in any channel between pixels either side of
	// a seam, on the middle rows.
	step := func(img *image.RGBA) float64 {
		w, h := img.Rect.Dx(), img.Rect.Dy()
		worst := 0.0
		for s := 1; s < 4; s++ {
			x := s * w / 4
			for y := h / 4; y < 3*h/4; y += 7 {
				a, b := img.RGBAAt(x-12, y), img.RGBAAt(x+12, y)
				for _, d := range []float64{float64(a.R) - float64(b.R), float64(a.G) - float64(b.G), float64(a.B) - float64(b.B)} {
					worst = math.Max(worst, math.Abs(d))
				}
			}
		}
		return worst
	}
	before, after := step(Remap(src, off)), step(Remap(src, on))
	if before < 12 {
		t.Fatalf("test frame has no visible seams (step %.1f)", before)
	}
	if after > 4 {
		t.Errorf("seam step with colour matching = %.1f (was %.1f), want <= 4", after, before)
	}

	// A frame whose sensors already agree is left exactly alone.
	even := exposedFrame(1440, 640, [4][3]float64{{1, 1, 1}, {1, 1, 1}, {1, 1, 1}, {1, 1, 1}})
	if !bytes.Equal(Remap(even, on).Pix, Remap(even, off).Pix) {
		t.Error("colour matching changed a frame that needed none")
	}
}

func TestGainMapIsBounded(t *testing.T) {
	// Wildly different sensors: nothing usable, nothing extreme.
	src := exposedFrame(1440, 640, [4][3]float64{{0.3, 0.3, 0.3}, {2, 2, 2}, {0.3, 0.3, 0.3}, {2, 2, 2}})
	g := SeamGainMap(src, mustParams(t, defaultProjection))
	for b := range g {
		for i := range g[b] {
			for c := 0; c < 3; c++ {
				if v := g[b][i][c]; v < gainMin || v > gainMax || math.IsNaN(v) {
					t.Fatalf("gain[%d][%d][%d] = %v", b, i, c, v)
				}
			}
		}
	}
	// The outer edges of the end sensors have no neighbour and stay at 1.
	if g[0][0] != [3]float64{1, 1, 1} || g[0][2*3+1] != [3]float64{1, 1, 1} {
		t.Errorf("outer edges moved: %v %v", g[0][0], g[0][7])
	}
	// At interpolates across a sensor and clamps outside it.
	var m GainMap = UnitGainMap()
	for b := range m {
		m[b][2] = [3]float64{1.2, 1.2, 1.2} // sensor 1, left seam
		m[b][3] = [3]float64{0.8, 0.8, 0.8} // sensor 1, right seam
	}
	for _, c := range []struct{ frac, want float64 }{{-1, 1.2}, {0, 1.2}, {0.5, 1.0}, {1, 0.8}, {2, 0.8}} {
		if got := m.At(1, c.frac, 0.4)[0]; !near(got, c.want, 1e-12) {
			t.Errorf("At(frac=%v) = %v, want %v", c.frac, got, c.want)
		}
	}
}

// ── colour.json: the colour-matching contract with the TypeScript mirror ──

type colourFile struct {
	Projection json.RawMessage `json:"projection"`
	// PanelGains multiply a formula picture per panel and channel; see
	// colourSample. The TypeScript test rebuilds the same picture.
	PanelGains [4][3]float64 `json:"panel_gains"`
	Pairs      int           `json:"pairs"`
	FirstPair  SeamPair      `json:"first_pair"`
	LastPair   SeamPair      `json:"last_pair"`
	// Gains is the map flattened: band, then 2*sensor+side, then channel.
	Gains []float64 `json:"gains"`
}

// colourSample is a picture defined by a formula, so both languages can
// sample it identically with no image file.
func colourSample(k [4][3]float64) func(x, y float64) (r, g, b float64) {
	return func(x, y float64) (float64, float64, float64) {
		panel := min(max(int(x*4), 0), 3)
		base := 100 + 60*y + 20*math.Sin(40*x)
		return base * k[panel][0], base * k[panel][1], base * k[panel][2]
	}
}

func buildColour(t testing.TB) colourFile {
	raw := `{"profile":"axis-p3807-pve","tilt":-20}`
	p := mustParams(t, raw)
	k := [4][3]float64{{0.8, 0.82, 0.78}, {1, 1, 1}, {1.2, 1.15, 1.22}, {0.9, 0.9, 0.9}}
	pairs := p.SeamPairs()
	g := GainMapFromPairs(pairs, p.Sensors, colourSample(k))
	f := colourFile{Projection: json.RawMessage(raw), PanelGains: k, Pairs: len(pairs)}
	rp := func(q SeamPair) SeamPair {
		return SeamPair{q.Seam, round9(q.LX), round9(q.LY), round9(q.RX), round9(q.RY)}
	}
	f.FirstPair, f.LastPair = rp(pairs[0]), rp(pairs[len(pairs)-1])
	for b := 0; b < GainBands; b++ {
		for i := 0; i < 2*p.Sensors; i++ {
			for c := 0; c < 3; c++ {
				f.Gains = append(f.Gains, round9(g[b][i][c]))
			}
		}
	}
	return f
}

func TestColourVectors(t *testing.T) {
	path := filepath.Join("testdata", "colour.json")
	got := buildColour(t)
	if *update {
		b, err := json.MarshalIndent(got, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/dewarp -update)", err)
	}
	var want colourFile
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if want.Pairs != got.Pairs || want.FirstPair != got.FirstPair || want.LastPair != got.LastPair || len(want.Gains) != len(got.Gains) {
		t.Fatalf("colour.json is stale: run go test ./internal/dewarp -update and update the TypeScript mirror")
	}
	moved := false
	for i := range want.Gains {
		if !near(want.Gains[i], got.Gains[i], 1e-9) {
			t.Fatalf("gain %d: file %v, code %v (colour.json is stale)", i, want.Gains[i], got.Gains[i])
		}
		moved = moved || math.Abs(got.Gains[i]-1) > 0.03
	}
	if !moved {
		t.Error("the colour vector exercises no correction")
	}
}
