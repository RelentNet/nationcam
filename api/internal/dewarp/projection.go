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

// Projection is the JSON stored in videos.projection. Profile is the slug of a
// Profile (a dewarp_profiles row), the camera model's geometry; every other field is an optional per-installation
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
}

// Params is a Projection resolved against its profile: everything the mapping
// needs, angles in radians.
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
}

// ErrUnknownProfile is returned for a profile that is neither stored nor
// built in.
var ErrUnknownProfile = errors.New("unknown projection profile")

// Parse decodes and validates a stored projection. Empty input and JSON null
// mean "no dewarp" and return (nil, nil). Unknown fields are rejected so a
// typo in a tuning key is an error rather than a silently ignored setting.
func Parse(raw []byte) (*Projection, error) {
	p, err := decodeProjection(raw)
	if err != nil || p == nil {
		return nil, err
	}
	if _, err := p.Params(); err != nil {
		return nil, err
	}
	return p, nil
}

// decodeProjection is Parse without the profile lookup and range checks.
func decodeProjection(raw []byte) (*Projection, error) {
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
	return &p, nil
}

// Canonical re-encodes a validated projection for storage: known keys only,
// stable order, unset overrides omitted.
func (p *Projection) Canonical() []byte {
	b, _ := json.Marshal(p)
	return b
}

func deg(d float64) float64 { return d * math.Pi / 180 }

// Params resolves the projection against its profile in the active table
// (see SetProfiles) and checks every value is in a range the mapping is
// defined for.
func (p *Projection) Params() (Params, error) {
	pr, ok := LookupProfile(p.Profile)
	if !ok {
		return Params{}, fmt.Errorf("%w %q", ErrUnknownProfile, p.Profile)
	}
	return p.ParamsFor(pr)
}

// ParamsFor resolves the projection against the given profile, whatever the
// active table holds. The profile is taken as valid (see Profile.Validate).
func (p *Projection) ParamsFor(pr Profile) (Params, error) {
	var firstErr error
	pick := func(name string, v *float64, def float64) float64 {
		if v == nil {
			return def
		}
		if err := inLimit(name, *v); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("projection: %w", err)
			}
			return def
		}
		return *v
	}
	out := Params{
		Sensors:     pr.Sensors,
		PanelAspect: pr.PanelAspect,
		Tilt:        deg(pick("tilt", p.Tilt, 0)),
		Roll:        deg(pick("roll", p.Roll, 0)),
		HFov:        deg(pick("hfov", p.HFov, pr.HFov)),
		VFov:        deg(pick("vfov", p.VFov, pr.VFov)),
		VShift:      deg(pick("vshift", p.VShift, pr.VShift)),
		Focal:       pick("focal", p.Focal, pr.Focal),
		K1:          pick("k1", p.K1, pr.K1),
		K2:          pick("k2", p.K2, pr.K2),
		Spacing:     deg(pick("spacing", p.Spacing, pr.Spacing)),
		SensorPitch: deg(pick("sensor_pitch", p.SensorPitch, pr.SensorPitch)),
		CenterY:     pick("center_y", p.CenterY, pr.CenterY),
		Blend:       deg(pick("blend", p.Blend, pr.Blend)),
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

// Resolved is Params in the units of Projection (degrees). vectors.json holds
// one per case, which is how the TypeScript resolver is checked against this
// one.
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
}

// Resolve returns the wire form of a validated projection.
func (p *Projection) Resolve() (Resolved, error) {
	q, err := p.Params()
	if err != nil {
		return Resolved{}, err
	}
	return p.resolved(q), nil
}

// ResolveFor is Resolve against the given profile (see ParamsFor).
func (p *Projection) ResolveFor(pr Profile) (Resolved, error) {
	q, err := p.ParamsFor(pr)
	if err != nil {
		return Resolved{}, err
	}
	return p.resolved(q), nil
}

func (p *Projection) resolved(q Params) Resolved {
	d := func(r float64) float64 { return math.Round(r*180/math.Pi*1e6) / 1e6 }
	return Resolved{
		Profile: p.Profile, Sensors: q.Sensors, PanelAspect: q.PanelAspect,
		Spacing: d(q.Spacing), Focal: q.Focal, K1: q.K1, K2: q.K2,
		SensorPitch: d(q.SensorPitch), CenterY: q.CenterY, Blend: d(q.Blend),
		Tilt: d(q.Tilt), Roll: d(q.Roll), HFov: d(q.HFov), VFov: d(q.VFov),
		VShift: d(q.VShift),
	}
}
