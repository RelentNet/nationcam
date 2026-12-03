package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/dewarp"
	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// Dewarp profiles as data: the admin CRUD, the public list the player reads,
// import validation, the delete guard, and stills following a stored profile.

// fakeProfileStore is dewarp_profiles plus the one thing it needs to know
// about videos: which profile each camera's projection names.
type fakeProfileStore struct {
	rows    map[string]db.DewarpProfile
	cameras map[int32]string // video id → profile slug
	listErr error
}

func newFakeProfileStore() *fakeProfileStore {
	s := &fakeProfileStore{rows: map[string]db.DewarpProfile{}, cameras: map[int32]string{}}
	for _, p := range dewarp.Builtins() { // what schema.sql seeds
		s.rows[p.Slug] = db.DewarpProfile(rowOf(p))
	}
	return s
}

func rowOf(p dewarp.Profile) db.DewarpProfile {
	c := createParams(p)
	return db.DewarpProfile{
		Slug: c.Slug, Label: c.Label, Sensors: c.Sensors, PanelAspect: c.PanelAspect,
		Spacing: c.Spacing, Focal: c.Focal, K1: c.K1, K2: c.K2, SensorPitch: c.SensorPitch,
		CenterY: c.CenterY, Blend: c.Blend, Hfov: c.Hfov, Vfov: c.Vfov, Vshift: c.Vshift,
	}
}

func (f *fakeProfileStore) ListDewarpProfiles(context.Context) ([]db.DewarpProfile, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := make([]db.DewarpProfile, 0, len(f.rows))
	for _, r := range f.rows {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out, nil
}

func (f *fakeProfileStore) CreateDewarpProfile(_ context.Context, arg db.CreateDewarpProfileParams) (db.DewarpProfile, error) {
	if _, ok := f.rows[arg.Slug]; ok {
		return db.DewarpProfile{}, pgx.ErrNoRows // ON CONFLICT DO NOTHING
	}
	row := rowOf(profileFromRow(db.DewarpProfile{
		Slug: arg.Slug, Label: arg.Label, Sensors: arg.Sensors, PanelAspect: arg.PanelAspect,
		Spacing: arg.Spacing, Focal: arg.Focal, K1: arg.K1, K2: arg.K2, SensorPitch: arg.SensorPitch,
		CenterY: arg.CenterY, Blend: arg.Blend, Hfov: arg.Hfov, Vfov: arg.Vfov, Vshift: arg.Vshift,
	}))
	f.rows[arg.Slug] = row
	return row, nil
}

func (f *fakeProfileStore) UpdateDewarpProfile(ctx context.Context, arg db.UpdateDewarpProfileParams) (db.DewarpProfile, error) {
	if _, ok := f.rows[arg.Slug]; !ok {
		return db.DewarpProfile{}, pgx.ErrNoRows
	}
	delete(f.rows, arg.Slug)
	return f.CreateDewarpProfile(ctx, db.CreateDewarpProfileParams(arg))
}

func (f *fakeProfileStore) DeleteDewarpProfile(ctx context.Context, slug string) (int64, error) {
	if _, ok := f.rows[slug]; !ok {
		return 0, nil
	}
	if n, _ := f.CountVideosUsingDewarpProfile(ctx, slug); n > 0 {
		return 0, nil
	}
	delete(f.rows, slug)
	return 1, nil
}

func (f *fakeProfileStore) CountVideosUsingDewarpProfile(_ context.Context, slug string) (int64, error) {
	var n int64
	for _, s := range f.cameras {
		if s == slug {
			n++
		}
	}
	return n, nil
}

func (f *fakeProfileStore) CountVideosByDewarpProfile(context.Context) ([]db.CountVideosByDewarpProfileRow, error) {
	counts := map[string]int64{}
	for _, s := range f.cameras {
		counts[s]++
	}
	var out []db.CountVideosByDewarpProfileRow
	for s, n := range counts {
		out = append(out, db.CountVideosByDewarpProfileRow{Slug: s, Cameras: n})
	}
	return out, nil
}

const acmeProfile = `{"slug":"acme-quad","label":"Acme Quad","sensors":4,"panel_aspect":1.5,"spacing":40,"focal":1,"k1":0,"k2":0,"sensor_pitch":0,"center_y":0.5,"blend":0,"hfov":160,"vfov":80,"vshift":0}`

type profilesBody struct {
	Profiles []struct {
		dewarp.Profile
		Builtin bool `json:"builtin"`
		Stored  bool `json:"stored"`
	} `json:"profiles"`
}

func profileRouter(store dewarpProfileStore, t *testing.T) (*chi.Mux, func(ctx context.Context, method, target, body string) *httptest.ResponseRecorder) {
	c := newTestCache(t)
	r := chi.NewRouter()
	// Mounted as in router.go.
	r.Get("/dewarp-profiles", ListDewarpProfiles(store, c))
	r.With(mw.RequireAdmin).Get("/dewarp-profiles/usage", DewarpProfileUsage(store))
	r.With(mw.RequireAdmin).Post("/dewarp-profiles", CreateDewarpProfile(store, c))
	r.With(mw.RequireAdmin).Put("/dewarp-profiles/{slug}", UpdateDewarpProfile(store, c))
	r.With(mw.RequireAdmin).Delete("/dewarp-profiles/{slug}", DeleteDewarpProfile(store, c))
	r.With(mw.RequireAdmin).Put("/videos/{id}/projection", SetVideoProjection(fakeProjectionStore{videos: map[int32]json.RawMessage{1: nil}, writes: new(int)}, c))
	do := func(ctx context.Context, method, target, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(method, target, strings.NewReader(body)).WithContext(ctx))
		return rec
	}
	return r, do
}

func listProfiles(t *testing.T, do func(context.Context, string, string, string) *httptest.ResponseRecorder) (profilesBody, *httptest.ResponseRecorder) {
	t.Helper()
	rec := do(context.Background(), http.MethodGet, "/dewarp-profiles", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /dewarp-profiles = %d %s", rec.Code, rec.Body)
	}
	var body profilesBody
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		t.Fatalf("decode list: %v\n%s", err, rec.Body)
	}
	return body, rec
}

func TestDewarpProfileCRUD(t *testing.T) {
	t.Cleanup(func() { dewarp.SetProfiles(nil) })
	store := newFakeProfileStore()
	_, do := profileRouter(store, t)
	admin, anon := as("staff", "admin"), context.Background()

	// The public list needs no sign-in and carries the seeded profile whole.
	body, rec := listProfiles(t, do)
	if len(body.Profiles) != 1 || body.Profiles[0].Profile != dewarp.Builtins()[0] || !body.Profiles[0].Builtin || !body.Profiles[0].Stored {
		t.Fatalf("list = %s", rec.Body)
	}
	if rec.Header().Get("X-Cache") != "MISS" {
		t.Errorf("first list X-Cache = %q", rec.Header().Get("X-Cache"))
	}
	if _, rec := listProfiles(t, do); rec.Header().Get("X-Cache") != "HIT" {
		t.Errorf("second list X-Cache = %q, want HIT", rec.Header().Get("X-Cache"))
	}

	// Writes are admin only.
	for _, c := range []struct{ method, target string }{
		{http.MethodPost, "/dewarp-profiles"},
		{http.MethodPut, "/dewarp-profiles/acme-quad"},
		{http.MethodDelete, "/dewarp-profiles/axis-p3807-pve"},
		{http.MethodGet, "/dewarp-profiles/usage"},
	} {
		for who, ctx := range map[string]context.Context{"anonymous": anon, "non-admin": as("member", "")} {
			if rec := do(ctx, c.method, c.target, acmeProfile); rec.Code != http.StatusForbidden {
				t.Errorf("%s %s %s = %d, want 403", who, c.method, c.target, rec.Code)
			}
		}
	}
	if len(store.rows) != 1 {
		t.Fatalf("a refused write changed the table: %v", store.rows)
	}

	// A camera cannot name a profile that is not stored yet.
	if rec := do(admin, http.MethodPut, "/videos/1/projection", `{"projection":{"profile":"acme-quad"}}`); rec.Code != http.StatusBadRequest {
		t.Errorf("projection with an unknown profile = %d %s", rec.Code, rec.Body)
	}

	// Create (this is also what importing a file does).
	rec = do(admin, http.MethodPost, "/dewarp-profiles", acmeProfile)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"slug":"acme-quad"`) || !strings.Contains(rec.Body.String(), `"stored":true`) {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	// The cached list was dropped, and the camera can use the profile at once.
	body, rec = listProfiles(t, do)
	if len(body.Profiles) != 2 || body.Profiles[0].Slug != "acme-quad" || body.Profiles[0].Builtin || rec.Header().Get("X-Cache") != "MISS" {
		t.Errorf("list after create = %s (X-Cache %s)", rec.Body, rec.Header().Get("X-Cache"))
	}
	if rec := do(admin, http.MethodPut, "/videos/1/projection", `{"projection":{"profile":"acme-quad","tilt":5}}`); rec.Code != http.StatusOK {
		t.Errorf("projection with the new profile = %d %s", rec.Code, rec.Body)
	}
	// The same slug again is a conflict, not an overwrite.
	if rec := do(admin, http.MethodPost, "/dewarp-profiles", strings.Replace(acmeProfile, `"focal":1`, `"focal":2`, 1)); rec.Code != http.StatusConflict {
		t.Errorf("duplicate create = %d %s, want 409", rec.Code, rec.Body)
	}
	if store.rows["acme-quad"].Focal != 1 {
		t.Error("a duplicate create overwrote the profile")
	}

	// Invalid bodies: the same rules as dewarp.ParseProfile, for create and update.
	for name, bad := range map[string]string{
		"unknown field": strings.Replace(acmeProfile, `"k1":0`, `"k1":0,"tilt":4`, 1),
		"out of range":  strings.Replace(acmeProfile, `"focal":1`, `"focal":9`, 1),
		"missing field": strings.Replace(acmeProfile, `"k2":0,`, ``, 1),
		"bad slug":      strings.Replace(acmeProfile, `acme-quad`, `Acme Quad`, 1),
		"not JSON":      `nope`,
		"too large":     `{"slug":"` + strings.Repeat("a", maxProfileBody) + `"}`,
	} {
		if rec := do(admin, http.MethodPost, "/dewarp-profiles", bad); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "profile") {
			t.Errorf("create with %s = %d %s, want 400", name, rec.Code, rec.Body)
		}
		if name == "bad slug" {
			continue
		}
		if rec := do(admin, http.MethodPut, "/dewarp-profiles/acme-quad", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("update with %s = %d %s, want 400", name, rec.Code, rec.Body)
		}
	}

	// Update: every number is replaced; the slug cannot change.
	edited := strings.Replace(strings.Replace(acmeProfile, `"focal":1`, `"focal":1.25`, 1), `Acme Quad`, `Acme Quad v2`, 1)
	if rec := do(admin, http.MethodPut, "/dewarp-profiles/acme-quad", edited); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"focal":1.25`) {
		t.Fatalf("update = %d %s", rec.Code, rec.Body)
	}
	if p, _ := dewarp.LookupProfile("acme-quad"); p.Focal != 1.25 || p.Label != "Acme Quad v2" {
		t.Errorf("active profile after update = %+v", p)
	}
	if rec := do(admin, http.MethodPut, "/dewarp-profiles/other", edited); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "cannot be changed") {
		t.Errorf("update with a different slug = %d %s", rec.Code, rec.Body)
	}
	if rec := do(admin, http.MethodPut, "/dewarp-profiles/ghost", strings.Replace(acmeProfile, "acme-quad", "ghost", 1)); rec.Code != http.StatusNotFound {
		t.Errorf("update of a missing profile = %d %s, want 404", rec.Code, rec.Body)
	}

	// Usage and the delete guard.
	store.cameras[1], store.cameras[2], store.cameras[3] = "acme-quad", "acme-quad", "axis-p3807-pve"
	rec = do(admin, http.MethodGet, "/dewarp-profiles/usage", "")
	var usage struct {
		Usage map[string]int64 `json:"usage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &usage); err != nil || usage.Usage["acme-quad"] != 2 || usage.Usage["axis-p3807-pve"] != 1 {
		t.Errorf("usage = %d %s", rec.Code, rec.Body)
	}
	rec = do(admin, http.MethodDelete, "/dewarp-profiles/acme-quad", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "2 cameras use this profile") || !strings.Contains(rec.Body.String(), `"cameras":2`) {
		t.Errorf("delete of a profile in use = %d %s, want 409", rec.Code, rec.Body)
	}
	if _, ok := store.rows["acme-quad"]; !ok {
		t.Fatal("a profile in use was deleted")
	}
	if rec := do(admin, http.MethodDelete, "/dewarp-profiles/axis-p3807-pve", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "1 camera uses this profile") {
		t.Errorf("delete of the built-in in use = %d %s, want 409", rec.Code, rec.Body)
	}
	delete(store.cameras, 1)
	delete(store.cameras, 2)
	if rec := do(admin, http.MethodDelete, "/dewarp-profiles/acme-quad", ""); rec.Code != http.StatusOK {
		t.Errorf("delete = %d %s", rec.Code, rec.Body)
	}
	if _, ok := dewarp.LookupProfile("acme-quad"); ok {
		t.Error("a deleted profile is still active")
	}
	if rec := do(admin, http.MethodDelete, "/dewarp-profiles/acme-quad", ""); rec.Code != http.StatusNotFound {
		t.Errorf("second delete = %d, want 404", rec.Code)
	}
}

// The built-in profile survives everything that can happen to its row.
func TestDewarpProfileBuiltinFallback(t *testing.T) {
	t.Cleanup(func() { dewarp.SetProfiles(nil) })
	store := newFakeProfileStore()
	_, do := profileRouter(store, t)
	admin := as("staff", "admin")
	builtin := dewarp.Builtins()[0]

	// An admin's edit of the seeded row is what cameras get.
	editedJSON, _ := json.Marshal(func() dewarp.Profile { p := builtin; p.Focal = 1.3; return p }())
	if rec := do(admin, http.MethodPut, "/dewarp-profiles/axis-p3807-pve", string(editedJSON)); rec.Code != http.StatusOK {
		t.Fatalf("edit built-in = %d %s", rec.Code, rec.Body)
	}
	if p, _ := dewarp.LookupProfile(builtin.Slug); p.Focal != 1.3 {
		t.Errorf("active built-in after edit = %+v", p)
	}

	// Row deleted (no camera uses it): the compiled-in numbers are back, and
	// the list still offers the profile, marked as not stored.
	if rec := do(admin, http.MethodDelete, "/dewarp-profiles/axis-p3807-pve", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"builtin":true`) {
		t.Fatalf("delete built-in row = %d %s", rec.Code, rec.Body)
	}
	body, rec := listProfiles(t, do)
	if len(body.Profiles) != 1 || body.Profiles[0].Profile != builtin || !body.Profiles[0].Builtin || body.Profiles[0].Stored {
		t.Errorf("list with an empty table = %s", rec.Body)
	}
	if _, err := dewarp.Parse([]byte(testProjection)); err != nil {
		t.Errorf("projection on the built-in with an empty table: %v", err)
	}
	// Saving it again stores it (PUT on a built-in that has no row).
	if rec := do(admin, http.MethodPut, "/dewarp-profiles/axis-p3807-pve", string(editedJSON)); rec.Code != http.StatusOK || store.rows[builtin.Slug].Focal != 1.3 {
		t.Errorf("re-store built-in = %d %s", rec.Code, rec.Body)
	}

	// Database down: the list answers with what is loaded, and does not cache it.
	store.listErr = errors.New("db down")
	if rec := do(admin, http.MethodPost, "/dewarp-profiles", acmeProfile); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body) // also flushes the cached list
	}
	body, rec = listProfiles(t, do)
	if len(body.Profiles) != 1 || body.Profiles[0].Focal != 1.3 || rec.Header().Get("X-Cache") != "MISS" {
		t.Errorf("list with the database down = %s", rec.Body)
	}
	store.listErr = nil
	if body, rec := listProfiles(t, do); len(body.Profiles) != 2 || rec.Header().Get("X-Cache") != "MISS" {
		t.Errorf("list after the database is back = %s (X-Cache %s); the degraded answer must not have been cached", rec.Body, rec.Header().Get("X-Cache"))
	}
}

// A still follows the stored profile: same camera projection, different
// profile numbers, different picture; and a camera whose profile is gone is
// served as the camera sent it.
func TestStillsFollowStoredProfile(t *testing.T) {
	t.Cleanup(func() { dewarp.SetProfiles(nil) })
	src := image.NewRGBA(image.Rect(0, 0, 360, 160))
	for y := 0; y < 160; y++ {
		for x := 0; x < 360; x++ {
			i := src.PixOffset(x, y)
			src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = uint8(x*255/359), uint8(y*255/159), uint8((x*7+y*3)%256), 255
		}
	}
	raw := []byte(`{"profile":"axis-p3807-pve"}`)
	base := dewarpStill(src, raw)
	if base == image.Image(src) {
		t.Fatal("the built-in profile did not dewarp")
	}

	store := newFakeProfileStore()
	edited := dewarp.Builtins()[0]
	edited.HFov, edited.VFov, edited.Focal = 120, 60, 1.3
	store.rows[edited.Slug] = rowOf(edited)
	if _, err := SyncDewarpProfiles(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	got := dewarpStill(src, raw)
	p, _ := dewarp.Parse(raw)
	want, _ := p.ParamsFor(edited)
	if !imagesEqual(got, dewarp.Remap(src, want)) {
		t.Error("the still was not dewarped with the stored profile's numbers")
	}
	if imagesEqual(got, base) {
		t.Error("editing the profile did not change the still")
	}

	// A profile that only exists in the table.
	acme, _ := dewarp.ParseProfile([]byte(acmeProfile))
	store.rows[acme.Slug] = rowOf(acme)
	if _, err := SyncDewarpProfiles(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	acmeRaw := []byte(`{"profile":"acme-quad"}`)
	if dewarpStill(src, acmeRaw) == image.Image(src) {
		t.Error("a stored profile did not dewarp")
	}
	delete(store.rows, acme.Slug)
	if _, err := SyncDewarpProfiles(context.Background(), store); err != nil {
		t.Fatal(err)
	}
	if dewarpStill(src, acmeRaw) != image.Image(src) {
		t.Error("a camera whose profile is gone must be served as sent")
	}
	// No projection: untouched, whatever the table holds.
	if dewarpStill(src, nil) != image.Image(src) {
		t.Error("a camera with no projection was changed")
	}
}

func imagesEqual(a, b image.Image) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			ar, ag, ab, aa := a.At(x, y).RGBA()
			br, bg, bb, ba := b.At(x, y).RGBA()
			if ar != br || ag != bg || ab != bb || aa != ba {
				return false
			}
		}
	}
	return true
}
