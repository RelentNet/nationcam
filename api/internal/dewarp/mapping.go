package dewarp

import "math"

// Sample is where one output point reads the source frame. A and B are the two
// sensors that can see it (B is the neighbour across the nearest seam); each is
// a position in the whole source frame, 0..1 on both axes, and is only usable
// when its OK flag is set. WB is B's share of the mix (0 = A alone).
type Sample struct {
	AX, AY float64
	AOK    bool
	BX, BY float64
	BOK    bool
	WB     float64
	// F is the output point's yaw as a real sensor index (1.5 = the middle
	// of the second sensor). The colour matching ramps across a sensor by it.
	F float64
}

// Map returns the source position(s) for output point (u, v), both 0..1 with
// v growing downward. The output is an equirectangular panorama around the
// world vertical: u is yaw and v is pitch, both linear in angle. (Linear
// pitch, rather than its tangent, is what lets the full ~90° sensor height
// fit without the top and bottom being stretched to twice their size.)
//
//	world ray  d = (sin yaw, tan pitch, cos yaw)
//	head ray   h = Rx(tilt) · Rz(roll) · d          (undo the mount's tilt)
//	sensor i   picked by h's yaw; s = Rz(roll_i) · Rx(pitch_i) · Ry(-yaw_i) · h
//	lens       r = f_i(θ + k1 θ³ + k2 θ⁵), θ = angle of s off the optical axis
//
// yaw_i, pitch_i, roll_i, f_i and the optical centre are the profile's shared
// values plus sensor i's own calibration (Params.Cal).
//
// The GLSL in web-next/src/lib/dewarp/shader.ts is this function line for line.
func (p Params) Map(u, v float64) Sample {
	yaw := (u - 0.5) * p.HFov
	pitch := (0.5-v)*p.VFov + p.VShift
	pitch = math.Min(math.Max(pitch, -maxPitch), maxPitch)
	y := math.Tan(pitch)

	// World ray, then into the camera head's frame.
	dx, dy, dz := math.Sin(yaw), y, math.Cos(yaw)
	sr, cr := math.Sincos(p.Roll)
	dx, dy = cr*dx-sr*dy, sr*dx+cr*dy
	st, ct := math.Sincos(p.Tilt)
	dy, dz = ct*dy-st*dz, st*dy+ct*dz

	n := float64(p.Sensors)
	phi := math.Atan2(dx, dz)
	f := phi/p.Spacing + n/2 // sensor index as a real number
	i := math.Min(math.Max(math.Floor(f), 0), n-1)

	// The nearest seam and the neighbour beyond it.
	frac := f - i
	j := i + 1
	dist := (1 - frac) * p.Spacing // angular distance to that seam
	if frac < 0.5 {
		j = i - 1
		dist = frac * p.Spacing
	}

	var s Sample
	s.F = f
	s.AX, s.AY, s.AOK = p.sensor(i, dx, dy, dz)
	if j >= 0 && j < n && p.Blend > 0 && dist < p.Blend/2 {
		s.BX, s.BY, s.BOK = p.sensor(j, dx, dy, dz)
		// 0.5 on the seam, falling to 0 at the edge of the blend band.
		s.WB = 0.5 * (1 - smoothstep(dist/(p.Blend/2)))
	}
	if !s.AOK && s.BOK {
		s.WB = 1
	} else if !s.BOK {
		s.WB = 0
	}
	return s
}

// sensor projects a head-frame ray into sensor i's panel and returns its
// position in the whole frame.
func (p Params) sensor(i, dx, dy, dz float64) (x, y float64, ok bool) {
	n := float64(p.Sensors)
	c := p.Cal[int(i)]
	psi := (i-(n-1)/2)*p.Spacing + c.Yaw
	sp, cp := math.Sincos(psi)
	x1 := cp*dx - sp*dz
	z1 := sp*dx + cp*dz
	st, ct := math.Sincos(p.SensorPitch + c.Pitch)
	y1 := ct*dy - st*z1
	z2 := st*dy + ct*z1
	sr, cr := math.Sincos(c.Roll)
	x1, y1 = cr*x1+sr*y1, cr*y1-sr*x1

	rho := math.Hypot(x1, y1)
	theta := math.Atan2(rho, z2)
	if theta > 1.4 { // past ~80° off axis no lens here has a picture
		return 0, 0, false
	}
	t2 := theta * theta
	r := p.Focal * (1 + c.Scale) * theta * (1 + t2*(p.K1+t2*p.K2))
	var px, py float64
	if rho > 1e-9 {
		px, py = r*x1/rho, r*y1/rho
	}
	// Panel coordinates in panel widths: x 0..1, y 0..PanelAspect.
	px = 0.5 + c.CX + px
	py = p.CenterY*p.PanelAspect + c.CY - py
	if px < 0 || px > 1 || py < 0 || py > p.PanelAspect {
		return 0, 0, false
	}
	return (i + px) / n, py / p.PanelAspect, true
}

// maxPitch keeps tan(pitch) finite for a window that reaches the zenith.
const maxPitch = 1.48

func smoothstep(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t * t * (3 - 2*t)
}
