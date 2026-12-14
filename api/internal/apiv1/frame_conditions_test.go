package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// ── The fake's side of the three reads, with the SQL's rules ─────────

func (f *fakeStore) read(name string) {
	if f.condReads == nil {
		f.condReads = map[string]int{}
	}
	f.condReads[name]++
}

func (f *fakeStore) ListCameraPlacements(_ context.Context, videoID int32) ([]db.CameraPlacement, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.read("placements")
	out := []db.CameraPlacement{}
	for _, s := range f.stays {
		if s.VideoID == videoID {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].FromAt.Before(out[b].FromAt) })
	return out, nil
}

func (f *fakeStore) ListSiteObservationsBetween(_ context.Context, arg db.ListSiteObservationsBetweenParams) ([]db.ListSiteObservationsBetweenRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.read("observations")
	out := []db.ListSiteObservationsBetweenRow{}
	for _, r := range f.samples {
		if slices.Contains(arg.LocationIds, r.SublocationID) && !r.ObservedAt.Before(arg.Since) && !r.ObservedAt.After(arg.Until) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeStore) ListSiteAlertsBetween(_ context.Context, arg db.ListSiteAlertsBetweenParams) ([]db.ListSiteAlertsBetweenRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.read("alerts")
	out := []db.ListSiteAlertsBetweenRow{}
	for _, a := range f.alertSpans {
		begins := a.FirstSeenAt
		if a.Onset.Valid && a.Onset.Time.Before(begins) {
			begins = a.Onset.Time
		}
		if slices.Contains(arg.LocationIds, a.SublocationID) && !begins.After(arg.Until) && !a.LastSeenAt.Before(arg.SeenSince) {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeStore) SublocationHasCoordinates(_ context.Context, id int32) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.read("coordinates")
	l, ok := f.locations[id]
	if !ok {
		return false, pgx.ErrNoRows
	}
	return l.Lat.Valid && l.Lng.Valid, nil
}

// ── The rig ──────────────────────────────────────────────────────────

// Frames in these tests are on 2026-07-01, when Chicago is five hours
// behind UTC: 09:00 on the archive's clock is 14:00 UTC.
const condDay = "2026-07-01"

func condAt(h, m int) time.Time { return time.Date(2026, 7, 1, h, m, 0, 0, time.UTC) }

type condRig struct {
	h     http.Handler
	api   huma.API
	store *fakeStore
	snaps *archive.Store
}

// newCondRig: account 1 is on a plan. Camera 11 (private, account 1) stands
// at location 7 and has been recorded there since June; camera 10 (public,
// account 1) stands at location 7 and has never been recorded; camera 12
// (account 1) stands at location 8, which has no coordinates; camera 20
// (account 2, no plan) stands at location 9, which is recorded for someone
// else; camera 13 stands nowhere. Each has a frame at 09:00.
func newCondRig(t *testing.T) *condRig {
	t.Helper()
	store := newFakeStore()
	seedCameras(store)
	seedLocations(store)
	store.setPlan(1, "pro")
	coords := func(id int32, has bool) {
		l := store.locations[id]
		l.Lat, l.Lng = pgtype.Float8{Float64: 29.95, Valid: has}, pgtype.Float8{Float64: -90.07, Valid: has}
		store.locations[id] = l
	}
	coords(7, true)
	coords(8, false)
	coords(9, true)
	at := func(id, loc int32) {
		l := loc
		store.camera(id).SublocationID = &l
	}
	at(10, 7)
	at(12, 8)
	at(20, 9)
	store.stays = []db.CameraPlacement{{VideoID: 11, SublocationID: 7, FromAt: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)}}

	now := testNow
	r := &condRig{store: store, snaps: &archive.Store{Dir: t.TempDir()}}
	r.h = routerFor(t, Deps{Store: store, Snapshots: r.snaps, Now: func() time.Time { return now },
		Resize: func(j []byte, _ int) ([]byte, error) { return j, nil }}, &r.api)
	for _, id := range []int32{10, 11, 12, 13, 20} {
		r.frame(t, id, condDay, 9, 0)
	}
	// What the recorder stored for location 7 around 14:00 UTC.
	store.samples = []db.ListSiteObservationsBetweenRow{
		sample(7, "open-meteo", "model", condAt(14, 0), func(r *db.ListSiteObservationsBetweenRow) {
			r.TempF, r.FeelsF, r.HumidityPct = f32(88.4), f32(97.123), f32(71)
			r.WindMph, r.GustMph, r.WindDirDeg = f32(9.5), f32(18.2), f32(190)
			interval := int32(900)
			r.PrecipIn, r.PrecipIntervalS = f32(0.05), &interval
			r.VisibilityMi, r.CloudCoverPct = f32(9.9), f32(40)
			r.WeatherCode = pgtype.Int2{Int16: 2, Valid: true}
		}),
		sample(7, "nws:KMSY", "observed", condAt(13, 53), func(r *db.ListSiteObservationsBetweenRow) {
			r.TempF, r.WindMph, r.DistanceMi = f32(87), f32(8), f32(6.2)
		}),
		sample(7, "goes-glm", "observed", condAt(14, 0), func(r *db.ListSiteObservationsBetweenRow) {
			ten, thirty := int32(0), int32(4)
			r.LightningStatus, r.LightningNearestMi = pgtype.Text{String: "caution", Valid: true}, f32(18.5)
			r.Strikes10mi, r.Strikes30mi = &ten, &thirty
		}),
		// Location 9 is recorded too (for some other account's camera).
		sample(9, "open-meteo", "model", condAt(14, 0), func(r *db.ListSiteObservationsBetweenRow) { r.TempF = f32(70) }),
	}
	store.alertSpans = []db.ListSiteAlertsBetweenRow{
		{SublocationID: 7, AlertID: "a1", Event: "Heat Advisory", Severity: "Moderate", FirstSeenAt: condAt(12, 0), LastSeenAt: condAt(15, 0)},
		{SublocationID: 7, AlertID: "a2", Event: "Severe Thunderstorm Warning", Severity: "Severe", FirstSeenAt: condAt(13, 45), LastSeenAt: condAt(14, 15)},
		{SublocationID: 7, AlertID: "a3", Event: "Flood Watch", Severity: "Severe", FirstSeenAt: condAt(16, 0), LastSeenAt: condAt(18, 0)}, // later
	}
	return r
}

func sample(loc int32, source, kind string, at time.Time, mut ...func(*db.ListSiteObservationsBetweenRow)) db.ListSiteObservationsBetweenRow {
	r := db.ListSiteObservationsBetweenRow{SublocationID: loc, Source: source, Kind: kind, ObservedAt: at, Status: "ok"}
	for _, m := range mut {
		m(&r)
	}
	return r
}

func (r *condRig) frame(t *testing.T, cam int32, day string, hh, mm int) {
	t.Helper()
	d, err := time.ParseInLocation("2006-01-02", day, archive.Location)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, archive.Location)
	if _, err := r.snaps.Write(archive.KeyOf(cam, r.store.camera(cam).AccountID), at, []byte("jpeg")); err != nil {
		t.Fatal(err)
	}
}

type condFrames struct {
	Day        string                `json:"day"`
	Data       []Frame               `json:"data"`
	Conditions *FrameConditionsTable `json:"conditions"`
}

// expand turns a listed frame's references back into the conditions written
// out in full, as get-camera-frame-conditions gives them. An index outside
// the table fails the test.
func expand(t *testing.T, table *FrameConditionsTable, f Frame) FrameWithConditions {
	t.Helper()
	out := FrameWithConditions{TakenAt: f.TakenAt, LocalTime: f.LocalTime, URL: f.URL, ConditionsNote: f.ConditionsNote,
		Conditions: frameConditionsField{asked: f.Conditions.asked}}
	refs := f.Conditions.v
	if refs == nil {
		return out
	}
	if table == nil {
		t.Fatalf("%s: conditions without the table", f.LocalTime)
	}
	in := func(i, n int) {
		t.Helper()
		if i < 0 || i >= n {
			t.Fatalf("%s: index %d outside a table of %d", f.LocalTime, i, n)
		}
	}
	reading := func(ref FrameReadingRef) FrameReading {
		in(ref.Reading, len(table.Readings))
		s := table.Readings[ref.Reading]
		return FrameReading{Source: s.Source, Kind: s.Kind, ObservedAt: s.ObservedAt, OffsetSeconds: ref.OffsetSeconds,
			Backfilled: s.Backfilled, DistanceMi: s.DistanceMi, TempF: s.TempF, FeelsF: s.FeelsF, HumidityPct: s.HumidityPct,
			WindMph: s.WindMph, GustMph: s.GustMph, WindDirDeg: s.WindDirDeg, PrecipIn: s.PrecipIn,
			PrecipRateInHr: s.PrecipRateInHr, VisibilityMi: s.VisibilityMi, WeatherCode: s.WeatherCode, Condition: s.Condition}
	}
	c := &FrameConditions{LocationID: refs.LocationID, Readings: []FrameReading{}, Alerts: []FrameAlert{}, Unavailable: []FrameUnavailable{}}
	if refs.Primary != nil {
		p := reading(*refs.Primary)
		c.Primary = &p
	}
	for _, r := range refs.Readings {
		c.Readings = append(c.Readings, reading(r))
	}
	if g := refs.Lightning; g != nil {
		in(g.Lightning, len(table.Lightning))
		s := table.Lightning[g.Lightning]
		c.Lightning = &FrameLightning{Status: s.Status, NearestMi: s.NearestMi, Strikes10mi: s.Strikes10mi, Strikes30mi: s.Strikes30mi,
			ObservedAt: s.ObservedAt, OffsetSeconds: g.OffsetSeconds, Source: s.Source}
	}
	for _, a := range refs.Alerts {
		in(a, len(table.Alerts))
		c.Alerts = append(c.Alerts, table.Alerts[a])
	}
	for _, u := range refs.Unavailable {
		in(u.Unavailable, len(table.Unavailable))
		s := table.Unavailable[u.Unavailable]
		c.Unavailable = append(c.Unavailable, FrameUnavailable{Source: s.Source, ObservedAt: s.ObservedAt, OffsetSeconds: u.OffsetSeconds, Reason: s.Reason})
	}
	out.Conditions.v = c
	return out
}

// list reads a day's frames with conditions and writes each frame's
// conditions out in full, so the tests read both operations alike.
func (r *condRig) list(t *testing.T, who map[string]string, cam int, day string) []FrameWithConditions {
	t.Helper()
	rec := call(t, r.h, http.MethodGet, fmt.Sprintf("/v1/cameras/%d/frames?day=%s&include=conditions", cam, day), who, nil)
	if rec.Code != 200 {
		t.Fatalf("frames of camera %d: %d %s", cam, rec.Code, rec.Body.String())
	}
	got := decode[condFrames](t, rec.Body.Bytes())
	if got.Conditions == nil {
		t.Fatalf("frames of camera %d: no conditions table: %s", cam, rec.Body.String())
	}
	out := make([]FrameWithConditions, len(got.Data))
	for i, f := range got.Data {
		out[i] = expand(t, got.Conditions, f)
	}
	return out
}

// The two ways to read a frame's conditions.
func condPaths(cam int) []string {
	return []string{
		fmt.Sprintf("/v1/cameras/%d/frames?day=%s&include=conditions", cam, condDay),
		fmt.Sprintf("/v1/cameras/%d/frames/%s/0900.jpg/conditions", cam, condDay),
	}
}

// ── Tests ────────────────────────────────────────────────────────────

// The shape, on the wire, exactly: both operations give the same frame.
func TestFrameConditionsShape(t *testing.T) {
	r := newCondRig(t)
	const want = `{"taken_at":"2026-07-01T14:00:00Z","local_time":"09:00","url":"/api/v1/cameras/11/frames/2026-07-01/0900.jpg",` +
		`"conditions":{"location_id":7,` +
		`"primary":{"source":"open-meteo","kind":"model","observed_at":"2026-07-01T14:00:00Z","offset_seconds":0,"backfilled":false,` +
		`"temp_f":88.4,"feels_f":97.12,"humidity_pct":71,"wind_mph":9.5,"gust_mph":18.2,"wind_dir_deg":190,"precip_in":0.05,"precip_rate_in_hr":0.2,"visibility_mi":9.9,"weather_code":2,"condition":"Partly cloudy"},` +
		`"readings":[{"source":"open-meteo","kind":"model","observed_at":"2026-07-01T14:00:00Z","offset_seconds":0,"backfilled":false,` +
		`"temp_f":88.4,"feels_f":97.12,"humidity_pct":71,"wind_mph":9.5,"gust_mph":18.2,"wind_dir_deg":190,"precip_in":0.05,"precip_rate_in_hr":0.2,"visibility_mi":9.9,"weather_code":2,"condition":"Partly cloudy"},` +
		`{"source":"nws:KMSY","kind":"observed","observed_at":"2026-07-01T13:53:00Z","offset_seconds":420,"backfilled":false,"distance_mi":6.2,"temp_f":87,"wind_mph":8}],` +
		`"lightning":{"status":"caution","nearest_mi":18.5,"strikes_10mi":0,"strikes_30mi":4,"observed_at":"2026-07-01T14:00:00Z","offset_seconds":0,"source":"Satellite-detected (NOAA GOES)"},` +
		`"alerts":[{"event":"Severe Thunderstorm Warning","severity":"Severe"},{"event":"Heat Advisory","severity":"Moderate"}],` +
		`"unavailable":[]}}`
	rec := call(t, r.h, http.MethodGet, condPaths(11)[1], as("alice"), nil)
	got := strings.TrimSpace(rec.Body.String())
	// The lightning source wording belongs to the lightning package.
	var probe struct {
		Conditions struct {
			Lightning struct{ Source string }
		}
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &probe)
	wantBody := strings.Replace(want, "Satellite-detected (NOAA GOES)", probe.Conditions.Lightning.Source, 1)
	if rec.Code != 200 || got != wantBody {
		t.Errorf("get-camera-frame-conditions: %d\n got %s\nwant %s", rec.Code, got, wantBody)
	}
	if !strings.Contains(probe.Conditions.Lightning.Source, "GOES") {
		t.Errorf("lightning source = %q", probe.Conditions.Lightning.Source)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	// The list gives each stored value once, in its top-level table, and the
	// frame refers to it; written out again it is exactly the frame above.
	const wantList = `{"day":"2026-07-01","timezone":"America/Chicago","data":[{"taken_at":"2026-07-01T14:00:00Z","local_time":"09:00","url":"/api/v1/cameras/11/frames/2026-07-01/0900.jpg",` +
		`"conditions":{"location_id":7,"primary":{"reading":0,"offset_seconds":0},"readings":[{"reading":0,"offset_seconds":0},{"reading":1,"offset_seconds":420}],` +
		`"lightning":{"lightning":0,"offset_seconds":0},"alerts":[0,1],"unavailable":[]}}],` +
		`"conditions":{"readings":[{"source":"open-meteo","kind":"model","observed_at":"2026-07-01T14:00:00Z","backfilled":false,` +
		`"temp_f":88.4,"feels_f":97.12,"humidity_pct":71,"wind_mph":9.5,"gust_mph":18.2,"wind_dir_deg":190,"precip_in":0.05,"precip_rate_in_hr":0.2,"visibility_mi":9.9,"weather_code":2,"condition":"Partly cloudy"},` +
		`{"source":"nws:KMSY","kind":"observed","observed_at":"2026-07-01T13:53:00Z","backfilled":false,"distance_mi":6.2,"temp_f":87,"wind_mph":8}],` +
		`"lightning":[{"status":"caution","nearest_mi":18.5,"strikes_10mi":0,"strikes_30mi":4,"observed_at":"2026-07-01T14:00:00Z","source":"Satellite-detected (NOAA GOES)"}],` +
		`"unavailable":[],"alerts":[{"event":"Severe Thunderstorm Warning","severity":"Severe"},{"event":"Heat Advisory","severity":"Moderate"}]}}`
	rec = call(t, r.h, http.MethodGet, condPaths(11)[0], as("alice"), nil)
	wantListBody := strings.Replace(wantList, "Satellite-detected (NOAA GOES)", probe.Conditions.Lightning.Source, 1)
	if list := strings.TrimSpace(rec.Body.String()); list != wantListBody {
		t.Errorf("list-camera-frames?include=conditions:\n got %s\nwant %s", list, wantListBody)
	}
	frames := r.list(t, as("alice"), 11, condDay)
	if b, _ := json.Marshal(frames[0]); len(frames) != 1 || string(b) != wantBody {
		t.Errorf("the listed frame written out:\n got %s\nwant %s", b, wantBody)
	}

	// A frame that is not in the archive, and names that are not frames.
	for _, p := range []string{"/v1/cameras/11/frames/2026-07-01/0915.jpg/conditions", "/v1/cameras/11/frames/2026-07-01/passwd/conditions",
		"/v1/cameras/11/frames/yesterday/0900.jpg/conditions", "/v1/cameras/11/frames/..%2F..%2F10%2F2026-07-01/0900.jpg/conditions"} {
		if rec := call(t, r.h, http.MethodGet, p, as("alice"), nil); rec.Code != 404 || strings.Contains(rec.Body.String(), "temp_f") {
			t.Errorf("%s: %d %s", p, rec.Code, rec.Body.String())
		}
	}
	if rec := call(t, r.h, http.MethodGet, "/v1/cameras/11/frames?day=2026-07-01&include=everything", as("alice"), nil); rec.Code != 422 {
		t.Errorf("an unknown include: %d", rec.Code)
	}
}

// Who may read a frame's conditions is who may read the frame.
func TestFrameConditionsAccess(t *testing.T) {
	r := newCondRig(t)
	archiveTok := bearer(mustCreate(t, r.h, "read:archive").Token)
	weatherTok := bearer(mustCreate(t, r.h, "read:weather", "read:cameras", "read:locations").Token)
	unknown := call(t, r.h, http.MethodGet, "/v1/cameras/999/frames/2026-07-01/0900.jpg/conditions", as("bob"), nil)

	for i, path := range condPaths(11) {
		get := func(who map[string]string) (int, string) {
			rec := call(t, r.h, http.MethodGet, path, who, nil)
			return rec.Code, rec.Body.String()
		}
		for who, hdr := range map[string]map[string]string{"account admin": as("alice"), "viewer": as("victor"), "token": archiveTok, "staff": staff()} {
			if code, body := get(hdr); code != 200 || !strings.Contains(body, `"temp_f":88.4`) {
				t.Errorf("%s: %s: %d %s", path, who, code, body)
			}
		}
		refused := map[string]struct {
			who  map[string]string
			code int
		}{
			"nobody":                         {nil, 401},
			"a member of another account":    {as("bob"), 404},
			"a stranger":                     {as("mallory"), 404},
			"a token without read:archive":   {weatherTok, 403},
			"a token, another account's cam": {archiveTok, 404}, // asked about camera 20 below
		}
		for name, tc := range refused {
			p := path
			if strings.HasPrefix(name, "a token, another") {
				p = condPaths(20)[i]
			}
			rec := call(t, r.h, http.MethodGet, p, tc.who, nil)
			if rec.Code != tc.code {
				t.Errorf("%s: %s: %d, want %d (%s)", p, name, rec.Code, tc.code, rec.Body.String())
			}
			if body := rec.Body.String(); strings.Contains(body, "temp_f") || strings.Contains(body, "location_id") || strings.Contains(body, "conditions") {
				t.Errorf("%s: %s was told something: %s", p, name, body)
			}
		}
		// A restricted viewer: only the cameras picked for them.
		r.store.picks = map[string][]int32{"victor": {10}}
		if code, body := get(as("victor")); code != 404 || strings.Contains(body, "temp_f") {
			t.Errorf("%s: restricted viewer without the camera: %d %s", path, code, body)
		}
		r.store.picks = map[string][]int32{"victor": {11}}
		if code, body := get(as("victor")); code != 200 || !strings.Contains(body, `"temp_f":88.4`) {
			t.Errorf("%s: restricted viewer with the camera: %d %s", path, code, body)
		}
		r.store.picks = map[string][]int32{}
	}
	// Another account's camera and a camera that does not exist: one answer.
	hidden := call(t, r.h, http.MethodGet, condPaths(11)[1], as("bob"), nil)
	if hidden.Code != 404 || decodeError(t, hidden).Message != decodeError(t, unknown).Message {
		t.Errorf("hidden = %d %s, unknown = %s", hidden.Code, hidden.Body.String(), unknown.Body.String())
	}
}

// A private camera of an account whose service is off: its frames are
// refused, and so are their conditions, for everyone but staff.
func TestFrameConditionsFrozen(t *testing.T) {
	for name, freeze := range offStates() {
		r := newCondRig(t)
		tok := bearer(mustCreate(t, r.h, "read:archive").Token)
		r.store.setBilling(1, freeze)
		for _, path := range condPaths(11) {
			for who, hdr := range map[string]map[string]string{"account admin": as("alice"), "viewer": as("victor"), "token": tok} {
				rec := call(t, r.h, http.MethodGet, path, hdr, nil)
				if body := rec.Body.String(); rec.Code != http.StatusForbidden || !strings.Contains(body, billing.FrozenViewing) ||
					strings.Contains(body, "temp_f") || strings.Contains(body, "location_id") {
					t.Errorf("%s: %s: %s: %d %s, want 403 with the reason and nothing else", name, path, who, rec.Code, body)
				}
			}
			if rec := call(t, r.h, http.MethodGet, path, staff(), nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"temp_f":88.4`) {
				t.Errorf("%s: %s: staff: %d %s", name, path, rec.Code, rec.Body.String())
			}
			if rec := call(t, r.h, http.MethodGet, path, as("bob"), nil); rec.Code != 404 {
				t.Errorf("%s: %s: another account's member: %d, want 404", name, path, rec.Code)
			}
		}
		// The account's public camera is not frozen.
		if rec := call(t, r.h, http.MethodGet, condPaths(10)[0], as("alice"), nil); rec.Code != 200 {
			t.Errorf("%s: public camera: %d", name, rec.Code)
		}
	}
}

// Frames that have no conditions say why, and never borrow a value.
func TestFrameConditionsNone(t *testing.T) {
	r := newCondRig(t)
	null := func(t *testing.T, who map[string]string, cam int, day, wantNote string) {
		t.Helper()
		rec := call(t, r.h, http.MethodGet, fmt.Sprintf("/v1/cameras/%d/frames?day=%s&include=conditions", cam, day), who, nil)
		body := rec.Body.String()
		// null is on the wire, not left out.
		if rec.Code != 200 || !strings.Contains(body, `"conditions":null,"conditions_note":"`+wantNote+`"`) || strings.Contains(body, "temp_f") {
			t.Errorf("camera %d on %s: %d %s, want conditions null and note %q", cam, day, rec.Code, body, wantNote)
		}
		single := call(t, r.h, http.MethodGet, fmt.Sprintf("/v1/cameras/%d/frames/%s/0900.jpg/conditions", cam, day), who, nil)
		if !strings.Contains(single.Body.String(), `"conditions":null,"conditions_note":"`+wantNote+`"`) {
			t.Errorf("camera %d on %s, one frame: %d %s", cam, day, single.Code, single.Body.String())
		}
	}

	t.Run("an account that is not recorded", func(t *testing.T) {
		// Camera 20's account has no plan. Its location is recorded (for
		// someone else's camera) and has a sample at this very time: the
		// camera was never recorded, so it gets none of it.
		null(t, as("bob"), 20, condDay, NoteAccountNotOnPlan)
		if r.store.condReads["observations"] != 0 || r.store.condReads["alerts"] != 0 {
			t.Errorf("the stored samples were read for a camera never recorded: %v", r.store.condReads)
		}
	})
	t.Run("a location without coordinates", func(t *testing.T) {
		null(t, as("alice"), 12, condDay, NoteNoCoordinates)
	})
	t.Run("a camera with no location", func(t *testing.T) {
		null(t, as("alice"), 13, condDay, NoteNoLocation)
	})
	t.Run("a camera the recorder has not reached yet", func(t *testing.T) {
		null(t, as("alice"), 10, condDay, NoteNotYet)
	})
	t.Run("a time before recording began", func(t *testing.T) {
		r.frame(t, 11, "2026-05-01", 9, 0)
		null(t, as("alice"), 11, "2026-05-01", NoteNotYet)
	})
	t.Run("a moved camera's photo from before its first stay", func(t *testing.T) {
		// Camera 11 now stands at location 9, which is recorded for another
		// account and has a sample at the very time of an old photo. The
		// photo is older than camera 11's first stay (at 7, from June): it
		// gets nothing, never location 9's record.
		moved := int32(9)
		was := r.store.camera(11).SublocationID
		r.store.camera(11).SublocationID = &moved
		defer func() { r.store.camera(11).SublocationID = was }()
		r.store.samples = append(r.store.samples, sample(9, "open-meteo", "model", time.Date(2026, 5, 2, 14, 0, 0, 0, time.UTC),
			func(r *db.ListSiteObservationsBetweenRow) { r.TempF = f32(66.6) }))
		r.frame(t, 11, "2026-05-02", 9, 0)
		null(t, as("alice"), 11, "2026-05-02", NoteNotYet)
		null(t, staff(), 11, "2026-05-02", NoteNotYet)
	})
	t.Run("a time the recorder was not running", func(t *testing.T) {
		r.frame(t, 11, "2026-07-02", 9, 0)
		null(t, as("alice"), 11, "2026-07-02", NoteNotRecorded)
	})
	t.Run("a time after the camera stopped being recorded", func(t *testing.T) {
		// Its stay ended on 2026-07-05; the location went on being recorded
		// for another camera.
		r.store.stays[0].ToAt = pgts(time.Date(2026, 7, 5, 0, 0, 0, 0, time.UTC))
		r.store.samples = append(r.store.samples, sample(7, "open-meteo", "model", time.Date(2026, 7, 6, 14, 0, 0, 0, time.UTC),
			func(r *db.ListSiteObservationsBetweenRow) { r.TempF = f32(91) }))
		r.frame(t, 11, "2026-07-06", 9, 0)
		null(t, as("alice"), 11, "2026-07-06", NoteNotRecorded)
		r.store.stays[0].ToAt = pgtype.Timestamptz{}
	})
	t.Run("every source unavailable", func(t *testing.T) {
		day := time.Date(2026, 7, 3, 14, 0, 0, 0, time.UTC)
		for _, src := range []string{"open-meteo", "nws", "goes-glm"} {
			g := sample(7, src, "model", day)
			g.Status, g.Error = "failed", "timeout"
			g.TempF = f32(55) // a gap row has no values; if one did, it must not be shown
			r.store.samples = append(r.store.samples, g)
		}
		r.frame(t, 11, "2026-07-03", 9, 5)
		f := r.list(t, as("alice"), 11, "2026-07-03")
		if len(f) != 1 || f[0].Conditions.v == nil || f[0].ConditionsNote != NoteUnavailable {
			t.Fatalf("frames = %+v", f)
		}
		c := f[0].Conditions.v
		if c.Primary != nil || len(c.Readings) != 0 || c.Lightning != nil || len(c.Unavailable) != 3 ||
			c.Unavailable[0].Reason != "timeout" || c.Unavailable[0].OffsetSeconds != 300 {
			t.Errorf("conditions = %+v", c)
		}
		rec := call(t, r.h, http.MethodGet, "/v1/cameras/11/frames?day=2026-07-03&include=conditions", as("alice"), nil)
		if strings.Contains(rec.Body.String(), "temp_f") || strings.Contains(rec.Body.String(), "55") {
			t.Errorf("a gap row's value was shown: %s", rec.Body.String())
		}
	})
	t.Run("only a reading filled in later", func(t *testing.T) {
		day := time.Date(2026, 7, 4, 14, 0, 0, 0, time.UTC)
		r.store.samples = append(r.store.samples, sample(7, "backfill:open-meteo", "model", day,
			func(r *db.ListSiteObservationsBetweenRow) { r.TempF, r.Backfilled = f32(80), true }))
		r.frame(t, 11, "2026-07-04", 9, 0)
		f := r.list(t, as("alice"), 11, "2026-07-04")
		c := f[0].Conditions.v
		if c == nil || c.Primary != nil || len(c.Readings) != 1 || !c.Readings[0].Backfilled {
			t.Errorf("conditions = %+v", c)
		}
	})
}

// The public catalogue's frame lists never carry conditions, asked or not.
func TestCatalogueFramesNeverCarryConditions(t *testing.T) {
	rig := catalogueRouter(t)
	for _, q := range []string{"?day=2026-07-01", "?day=2026-07-01&include=conditions"} {
		body := string(rig.get(t, "/cameras/louisiana/pier/beach-cam/frames"+q, 200))
		if !strings.Contains(body, `"data"`) || strings.Contains(body, "conditions") {
			t.Errorf("catalogue frames%s: %s", q, body)
		}
	}
	b, _ := json.Marshal(PublicFrame{})
	if strings.Contains(string(b), "conditions") {
		t.Errorf("PublicFrame = %s", b)
	}
}

// A camera photographing every minute: 1,440 frames are linked by the same
// three reads as one frame is, and quickly.
func TestFrameConditionsDayOfMinutes(t *testing.T) {
	r := newCondRig(t)
	const day = "2026-08-10"
	start, _ := time.ParseInLocation("2006-01-02", day, archive.Location)
	for m := 0; m < 1440; m++ {
		r.frame(t, 11, day, m/60, m%60)
	}
	r.store.samples = nil
	for q := -6; q < 100; q++ {
		ts := start.Add(time.Duration(q) * 15 * time.Minute)
		r.store.samples = append(r.store.samples,
			sample(7, "open-meteo", "model", ts, func(r *db.ListSiteObservationsBetweenRow) { r.TempF = f32(80) }),
			sample(7, "goes-glm", "observed", ts, func(r *db.ListSiteObservationsBetweenRow) {
				r.LightningStatus = pgtype.Text{String: "clear", Valid: true}
			}))
		if q%4 == 0 {
			r.store.samples = append(r.store.samples, sample(7, "nws:KMSY", "observed", ts.Add(-7*time.Minute),
				func(r *db.ListSiteObservationsBetweenRow) { r.TempF = f32(79) }))
		}
	}
	// An alert in force all day, as on a stormy day.
	r.store.alertSpans = append(r.store.alertSpans, db.ListSiteAlertsBetweenRow{SublocationID: 7, AlertID: "all-day",
		Event: "Flood Watch", Severity: "Severe", FirstSeenAt: start.Add(-time.Hour), LastSeenAt: start.Add(25 * time.Hour)})
	r.store.condReads = nil
	began := time.Now()
	rec := call(t, r.h, http.MethodGet, "/v1/cameras/11/frames?day="+day+"&include=conditions", as("alice"), nil)
	took := time.Since(began)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	// The size of a day: every distinct reading is sent once, so 1,440
	// frames with two weather sources, lightning and an alert stay under
	// 600 KB (written out on every frame they were over 2 MB).
	const maxDayBytes = 600 << 10
	listed := decode[condFrames](t, rec.Body.Bytes())
	frames := make([]FrameWithConditions, len(listed.Data))
	for i, f := range listed.Data {
		frames[i] = expand(t, listed.Conditions, f)
	}
	inline, _ := json.Marshal(frames)
	t.Logf("1,440 frames with conditions: %d bytes (written out on every frame: %d)", rec.Body.Len(), len(inline))
	if rec.Body.Len() > maxDayBytes {
		t.Errorf("1,440 frames with conditions are %d bytes, over %d", rec.Body.Len(), maxDayBytes)
	}
	if n := len(listed.Conditions.Readings); n > 3*106 {
		t.Errorf("the table holds %d readings for about 200 stored samples: values are repeated", n)
	}
	if len(frames) != 1440 {
		t.Fatalf("%d frames", len(frames))
	}
	for i, f := range frames {
		c := f.Conditions.v
		if c == nil || c.Primary == nil || c.Primary.Source != "open-meteo" || c.Primary.OffsetSeconds != int64(i%15)*60 ||
			len(c.Readings) != 2 || c.Lightning == nil || len(c.Alerts) != 1 {
			t.Fatalf("frame %s: %+v", f.LocalTime, c)
		}
	}
	want := map[string]int{"placements": 1, "observations": 1, "alerts": 1}
	if got := r.store.condReads; len(got) != len(want) || got["placements"] != 1 || got["observations"] != 1 || got["alerts"] != 1 {
		t.Errorf("reads for 1,440 frames = %v, want %v: the lookup must not grow with the frames", got, want)
	}
	// Generous: it takes a few tens of milliseconds, most of it listing the
	// directory and writing the JSON.
	if took > 3*time.Second {
		t.Errorf("1,440 frames with conditions took %s", took)
	}

	// The same day without conditions asks the recorder's tables nothing.
	r.store.condReads = nil
	if rec := call(t, r.h, http.MethodGet, "/v1/cameras/11/frames?day="+day, as("alice"), nil); rec.Code != 200 || strings.Contains(rec.Body.String(), "conditions") {
		t.Errorf("plain list: %d", rec.Code)
	}
	if len(r.store.condReads) != 0 {
		t.Errorf("the plain frame list read %v", r.store.condReads)
	}
}

// On the day the archive's clock is set back, the photo named 01:30 is the
// second 01:30 (07:30 UTC): it is linked to that moment's sample, not to the
// one an hour earlier.
func TestFrameConditionsClocksBack(t *testing.T) {
	r := newCondRig(t)
	for _, hm := range [][2]int{{0, 45}, {1, 30}, {2, 0}} {
		r.frame(t, 11, "2026-11-01", hm[0], hm[1])
	}
	for h := 4; h <= 9; h++ {
		for _, m := range []int{0, 15, 30, 45} {
			ts := time.Date(2026, 11, 1, h, m, 0, 0, time.UTC)
			r.store.samples = append(r.store.samples, sample(7, "open-meteo", "model", ts,
				func(r *db.ListSiteObservationsBetweenRow) { r.TempF = f32(float32(h*100 + m)) }))
		}
	}
	frames := r.list(t, as("alice"), 11, "2026-11-01")
	want := map[string]string{"00:45": "2026-11-01T05:45:00Z", "01:30": "2026-11-01T07:30:00Z", "02:00": "2026-11-01T08:00:00Z"}
	if len(frames) != 3 {
		t.Fatalf("%d frames", len(frames))
	}
	for _, f := range frames {
		c := f.Conditions.v
		if c == nil || c.Primary == nil || c.Primary.ObservedAt.Format(time.RFC3339) != want[f.LocalTime] || c.Primary.OffsetSeconds != 0 {
			t.Errorf("%s: %+v, want the sample of %s", f.LocalTime, c, want[f.LocalTime])
		}
	}
}

// The photo named 01:30 on the clocks-back day may be either pass's: its
// file time says which. taken_at and the moment its conditions are linked by
// are the same value, in the list and for one frame; a name that happens
// once is untouched.
func TestFrameTimesClocksBackByFileTime(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mtime time.Time
		want  string
	}{
		{"written by the first pass", time.Date(2026, 11, 1, 6, 30, 20, 0, time.UTC), "2026-11-01T06:30:00Z"},
		{"replaced by the second pass", time.Date(2026, 11, 1, 7, 30, 20, 0, time.UTC), "2026-11-01T07:30:00Z"},
		{"copied in much later", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), "2026-11-01T07:30:00Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCondRig(t)
			for _, hm := range [][2]int{{0, 45}, {1, 30}, {2, 0}} {
				r.frame(t, 11, "2026-11-01", hm[0], hm[1])
			}
			file, err := r.snaps.Resolve(archive.KeyOf(11, r.store.camera(11).AccountID), "2026-11-01", "0130.jpg")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(file, tc.mtime, tc.mtime); err != nil {
				t.Fatal(err)
			}
			for h := 4; h <= 9; h++ {
				for _, m := range []int{0, 15, 30, 45} {
					ts := time.Date(2026, 11, 1, h, m, 0, 0, time.UTC)
					r.store.samples = append(r.store.samples, sample(7, "open-meteo", "model", ts,
						func(r *db.ListSiteObservationsBetweenRow) { r.TempF = f32(float32(h*100 + m)) }))
				}
			}
			want := map[string]string{"00:45": "2026-11-01T05:45:00Z", "01:30": tc.want, "02:00": "2026-11-01T08:00:00Z"}
			check := func(where string, f FrameWithConditions) {
				t.Helper()
				c := f.Conditions.v
				if got := f.TakenAt.Format(time.RFC3339); got != want[f.LocalTime] {
					t.Errorf("%s %s: taken_at %s, want %s", where, f.LocalTime, got, want[f.LocalTime])
				}
				if c == nil || c.Primary == nil || !c.Primary.ObservedAt.Equal(f.TakenAt) || c.Primary.OffsetSeconds != 0 {
					t.Errorf("%s %s: linked to %+v, want the sample of taken_at %s", where, f.LocalTime, c, f.TakenAt)
				}
			}
			frames := r.list(t, as("alice"), 11, "2026-11-01")
			if len(frames) != 3 {
				t.Fatalf("%d frames", len(frames))
			}
			for _, f := range frames {
				check("list", f)
			}
			for _, name := range []string{"0045", "0130", "0200"} {
				rec := call(t, r.h, http.MethodGet, "/v1/cameras/11/frames/2026-11-01/"+name+".jpg/conditions", as("alice"), nil)
				if rec.Code != 200 {
					t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
				}
				check("one frame", decode[FrameWithConditions](t, rec.Body.Bytes()))
			}
			// The plain list gives the same taken_at.
			plain := decode[condFrames](t, call(t, r.h, http.MethodGet, "/v1/cameras/11/frames?day=2026-11-01", as("alice"), nil).Body.Bytes())
			for _, f := range plain.Data {
				if got := f.TakenAt.Format(time.RFC3339); got != want[f.LocalTime] {
					t.Errorf("plain list %s: taken_at %s, want %s", f.LocalTime, got, want[f.LocalTime])
				}
			}
		})
	}
}

// Both operations are in the document, with the scope, and conditions is
// documented as an object or null.
func TestFrameConditionsInSpec(t *testing.T) {
	r := newCondRig(t)
	rec := call(t, r.h, http.MethodGet, "/v1/openapi.json", nil, nil)
	if rec.Code != 200 {
		t.Fatalf("openapi: %d", rec.Code)
	}
	doc := rec.Body.String()
	for _, want := range []string{`"get-camera-frame-conditions"`, `"/cameras/{camera_id}/frames/{day}/{file}/conditions"`, `"conditions_note"`, `"offset_seconds"`} {
		if !strings.Contains(doc, want) {
			t.Errorf("the document lacks %s", want)
		}
	}
	op := r.api.OpenAPI().Paths["/cameras/{camera_id}/frames/{day}/{file}/conditions"].Get
	if len(op.Security) != 1 || !slices.Contains(op.Security[0]["token"], scopeReadArchive) && !strings.Contains(fmt.Sprint(op.Security), scopeReadArchive) {
		t.Errorf("security = %v", op.Security)
	}
}
