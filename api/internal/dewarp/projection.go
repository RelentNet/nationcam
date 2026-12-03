// Package dewarp corrects the picture of cameras that send an un-dewarped
// multi-sensor frame (DAN-567). The AXIS P3807-PVE in its 25/30 fps "client
// dewarp" capture mode sends its four portrait sensor images side by side in
// one frame, each with its own lens distortion and overlapping its neighbour;
// the viewer is expected to undistort and stitch them. This package holds the
// per-camera projection setting (videos.projection), the mapping maths, and a
// pure-Go still remap for posters and archive frames.
//
// The same maths runs in the browser as a fragment shader
// (web-next/src/lib/dewarp). testdata/vectors.json pins both implementations
// to the same numbers: change the mapping here and that file, and the vitest
// suite fails until the TypeScript side follows.
package dewarp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// Projection is the JSON stored in videos.projection. Profile picks the camera
// model's fixed geometry; every other field is an optional per-installation
// override (nil = the profile's default). Angles are degrees.
type Projection struct {
	Profile string `json:"profile"`

	// Installation tuning.
	Tilt *float64 `json:"tilt,omitempty"` // camera aimed above (+) or below (-) the horizon; straightens it
	Roll *float64 `json:"roll,omitempty"` // head rolled clockwise (+)
	HFov *float64 `json:"hfov,omitempty"` // output horizontal field of view
	VFov *float64 `json:"vfov,omitempty"` // output vertical field of view
	// VShift moves the output window up (+) or down (-), in degrees of pitch
	// at the picture centre.
	VShift *float64 `json:"vshift,omitempty"`

	// Model calibration. Set these only to correct a profile for one unit.
	Focal       *float64 `json:"focal,omitempty"`        // focal length in panel widths
	K1          *float64 `json:"k1,omitempty"`           // radial terms: r = f(θ + k1 θ³ + k2 θ⁵)
	K2          *float64 `json:"k2,omitempty"`           //
	Spacing     *float64 `json:"spacing,omitempty"`      // yaw between neighbouring sensors
	SensorPitch *float64 `json:"sensor_pitch,omitempty"` // each sensor's pitch about its own axis
	CenterY     *float64 `json:"center_y,omitempty"`     // optical centre, fraction of panel height from the top
	Blend       *float64 `json:"blend,omitempty"`        // width of the cross-fade at each seam

	// SensorCal corrects each sensor on its own, left to right in the source
	// frame. Set, it must have one entry per sensor and replaces the
	// profile's per-sensor calibration for this unit.
	SensorCal []SensorCal `json:"sensor_cal,omitempty"`

	// MatchColor turns the automatic colour matching between sensors on or
	// off for this camera (nil = the profile's default). See colour.go.
	MatchColor *bool `json:"match_color,omitempty"`
}

// SensorCal is one sensor's departure from the profile's shared geometry.
// No two sensors in a multi-sensor head are mounted quite alike, and a model
// that treats them as identical leaves one side of the picture slightly off.
// The zero value means "exactly as the profile says". Angles are degrees in
// JSON and radians in Params.
type SensorCal struct {
	Yaw   float64 `json:"yaw,omitempty"`   // extra yaw of the sensor, + to the right
	Pitch float64 `json:"pitch,omitempty"` // extra pitch, + up (added to sensor_pitch)
	Roll  float64 `json:"roll,omitempty"`  // rotation about its optical axis, + clockwise
	CX    float64 `json:"cx,omitempty"`    // optical-centre shift, panel widths, + right
	CY    float64 `json:"cy,omitempty"`    // optical-centre shift, panel widths, + down
	// Scale is a focal-length offset: the sensor's focal length is the
	// profile's times (1 + Scale).
	Scale float64 `json:"scale,omitempty"`
}

// MaxSensors bounds the per-sensor calibration (and the shader's uniform
// arrays, which need a fixed size).
const MaxSensors = 8

// Params is a Projection resolved against its profile: everything the mapping
// needs, angles in radians. It is also what the browser receives (in degrees)
// through Resolved, so the shader never needs its own copy of the profiles.
type Params struct {
	Sensors     int     // panels side by side in the source frame
	PanelAspect float64 // panel height / panel width
	Spacing     float64
	Focal       float64
	K1, K2      float64
	SensorPitch float64
	CenterY     float64
	Blend       float64
	Tilt, Roll  float64
	HFov, VFov  float64
	VShift      float64
	// Cal is the per-sensor calibration; entries past Sensors are unused. A
	// fixed array keeps Params a plain value (copyable, comparable).
	Cal [MaxSensors]SensorCal
	// MatchColor evens out brightness and tint between the sensors, measured
	// from each frame where neighbours overlap.
	MatchColor bool
}

// profile is a camera model's defaults, in the units of Projection.
type profile struct {
	sensors     int
	panelAspect float64
	spacing     float64
	focal       float64
	k1, k2      float64
	sensorPitch float64
	centerY     float64
	blend       float64
	hfov, vfov  float64
	vshift      float64
	cal         []SensorCal // degrees; nil = all sensors alike
	matchColor  bool        // sensors expose and white-balance on their own
}

// ProfileAxisP3807 is the AXIS P3807-PVE in "8.3MP client dewarp" capture
// mode: four 1080x1920 portrait sensors, 3.2 mm lenses, fanned 45° apart to
// cover 180°. Axis publishes no lens model for it; the numbers below were
// fitted to frames from a real unit (see "Camera projection (dewarp)" in
// AGENTS.md for how to refit).
const ProfileAxisP3807 = "axis-p3807-pve"

var profiles = map[string]profile{
	ProfileAxisP3807: {
		sensors:     4,
		panelAspect: 16.0 / 9.0,
		spacing:     45,
		focal:       1.08,
		k1:          0.079,
		k2:          -0.086,
		sensorPitch: 0.48,
		centerY:     0.5,
		blend:       2,
		hfov:        180,
		// The tallest window every sensor fills at tilt 0: no empty corners.
		vfov:       90,
		vshift:     0.48,
		matchColor: true,
		// Fitted to the one unit we have (cmd/dewarp -fit -fit-sensors): its
		// two left sensors sit about half a degree off the nominal mount. A
		// camera whose own unit differs sets sensor_cal in its projection.
		cal: []SensorCal{
			{Yaw: -0.434, Pitch: -0.609, Roll: -0.568, Scale: -0.0028},
			{Yaw: 0.891, Pitch: 0.573, Roll: 0.143, Scale: -0.0003},
			{Yaw: 0.716, Roll: -0.098},
			{Yaw: -0.21},
		},
	},
}

// Profiles lists the known profile names (for the admin picker and errors).
func Profiles() []string {
	return []string{ProfileAxisP3807}
}

// ErrUnknownProfile is returned for a profile this build does not know.
var ErrUnknownProfile = errors.New("unknown projection profile")

// Parse decodes and validates a stored projection. Empty input and JSON null
// mean "no dewarp" and return (nil, nil). Unknown fields are rejected so a
// typo in a tuning key is an error rather than a silently ignored setting.
func Parse(raw []byte) (*Projection, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p Projection
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("projection: %w", err)
	}
	if dec.More() {
		return nil, errors.New("projection: trailing data")
	}
	if _, err := p.Params(); err != nil {
		return nil, err
	}
	return &p, nil
}

// Canonical re-encodes a validated projection for storage: known keys only,
// stable order, unset overrides omitted.
func (p *Projection) Canonical() []byte {
	b, _ := json.Marshal(p)
	return b
}

func deg(d float64) float64 { return d * math.Pi / 180 }

// Params resolves the projection against its profile and checks every value
// is in a range the mapping is defined for.
func (p *Projection) Params() (Params, error) {
	pr, ok := profiles[p.Profile]
	if !ok {
		return Params{}, fmt.Errorf("%w %q", ErrUnknownProfile, p.Profile)
	}
	var firstErr error
	pick := func(name string, v *float64, def, lo, hi float64) float64 {
		if v == nil {
			return def
		}
		if math.IsNaN(*v) || *v < lo || *v > hi {
			if firstErr == nil {
				firstErr = fmt.Errorf("projection: %s must be between %g and %g", name, lo, hi)
			}
			return def
		}
		return *v
	}
	out := Params{
		Sensors:     pr.sensors,
		PanelAspect: pr.panelAspect,
		Tilt:        deg(pick("tilt", p.Tilt, 0, -80, 80)),
		Roll:        deg(pick("roll", p.Roll, 0, -30, 30)),
		HFov:        deg(pick("hfov", p.HFov, pr.hfov, 30, 200)),
		VFov:        deg(pick("vfov", p.VFov, pr.vfov, 20, 120)),
		VShift:      deg(pick("vshift", p.VShift, pr.vshift, -45, 45)),
		Focal:       pick("focal", p.Focal, pr.focal, 0.3, 3),
		K1:          pick("k1", p.K1, pr.k1, -1, 1),
		K2:          pick("k2", p.K2, pr.k2, -1, 1),
		Spacing:     deg(pick("spacing", p.Spacing, pr.spacing, 20, 90)),
		SensorPitch: deg(pick("sensor_pitch", p.SensorPitch, pr.sensorPitch, -60, 60)),
		CenterY:     pick("center_y", p.CenterY, pr.centerY, 0.2, 0.8),
		Blend:       deg(pick("blend", p.Blend, pr.blend, 0, 15)),
	}
	out.MatchColor = pr.matchColor
	if p.MatchColor != nil {
		out.MatchColor = *p.MatchColor
	}
	cal := pr.cal
	if p.SensorCal != nil {
		if len(p.SensorCal) != pr.sensors {
			return Params{}, fmt.Errorf("projection: sensor_cal must have %d entries, one per sensor", pr.sensors)
		}
		cal = p.SensorCal
	}
	for i, c := range cal {
		check := func(name string, v, lim float64) {
			if firstErr == nil && (math.IsNaN(v) || v < -lim || v > lim) {
				firstErr = fmt.Errorf("projection: sensor_cal[%d].%s must be between %g and %g", i, name, -lim, lim)
			}
		}
		check("yaw", c.Yaw, 10)
		check("pitch", c.Pitch, 10)
		check("roll", c.Roll, 10)
		check("cx", c.CX, 0.2)
		check("cy", c.CY, 0.2)
		check("scale", c.Scale, 0.2)
		out.Cal[i] = SensorCal{
			Yaw: deg(c.Yaw), Pitch: deg(c.Pitch), Roll: deg(c.Roll),
			CX: c.CX, CY: c.CY, Scale: c.Scale,
		}
	}
	if firstErr != nil {
		return Params{}, firstErr
	}
	return out, nil
}

// Aspect is the natural width/height of the dewarped picture: yaw span over
// pitch span, since both axes are linear in angle.
func (p Params) Aspect() float64 {
	return p.HFov / p.VFov
}

// Resolved is the wire form of Params handed to the browser, in the units of
// Projection (degrees), so the client needs no profile table of its own.
type Resolved struct {
	Profile     string  `json:"profile"`
	Sensors     int     `json:"sensors"`
	PanelAspect float64 `json:"panel_aspect"`
	Spacing     float64 `json:"spacing"`
	Focal       float64 `json:"focal"`
	K1          float64 `json:"k1"`
	K2          float64 `json:"k2"`
	SensorPitch float64 `json:"sensor_pitch"`
	CenterY     float64 `json:"center_y"`
	Blend       float64 `json:"blend"`
	Tilt        float64 `json:"tilt"`
	Roll        float64 `json:"roll"`
	HFov        float64 `json:"hfov"`
	VFov        float64 `json:"vfov"`
	VShift      float64 `json:"vshift"`
	// SensorCal always has one entry per sensor.
	SensorCal  []SensorCal `json:"sensor_cal"`
	MatchColor bool        `json:"match_color"`
}

// Resolve returns the wire form of a validated projection.
func (p *Projection) Resolve() (Resolved, error) {
	q, err := p.Params()
	if err != nil {
		return Resolved{}, err
	}
	d := func(r float64) float64 { return math.Round(r*180/math.Pi*1e6) / 1e6 }
	cal := make([]SensorCal, q.Sensors)
	for i := range cal {
		c := q.Cal[i]
		cal[i] = SensorCal{Yaw: d(c.Yaw), Pitch: d(c.Pitch), Roll: d(c.Roll), CX: c.CX, CY: c.CY, Scale: c.Scale}
	}
	return Resolved{
		SensorCal: cal, MatchColor: q.MatchColor,
		Profile: p.Profile, Sensors: q.Sensors, PanelAspect: q.PanelAspect,
		Spacing: d(q.Spacing), Focal: q.Focal, K1: q.K1, K2: q.K2,
		SensorPitch: d(q.SensorPitch), CenterY: q.CenterY, Blend: d(q.Blend),
		Tilt: d(q.Tilt), Roll: d(q.Roll), HFov: d(q.HFov), VFov: d(q.VFov),
		VShift: d(q.VShift),
	}, nil
}
