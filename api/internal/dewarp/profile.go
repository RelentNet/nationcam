package dewarp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
)

// Profile is one camera model's geometry and default window: what a
// Projection's "profile" names. Profiles are data (the dewarp_profiles table,
// managed by admins); this is also their wire form, the body of the admin
// create/update calls and the exported JSON file. Angles are degrees.
type Profile struct {
	Slug  string `json:"slug"`  // what videos.projection stores; never changes
	Label string `json:"label"` // shown in the admin picker

	Sensors     int     `json:"sensors"`      // panels side by side in the source frame
	PanelAspect float64 `json:"panel_aspect"` // panel height / panel width
	Spacing     float64 `json:"spacing"`      // yaw between neighbouring sensors
	Focal       float64 `json:"focal"`        // focal length in panel widths
	K1          float64 `json:"k1"`           // radial terms: r = f(θ + k1 θ³ + k2 θ⁵)
	K2          float64 `json:"k2"`
	SensorPitch float64 `json:"sensor_pitch"` // each sensor's pitch about its own axis
	CenterY     float64 `json:"center_y"`     // optical centre, fraction of panel height from the top
	Blend       float64 `json:"blend"`        // width of the cross-fade at each seam

	// The window a camera gets when its projection sets none of its own.
	HFov   float64 `json:"hfov"`
	VFov   float64 `json:"vfov"`
	VShift float64 `json:"vshift"`
}

// ProfileAxisP3807 is the AXIS P3807-PVE in "8.3MP client dewarp" capture
// mode: four 1080x1920 portrait sensors, 3.2 mm lenses, fanned 45° apart to
// cover 180°. Axis publishes no lens model for it; the numbers were fitted to
// frames from a real unit (see "Camera projection (dewarp)" in AGENTS.md for
// how to refit).
const ProfileAxisP3807 = "axis-p3807-pve"

// builtins are compiled in so a camera never loses its dewarp when the
// dewarp_profiles table is empty or cannot be read. A stored row with the same
// slug replaces the built-in one. schema.sql seeds the same numbers
// (TestSchemaSeedsBuiltins in api/sql keeps the two identical).
var builtins = []Profile{{
	Slug:        ProfileAxisP3807,
	Label:       "AXIS P3807-PVE (client dewarp, 4 sensors)",
	Sensors:     4,
	PanelAspect: 16.0 / 9.0,
	Spacing:     45,
	Focal:       1.08,
	K1:          0.079,
	K2:          -0.086,
	SensorPitch: 2.2,
	CenterY:     0.5,
	Blend:       2,
	HFov:        180,
	// The tallest window every sensor fills at tilt 0: no empty corners.
	VFov:   90,
	VShift: 2.2,
}}

// Builtins returns the compiled-in profiles.
func Builtins() []Profile { return append([]Profile(nil), builtins...) }

// IsBuiltin reports whether slug has a compiled-in profile.
func IsBuiltin(slug string) bool {
	for _, p := range builtins {
		if p.Slug == slug {
			return true
		}
	}
	return false
}

// Limit is the accepted range of one number. The profile's own fields and a
// camera's overrides of them share these, so a value that is valid in one
// place is valid in the other.
type Limit struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

// Limits is keyed by JSON field name. web-next/src/lib/dewarp/projection.ts
// carries the same table for its forms; the vectors file pins the copy.
var Limits = map[string]Limit{
	"sensors":      {1, 8},
	"panel_aspect": {0.25, 4},
	"spacing":      {20, 90},
	"focal":        {0.3, 3},
	"k1":           {-1, 1},
	"k2":           {-1, 1},
	"sensor_pitch": {-60, 60},
	"center_y":     {0.2, 0.8},
	"blend":        {0, 15},
	"hfov":         {30, 200},
	"vfov":         {20, 120},
	"vshift":       {-45, 45},
	"tilt":         {-80, 80},
	"roll":         {-30, 30},
}

func inLimit(name string, v float64) error {
	l := Limits[name]
	if math.IsNaN(v) || math.IsInf(v, 0) || v < l.Min || v > l.Max {
		return fmt.Errorf("%s must be between %g and %g", name, l.Min, l.Max)
	}
	return nil
}

var slugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// MaxSlugLen and MaxLabelLen bound a profile's two text fields.
const (
	MaxSlugLen  = 64
	MaxLabelLen = 120
)

// Validate checks every field. The first problem is returned, prefixed
// "profile: ".
func (p Profile) Validate() error {
	if len(p.Slug) > MaxSlugLen || !slugRe.MatchString(p.Slug) {
		return fmt.Errorf("profile: slug must be 1-%d characters of a-z, 0-9 and single dashes", MaxSlugLen)
	}
	if l := strings.TrimSpace(p.Label); l == "" || len(l) > MaxLabelLen || l != p.Label {
		return fmt.Errorf("profile: label is required (at most %d characters, no leading or trailing space)", MaxLabelLen)
	}
	for _, f := range []struct {
		name string
		v    float64
	}{
		{"sensors", float64(p.Sensors)},
		{"panel_aspect", p.PanelAspect},
		{"spacing", p.Spacing},
		{"focal", p.Focal},
		{"k1", p.K1},
		{"k2", p.K2},
		{"sensor_pitch", p.SensorPitch},
		{"center_y", p.CenterY},
		{"blend", p.Blend},
		{"hfov", p.HFov},
		{"vfov", p.VFov},
		{"vshift", p.VShift},
	} {
		if err := inLimit(f.name, f.v); err != nil {
			return fmt.Errorf("profile: %w", err)
		}
	}
	return nil
}

// profileInput is Profile with every field optional, so a missing key can be
// told from a zero.
type profileInput struct {
	Slug        *string  `json:"slug"`
	Label       *string  `json:"label"`
	Sensors     *float64 `json:"sensors"`
	PanelAspect *float64 `json:"panel_aspect"`
	Spacing     *float64 `json:"spacing"`
	Focal       *float64 `json:"focal"`
	K1          *float64 `json:"k1"`
	K2          *float64 `json:"k2"`
	SensorPitch *float64 `json:"sensor_pitch"`
	CenterY     *float64 `json:"center_y"`
	Blend       *float64 `json:"blend"`
	HFov        *float64 `json:"hfov"`
	VFov        *float64 `json:"vfov"`
	VShift      *float64 `json:"vshift"`
}

// ParseProfile decodes and validates a profile: an admin create/update body
// or an imported file. It is strict on purpose, since a profile silently
// missing a number would dewarp every camera that uses it wrongly: every
// field is required, an unknown field is an error, and each number must be in
// its Limits range.
func ParseProfile(raw []byte) (Profile, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var in profileInput
	if err := dec.Decode(&in); err != nil {
		return Profile{}, fmt.Errorf("profile: %w", err)
	}
	if dec.More() {
		return Profile{}, errors.New("profile: trailing data")
	}
	var missing []string
	str := func(name string, v *string) string {
		if v == nil {
			missing = append(missing, name)
			return ""
		}
		return *v
	}
	num := func(name string, v *float64) float64 {
		if v == nil {
			missing = append(missing, name)
			return 0
		}
		return *v
	}
	p := Profile{
		Slug:        str("slug", in.Slug),
		Label:       str("label", in.Label),
		PanelAspect: num("panel_aspect", in.PanelAspect),
		Spacing:     num("spacing", in.Spacing),
		Focal:       num("focal", in.Focal),
		K1:          num("k1", in.K1),
		K2:          num("k2", in.K2),
		SensorPitch: num("sensor_pitch", in.SensorPitch),
		CenterY:     num("center_y", in.CenterY),
		Blend:       num("blend", in.Blend),
		HFov:        num("hfov", in.HFov),
		VFov:        num("vfov", in.VFov),
		VShift:      num("vshift", in.VShift),
	}
	sensors := num("sensors", in.Sensors)
	if len(missing) > 0 {
		sort.Strings(missing)
		return Profile{}, fmt.Errorf("profile: missing %s", strings.Join(missing, ", "))
	}
	if sensors != math.Trunc(sensors) {
		return Profile{}, errors.New("profile: sensors must be a whole number")
	}
	if err := inLimit("sensors", sensors); err != nil {
		return Profile{}, fmt.Errorf("profile: %w", err)
	}
	p.Sensors = int(sensors)
	if err := p.Validate(); err != nil {
		return Profile{}, err
	}
	return p, nil
}

// ── The active profile table ──────────────────────────────────────

// active is what Projection.Params resolves against: the built-ins overlaid
// with whatever SetProfiles was last given. It is process-wide so every still
// (posters, private stills, the archive job) and the projection endpoint see
// the same table without each carrying a database handle.
var active atomic.Pointer[map[string]Profile]

func table() map[string]Profile {
	if m := active.Load(); m != nil {
		return *m
	}
	m := make(map[string]Profile, len(builtins))
	for _, p := range builtins {
		m[p.Slug] = p
	}
	return m
}

// SetProfiles replaces the stored profiles (the rows of dewarp_profiles). The
// built-ins stay underneath: a stored profile with a built-in's slug replaces
// it, and SetProfiles(nil) leaves the built-ins alone. Invalid entries are
// skipped and returned, so one bad row cannot take the others down.
func SetProfiles(stored []Profile) (skipped []error) {
	m := make(map[string]Profile, len(builtins)+len(stored))
	for _, p := range builtins {
		m[p.Slug] = p
	}
	for _, p := range stored {
		if err := p.Validate(); err != nil {
			skipped = append(skipped, fmt.Errorf("%q: %w", p.Slug, err))
			continue
		}
		m[p.Slug] = p
	}
	active.Store(&m)
	return skipped
}

// LookupProfile returns the active profile for slug.
func LookupProfile(slug string) (Profile, bool) {
	p, ok := table()[slug]
	return p, ok
}

// Profiles lists the active profiles, sorted by slug.
func Profiles() []Profile {
	t := table()
	out := make([]Profile, 0, len(t))
	for _, p := range t {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}
