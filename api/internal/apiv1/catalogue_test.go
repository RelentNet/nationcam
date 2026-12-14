package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// ── The catalogue in the fake store ──────────────────────────────────

// fakeCatalogue is the public half of the database. Rows are kept with what
// decides whether they are public, and every query applies the same rule the
// SQL does, so a test can seed a private or pending row and see it stay out.
type fakeCatalogue struct {
	states   []db.ListStatesRow
	locs     []fakeLoc
	cams     []fakeCam
	posts    []db.Post // any status
	events   []db.ListUpcomingEventsRow
	adEvents []db.RecordAdEventParams
	forms    []db.CreateSubmissionParams
	reads    int // camera lookups by slug
}

type fakeLoc struct {
	row                db.ListPublicLocationsV1Row
	status, visibility string
}

type fakeCam struct {
	row                db.GetVideoBySlugRow
	account            int32 // the account it belongs to; 0 for none
	visibility         string
	locStatus, locVisi string // of its location; "" when it has none
}

func (c fakeCam) public() bool {
	if c.row.Status != "active" && c.row.Status != "paused" {
		return false
	}
	if c.visibility != "public" {
		return false
	}
	return c.row.SublocationID == nil || (c.locStatus == "approved" && c.locVisi == "public")
}

func (f *fakeStore) ListStates(context.Context) ([]db.ListStatesRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]db.ListStatesRow{}, f.cat.states...), nil
}

func (f *fakeStore) GetStateBySlug(_ context.Context, slug string) (db.GetStateBySlugRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.cat.states {
		if s.Slug == slug {
			return db.GetStateBySlugRow(s), nil
		}
	}
	return db.GetStateBySlugRow{}, pgx.ErrNoRows
}

func (f *fakeStore) ListPublicLocationsV1(_ context.Context, arg db.ListPublicLocationsV1Params) ([]db.ListPublicLocationsV1Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []db.ListPublicLocationsV1Row{}
	for _, l := range f.cat.locs {
		switch {
		case l.status != "approved" || l.visibility != "public":
		case arg.StateID != nil && l.row.StateID != *arg.StateID:
		case arg.Slug.Valid && l.row.Slug != arg.Slug.String:
		default:
			rows = append(rows, l.row)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows, nil
}

func (f *fakeStore) ListPublicCamerasV1(_ context.Context, arg db.ListPublicCamerasV1Params) ([]db.ListPublicCamerasV1Row, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []db.ListPublicCamerasV1Row{}
	for _, c := range f.cat.cams {
		switch {
		case !c.public():
		case arg.StateID != nil && c.row.StateID != *arg.StateID:
		case arg.LocationID != nil && (c.row.SublocationID == nil || *c.row.SublocationID != *arg.LocationID):
		default:
			rows = append(rows, db.ListPublicCamerasV1Row(c.row))
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch {
		case arg.Sort == "popular" && a.ViewCount != b.ViewCount:
			return a.ViewCount > b.ViewCount
		case arg.Sort == "newest" && !a.CreatedAt.Equal(b.CreatedAt):
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.Title < b.Title
	})
	if int(arg.RowOffset) >= len(rows) {
		return []db.ListPublicCamerasV1Row{}, nil
	}
	rows = rows[arg.RowOffset:]
	if len(rows) > int(arg.RowLimit) {
		rows = rows[:arg.RowLimit]
	}
	return rows, nil
}

func (f *fakeStore) GetVideoBySlug(_ context.Context, arg db.GetVideoBySlugParams) (db.GetVideoBySlugRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cat.reads++
	for _, c := range f.cat.cams {
		if c.public() && c.row.StateSlug == arg.StateSlug && c.row.SublocationSlug == arg.SublocationSlug && c.row.Slug == arg.Slug {
			return c.row, nil
		}
	}
	return db.GetVideoBySlugRow{}, pgx.ErrNoRows
}

// GetVideoArchiveOwner answers for the catalogue's cameras first, then the
// account ones.
func (f *fakeStore) GetVideoArchiveOwner(_ context.Context, id int32) (db.GetVideoArchiveOwnerRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.cat.cams {
		if c.row.VideoID == id {
			row := db.GetVideoArchiveOwnerRow{Private: c.visibility == "private" || c.locVisi == "private"}
			if c.account != 0 {
				a := c.account
				row.AccountID = &a
			}
			return row, nil
		}
	}
	if c := f.camera(id); c != nil {
		return db.GetVideoArchiveOwnerRow{Private: c.Visibility == "private" || c.SublocationVisibility == "private", AccountID: c.AccountID}, nil
	}
	return db.GetVideoArchiveOwnerRow{}, pgx.ErrNoRows
}

func (f *fakeStore) ListRelatedVideos(_ context.Context, arg db.ListRelatedVideosParams) ([]db.ListRelatedVideosRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []db.ListRelatedVideosRow{}
	for _, c := range f.cat.cams {
		r := c.row
		if !c.public() || r.VideoID == arg.VideoID || r.StateID != arg.StateID {
			continue
		}
		rows = append(rows, db.ListRelatedVideosRow{
			VideoID: r.VideoID, Title: r.Title, Src: r.Src, Type: r.Type, Slug: r.Slug, StateID: r.StateID,
			SublocationID: r.SublocationID, Status: r.Status, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			StateName: r.StateName, StateSlug: r.StateSlug, SublocationName: r.SublocationName, SublocationSlug: r.SublocationSlug,
		})
	}
	return rows, nil
}

func (f *fakeStore) published(keep func(db.Post) bool, limit int32) []db.Post {
	f.mu.Lock()
	defer f.mu.Unlock()
	rows := []db.Post{}
	for _, p := range f.cat.posts {
		if p.Status == "published" && keep(p) {
			rows = append(rows, p)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].PublishedAt.Time.After(rows[j].PublishedAt.Time) })
	if len(rows) > int(limit) {
		rows = rows[:limit]
	}
	return rows
}

func linkedRow(p db.Post) db.ListPublishedPostsRow {
	r := db.ListPublishedPostsRow{
		PostID: p.PostID, Title: p.Title, Slug: p.Slug, BodyMd: p.BodyMd, StateID: p.StateID, SublocationID: p.SublocationID,
		VideoID: p.VideoID, Status: p.Status, PublishedAt: p.PublishedAt, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	if p.StateID != nil {
		r.StateName, r.StateSlug = "Louisiana", "louisiana"
	}
	return r
}

func (f *fakeStore) ListPublishedPosts(_ context.Context, arg db.ListPublishedPostsParams) ([]db.ListPublishedPostsRow, error) {
	all := f.published(func(db.Post) bool { return true }, 1<<30)
	out := []db.ListPublishedPostsRow{}
	for i, p := range all {
		if i >= int(arg.Offset) && len(out) < int(arg.Limit) {
			out = append(out, linkedRow(p))
		}
	}
	return out, nil
}

func (f *fakeStore) GetPublishedPostBySlug(_ context.Context, slug string) (db.GetPublishedPostBySlugRow, error) {
	rows := f.published(func(p db.Post) bool { return p.Slug == slug }, 1)
	if len(rows) == 0 {
		return db.GetPublishedPostBySlugRow{}, pgx.ErrNoRows
	}
	return db.GetPublishedPostBySlugRow(linkedRow(rows[0])), nil
}

func same(a *int32, b *int32) bool { return a != nil && b != nil && *a == *b }

func (f *fakeStore) ListPublishedPostsByState(_ context.Context, arg db.ListPublishedPostsByStateParams) ([]db.Post, error) {
	return f.published(func(p db.Post) bool { return same(p.StateID, arg.StateID) }, arg.Limit), nil
}

func (f *fakeStore) ListPublishedPostsBySublocation(_ context.Context, arg db.ListPublishedPostsBySublocationParams) ([]db.Post, error) {
	return f.published(func(p db.Post) bool { return same(p.SublocationID, arg.SublocationID) }, arg.Limit), nil
}

func (f *fakeStore) ListPublishedPostsByVideo(_ context.Context, arg db.ListPublishedPostsByVideoParams) ([]db.Post, error) {
	return f.published(func(p db.Post) bool { return same(p.VideoID, arg.VideoID) }, arg.Limit), nil
}

func (f *fakeStore) ListUpcomingEvents(context.Context) ([]db.ListUpcomingEventsRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]db.ListUpcomingEventsRow{}, f.cat.events...), nil
}

func (f *fakeStore) ListUpcomingEventsBySublocation(_ context.Context, arg db.ListUpcomingEventsBySublocationParams) ([]db.ListUpcomingEventsBySublocationRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []db.ListUpcomingEventsBySublocationRow{}
	for _, e := range f.cat.events {
		if e.SublocationID == arg.SublocationID && len(out) < int(arg.Limit) {
			out = append(out, db.ListUpcomingEventsBySublocationRow(e))
		}
	}
	return out, nil
}

func (f *fakeStore) ListUpcomingEventsByVideo(_ context.Context, arg db.ListUpcomingEventsByVideoParams) ([]db.ListUpcomingEventsByVideoRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []db.ListUpcomingEventsByVideoRow{}
	for _, e := range f.cat.events {
		if same(e.VideoID, arg.VideoID) && len(out) < int(arg.Limit) {
			out = append(out, db.ListUpcomingEventsByVideoRow(e))
		}
	}
	return out, nil
}

// RecordAdEvent fails the foreign key for an ad id of 900 or more, as the
// database does for an ad that does not exist.
func (f *fakeStore) RecordAdEvent(_ context.Context, arg db.RecordAdEventParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if arg.AdID >= 900 {
		return &pgconn.PgError{Code: "23503"}
	}
	f.cat.adEvents = append(f.cat.adEvents, arg)
	return nil
}

func (f *fakeStore) CreateSubmission(_ context.Context, arg db.CreateSubmissionParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cat.forms = append(f.cat.forms, arg)
	return nil
}

// ── Seed ─────────────────────────────────────────────────────────────

func pubCam(id int32, title, status string, loc *fakeLoc, mut ...func(*fakeCam)) fakeCam {
	c := fakeCam{visibility: "public", row: db.GetVideoBySlugRow{
		VideoID: id, Title: title, Slug: strings.ToLower(strings.ReplaceAll(title, " ", "-")),
		Src: internalSrc, Type: "application/x-mpegURL", Status: status,
		StateID: 5, StateName: "Louisiana", StateSlug: "louisiana",
		CreatedAt: time.Date(2026, 11, int(id), 9, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
	}}
	if loc != nil {
		id := loc.row.SublocationID
		c.row.SublocationID, c.row.SublocationName, c.row.SublocationSlug = &id, loc.row.Name, loc.row.Slug
		c.locStatus, c.locVisi = loc.status, loc.visibility
	}
	for _, m := range mut {
		m(&c)
	}
	return c
}

// seedCatalogue: Louisiana has one public location (the pier, cameras 1-3
// public, 4 pending, 5 private), one private location (the yard, camera 6),
// and one still in review (the dock, camera 7). Camera 8 is public with no
// location and not on the streaming server.
func seedCatalogue(f *fakeStore) {
	loc := func(id int32, name, status, visibility string) fakeLoc {
		return fakeLoc{status: status, visibility: visibility, row: db.ListPublicLocationsV1Row{
			SublocationID: id, Name: name, Slug: strings.ToLower(name), StateID: 5, StateName: "Louisiana", StateSlug: "louisiana",
			HeroUrl: "/api/uploads/" + strings.ToLower(name) + ".jpg", HeroKind: "image",
			CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), UpdatedAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		}}
	}
	pier, yard, dock := loc(1, "Pier", "approved", "public"), loc(2, "Yard", "approved", "private"), loc(3, "Dock", "pending", "public")
	pier.row.Lat, pier.row.Lng = pgtype.Float8{Float64: 29.2, Valid: true}, pgtype.Float8{Float64: -90, Valid: true}
	pier.row.HostName, pier.row.StateTourismName = "Pier Co", "Visit Louisiana"
	pier.row.FirstCameraID, pier.row.FirstSrc, pier.row.CameraCount = 1, internalSrc, 2
	f.cat.locs = []fakeLoc{pier, yard, dock}
	f.cat.states = []db.ListStatesRow{
		{StateID: 5, Name: "Louisiana", Slug: "louisiana", HeroUrl: "/videos/la.mp4", HeroKind: "video", VideoCount: 3},
		{StateID: 6, Name: "Texas", Slug: "texas", Upcoming: true},
	}
	f.cat.cams = []fakeCam{
		pubCam(1, "Beach Cam", "active", &pier, func(c *fakeCam) {
			c.row.ViewCount = 10
			c.row.Projection = json.RawMessage(`{"profile":"axis-p3807-pve"}`)
		}),
		pubCam(2, "Arcade", "paused", &pier, func(c *fakeCam) { c.row.ViewCount = 50 }),
		pubCam(3, "Crab Shack", "active", &pier),
		pubCam(4, "Pending Cam", "pending", &pier),
		pubCam(5, "Private Cam", "active", &pier, func(c *fakeCam) { c.visibility = "private" }),
		pubCam(6, "Yard Cam", "active", &yard),
		pubCam(7, "Dock Cam", "active", &dock),
		pubCam(8, "Zoo", "active", nil, func(c *fakeCam) { c.row.Src = "https://elsewhere.example/zoo.m3u8" }),
	}
}

func testPoster(id int32, src, _ string) string {
	if strings.Contains(src, "restreamer.internal") {
		return fmt.Sprintf("/api/hls/%d/poster.jpg", id)
	}
	return ""
}

// memCache is Redis in memory.
type memCache struct {
	mu   sync.Mutex
	m    map[string]string
	sets int
}

func (c *memCache) Get(_ context.Context, key string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[key], nil
}

func (c *memCache) Set(_ context.Context, key, value string, _ time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[key] = value
	c.sets++
	return nil
}

const testSiteKey = "0123456789abcdef0123456789abcdef"

func site(visitor ...string) map[string]string {
	h := map[string]string{"Authorization": "Bearer nc_site_" + testSiteKey}
	if len(visitor) > 0 {
		h["X-Site-Visitor"] = visitor[0]
	}
	return h
}

type catalogueRig struct {
	h     http.Handler
	store *fakeStore
	views []string
	feed  func(feed, slug string) (int, []byte)
}

func catalogueRouter(t *testing.T, mut ...func(*Deps)) *catalogueRig {
	t.Helper()
	rig := &catalogueRig{store: newFakeStore()}
	seedCatalogue(rig.store)
	seedCameras(rig.store)
	d := Deps{
		Store: rig.store, PlaybackURL: testPlaybackURL, PosterURL: testPoster, SiteKey: testSiteKey,
		RecordView: func(_ context.Context, s, l, c string) { rig.views = append(rig.views, s+"/"+l+"/"+c) },
		LocationFeed: func(_ context.Context, feed, slug string) (int, []byte) {
			if rig.feed != nil {
				return rig.feed(feed, slug)
			}
			return http.StatusNotFound, nil
		},
	}
	for _, m := range mut {
		m(&d)
	}
	rig.h = routerFor(t, d)
	return rig
}

func (r *catalogueRig) get(t *testing.T, path string, want int) []byte {
	t.Helper()
	rec := call(t, r.h, http.MethodGet, "/v1/catalogue"+path, site(), nil)
	if rec.Code != want {
		t.Fatalf("GET %s: %d, want %d: %s", path, rec.Code, want, rec.Body.String())
	}
	if want >= 400 {
		decodeError(t, rec)
	}
	return rec.Body.Bytes()
}

// ── The website's credential ─────────────────────────────────────────

func TestSiteCredential(t *testing.T) {
	rig := catalogueRouter(t)
	h := rig.h

	// It reaches the catalogue and says what it is.
	if rec := call(t, h, http.MethodGet, "/v1/catalogue/states", site(), nil); rec.Code != 200 {
		t.Fatalf("catalogue with the site credential: %d %s", rec.Code, rec.Body.String())
	}
	rec := call(t, h, http.MethodGet, "/v1/credential", site(), nil)
	cred := decode[struct {
		Kind      string
		UserID    string `json:"user_id"`
		Admin     bool
		AccountID int32 `json:"account_id"`
		Scopes    []string
	}](t, rec.Body.Bytes())
	if rec.Code != 200 || cred.Kind != "site" || cred.UserID != "" || cred.Admin || cred.AccountID != 0 || len(cred.Scopes) != 0 {
		t.Errorf("credential: %d %+v", rec.Code, cred)
	}

	// Nothing else: not a scope-free operation, not an account's data, not
	// a write, not a staff operation.
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/v1/states"},
		{http.MethodGet, "/v1/accounts"},
		{http.MethodGet, "/v1/webhook-events"},
		{http.MethodGet, "/v1/accounts/1/cameras"},
		{http.MethodGet, "/v1/cameras/10"},
		{http.MethodPost, "/v1/cameras/10/pause"},
		{http.MethodGet, "/v1/staff/cameras"},
		{http.MethodGet, "/v1/review-queue"},
	} {
		rec := call(t, h, c.method, c.path, site(), nil)
		if rec.Code != http.StatusForbidden || decodeError(t, rec).Code != "forbidden" {
			t.Errorf("%s %s with the site credential: %d %s", c.method, c.path, rec.Code, rec.Body.String())
		}
	}

	// A wrong key, a prefix of the key, and the key with no prefix are not it.
	for _, bad := range []string{"nc_site_wrong", "nc_site_" + testSiteKey[:31], "nc_site_" + testSiteKey + "x", "nc_site_", testSiteKey} {
		rec := call(t, h, http.MethodGet, "/v1/catalogue/states", bearer(bad), nil)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("bearer %q: %d, want 401", bad, rec.Code)
		}
	}

	// With no key configured the credential does not exist, whatever is sent.
	off := catalogueRouter(t, func(d *Deps) { d.SiteKey = "" })
	for _, tok := range []string{"nc_site_" + testSiteKey, "nc_site_"} {
		if rec := call(t, off.h, http.MethodGet, "/v1/catalogue/states", bearer(tok), nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("key unset, bearer %q: %d, want 401", tok, rec.Code)
		}
	}
}

func TestCatalogueTakesAnyCredentialButNotNone(t *testing.T) {
	rig := catalogueRouter(t)
	h := rig.h
	tok := bearer(mustCreate(t, h, "read:webhooks").Token) // no camera or location scope

	for _, who := range []map[string]string{site(), tok, as("victor"), as("stranger"), staff()} {
		for _, path := range []string{"/states", "/cameras", "/locations/pier", "/posts", "/events"} {
			if rec := call(t, h, http.MethodGet, "/v1/catalogue"+path, who, nil); rec.Code != 200 {
				t.Errorf("%v GET %s: %d %s", who, path, rec.Code, rec.Body.String())
			}
		}
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/v1/catalogue/states"},
		{http.MethodGet, "/v1/catalogue/cameras/louisiana/pier/beach-cam"},
		{http.MethodPost, "/v1/catalogue/ads/1/impression"},
		{http.MethodPost, "/v1/catalogue/submissions"},
	} {
		rec := call(t, h, c.method, c.path, nil, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with no credential: %d", c.method, c.path, rec.Code)
		}
	}
	if len(rig.views) != 0 || len(rig.store.cat.adEvents) != 0 {
		t.Error("a request with no credential was counted")
	}
}

func TestSiteRateLimitIsPerVisitor(t *testing.T) {
	counter := &memCounter{n: map[string]int64{}}
	now := time.Date(2026, 12, 4, 12, 0, 20, 0, time.UTC)
	rig := catalogueRouter(t, func(d *Deps) {
		d.RateLimits = RateLimits{TokenPerMinute: 3, SitePerMinute: 2, Hit: counter.hit, Now: func() time.Time { return now }}
	})
	h := rig.h
	get := func(headers map[string]string) (int, http.Header) {
		rec := call(t, h, http.MethodGet, "/v1/catalogue/states", headers, nil)
		return rec.Code, rec.Header()
	}

	for i := 1; i <= 2; i++ {
		if s, hd := get(site("203.0.113.7")); s != 200 || hd.Get("RateLimit-Limit") != "2" || hd.Get("RateLimit-Remaining") != fmt.Sprint(2-i) {
			t.Errorf("visitor A request %d: %d %s/%s", i, s, hd.Get("RateLimit-Remaining"), hd.Get("RateLimit-Limit"))
		}
	}
	s, hd := get(site("203.0.113.7"))
	if s != 429 || hd.Get("Retry-After") != "40" || hd.Get("RateLimit-Remaining") != "0" {
		t.Errorf("visitor A third: %d retry-after=%q", s, hd.Get("Retry-After"))
	}
	// Another visitor has a bucket of their own, however long their address.
	if s, hd := get(site("2001:db8::1")); s != 200 || hd.Get("RateLimit-Remaining") != "1" {
		t.Errorf("visitor B: %d remaining=%s", s, hd.Get("RateLimit-Remaining"))
	}
	long := strings.Repeat("a", 300)
	if s, _ := get(site(long)); s != 200 {
		t.Errorf("long visitor value: %d", s)
	}
	if s, hd := get(site(long + "b")); s != 200 || hd.Get("RateLimit-Remaining") != "1" {
		t.Errorf("a different long visitor value shared a bucket: %d remaining=%s", s, hd.Get("RateLimit-Remaining"))
	}
	// Requests that name no visitor share one bucket, ten visitors wide.
	if s, hd := get(site()); s != 200 || hd.Get("RateLimit-Limit") != "20" {
		t.Errorf("no visitor, first: %d limit=%s", s, hd.Get("RateLimit-Limit"))
	}
	if s, hd := get(site("  ")); s != 200 || hd.Get("RateLimit-Remaining") != "18" {
		t.Errorf("no visitor, second: %d remaining=%s", s, hd.Get("RateLimit-Remaining"))
	}
	for i := 3; i <= 20; i++ {
		if s, _ := get(site()); s != 200 {
			t.Errorf("no visitor, request %d: %d", i, s)
		}
	}
	if s, _ := get(site()); s != 429 {
		t.Errorf("no visitor, request 21: %d, want 429", s)
	}
	// A rejected site key is not counted, whatever visitor it names.
	before := len(counter.n)
	get(map[string]string{"Authorization": "Bearer nc_site_wrong", "X-Site-Visitor": "203.0.113.99"})
	if len(counter.n) != before {
		t.Error("a request with a wrong site key was counted")
	}

	// The header means nothing with any other credential: a token is one
	// bucket however many visitors it claims, and so is a person.
	now = now.Add(time.Minute)
	tok := mustCreate(t, h, "read:cameras").Token // alice's first request this minute
	for i := 1; i <= 3; i++ {
		hd := bearer(tok)
		hd["X-Site-Visitor"] = fmt.Sprintf("visitor-%d", i)
		if s, out := get(hd); s != 200 || out.Get("RateLimit-Limit") != "3" || out.Get("RateLimit-Remaining") != fmt.Sprint(3-i) {
			t.Errorf("token request %d: %d %s/%s", i, s, out.Get("RateLimit-Remaining"), out.Get("RateLimit-Limit"))
		}
	}
	hdr := bearer(tok)
	hdr["X-Site-Visitor"] = "someone-new"
	if s, _ := get(hdr); s != 429 {
		t.Errorf("token fourth request with a new visitor value: %d, want 429", s)
	}
	alice := as("alice")
	alice["X-Site-Visitor"] = "x"
	if s, out := get(alice); s != 200 || out.Get("RateLimit-Limit") != fmt.Sprint(DefaultSessionRate) || out.Get("RateLimit-Remaining") != fmt.Sprint(DefaultSessionRate-2) {
		t.Errorf("session: %d %s/%s", s, out.Get("RateLimit-Remaining"), out.Get("RateLimit-Limit"))
	}
}

// ── States, locations, cameras ───────────────────────────────────────

func TestCatalogueStatesAndLocations(t *testing.T) {
	rig := catalogueRouter(t)

	states := decode[struct{ Data []PublicState }](t, rig.get(t, "/states", 200)).Data
	if len(states) != 2 || states[0].Slug != "louisiana" || states[0].CameraCount != 3 || states[0].Branding.HeroURL != "/videos/la.mp4" || !states[1].Upcoming {
		t.Errorf("states = %+v", states)
	}
	if s := decode[PublicState](t, rig.get(t, "/states/louisiana", 200)); s.ID != 5 || s.Name != "Louisiana" {
		t.Errorf("state = %+v", s)
	}
	rig.get(t, "/states/atlantis", 404)

	// Only the approved, public location is listed.
	locs := decode[struct{ Data []PublicLocation }](t, rig.get(t, "/states/louisiana/locations", 200)).Data
	if len(locs) != 1 || locs[0].Slug != "pier" {
		t.Fatalf("locations = %+v", locs)
	}
	l := locs[0]
	if l.State.Slug != "louisiana" || l.Coordinates == nil || l.Coordinates.Lat != 29.2 || l.Host == nil || l.Host.Name != "Pier Co" ||
		l.StateTourism == nil || l.StateTourism.Name != "Visit Louisiana" || l.CameraCount != 2 || l.PosterURL != "/api/hls/1/poster.jpg" ||
		l.Branding.HeroKind != "image" {
		t.Errorf("location = %+v", l)
	}
	if got := decode[struct{ Data []PublicLocation }](t, rig.get(t, "/states/texas/locations", 200)).Data; got == nil || len(got) != 0 {
		t.Errorf("a state with no locations: %v, want an empty list", got)
	}
	rig.get(t, "/states/atlantis/locations", 404)

	if one := decode[PublicLocation](t, rig.get(t, "/locations/pier", 200)); one.ID != 1 {
		t.Errorf("location by slug = %+v", one)
	}
	// Private, in review, unknown: one answer.
	for _, slug := range []string{"yard", "dock", "nowhere"} {
		rig.get(t, "/locations/"+slug, 404)
	}
}

func TestCatalogueCamerasShowOnlyWhatIsPublic(t *testing.T) {
	rig := catalogueRouter(t)

	body := rig.get(t, "/cameras", 200)
	page := decode[publicCameraPage](t, body)
	var names []string
	for _, c := range page.Data {
		names = append(names, c.Name)
	}
	// Pending, private, in a private location and in a location still in
	// review are all absent; a paused camera is listed.
	if got := strings.Join(names, ","); got != "Arcade,Beach Cam,Crab Shack,Zoo" || page.NextCursor != "" {
		t.Fatalf("cameras = %s (next %q)", got, page.NextCursor)
	}
	// The streaming server's address never leaves.
	if strings.Contains(string(body), "restreamer.internal") || strings.Contains(string(body), "memfs") {
		t.Fatalf("the list carries the streaming server's address: %s", body)
	}
	beach, zoo := page.Data[1], page.Data[3]
	if beach.Playback.URL != "/api/hls/1/index.m3u8" || beach.PosterURL != "/api/hls/1/poster.jpg" ||
		beach.StillURL != "/api/videos/louisiana/pier/beach-cam/snapshot.jpg" || beach.Location == nil || beach.Location.Slug != "pier" ||
		beach.State.Slug != "louisiana" || beach.ViewCount != 10 || string(beach.Projection) != `{"profile":"axis-p3807-pve"}` {
		t.Errorf("beach cam = %+v", beach)
	}
	// An outside source plays from where it is and has no still.
	if zoo.Playback.URL != "https://elsewhere.example/zoo.m3u8" || zoo.PosterURL != "" || zoo.StillURL != "" || zoo.Location != nil || string(zoo.Projection) != "null" {
		t.Errorf("zoo = %+v", zoo)
	}
	if page.Data[0].Status != "paused" {
		t.Errorf("arcade status = %q", page.Data[0].Status)
	}

	order := func(q string) string {
		var out []string
		for _, c := range decode[publicCameraPage](t, rig.get(t, "/cameras"+q, 200)).Data {
			out = append(out, c.Slug)
		}
		return strings.Join(out, ",")
	}
	if got := order("?sort=popular"); got != "arcade,beach-cam,crab-shack,zoo" {
		t.Errorf("popular = %s", got)
	}
	if got := order("?sort=newest"); got != "zoo,crab-shack,arcade,beach-cam" {
		t.Errorf("newest = %s", got)
	}
	if got := order("?location_id=1"); got != "arcade,beach-cam,crab-shack" {
		t.Errorf("by location = %s", got)
	}
	// A private location's id finds nothing, not its cameras.
	if got := order("?location_id=2"); got != "" {
		t.Errorf("by a private location = %s", got)
	}
	if got := order("?state_id=6"); got != "" {
		t.Errorf("by another state = %s", got)
	}
	rig.get(t, "/cameras?sort=loudest", 422)

	// Paging walks the same order.
	first := decode[publicCameraPage](t, rig.get(t, "/cameras?limit=3", 200))
	if len(first.Data) != 3 || first.NextCursor == "" {
		t.Fatalf("first page = %d cameras, next %q", len(first.Data), first.NextCursor)
	}
	second := decode[publicCameraPage](t, rig.get(t, "/cameras?limit=3&cursor="+first.NextCursor, 200))
	if len(second.Data) != 1 || second.Data[0].Slug != "zoo" || second.NextCursor != "" {
		t.Errorf("second page = %+v", second)
	}
	rig.get(t, "/cameras?cursor=not-a-cursor", 400)
}

func TestCatalogueCameraPageAndViews(t *testing.T) {
	cache := &memCache{m: map[string]string{}}
	rig := catalogueRouter(t, func(d *Deps) { d.Cache = cache })

	body := rig.get(t, "/cameras/louisiana/pier/beach-cam", 200)
	page := decode[publicCameraWithRelated](t, body)
	if page.Camera.ID != 1 || page.Camera.Playback.URL != "/api/hls/1/index.m3u8" {
		t.Errorf("camera = %+v", page.Camera)
	}
	var related []string
	for _, c := range page.Related {
		related = append(related, c.Slug)
	}
	// The rest of the state's public cameras, never the hidden ones.
	if got := strings.Join(related, ","); got != "arcade,crab-shack,zoo" {
		t.Errorf("related = %s", got)
	}
	if strings.Contains(string(body), "restreamer.internal") {
		t.Fatalf("the page carries the streaming server's address: %s", body)
	}

	// A second read is served from the cache and still counts as a view.
	rig.get(t, "/cameras/louisiana/pier/beach-cam", 200)
	if rig.store.cat.reads != 1 {
		t.Errorf("camera lookups = %d, want 1 (the second read should come from the cache)", rig.store.cat.reads)
	}
	if got := strings.Join(rig.views, " "); got != "louisiana/pier/beach-cam louisiana/pier/beach-cam" {
		t.Errorf("views = %q", got)
	}

	// Hidden and unknown cameras: 404, no view, nothing kept.
	sets := cache.sets
	for _, path := range []string{
		"/cameras/louisiana/pier/pending-cam", // in review
		"/cameras/louisiana/pier/private-cam", // private
		"/cameras/louisiana/yard/yard-cam",    // private location
		"/cameras/louisiana/dock/dock-cam",    // location in review
		"/cameras/louisiana/pier/nope",
		"/cameras/texas/pier/beach-cam", // right slugs, wrong state
	} {
		rig.get(t, path, 404)
	}
	if len(rig.views) != 2 || cache.sets != sets {
		t.Errorf("a 404 was counted or cached: views %d, cache writes %d -> %d", len(rig.views), sets, cache.sets)
	}
}

func TestCatalogueFrames(t *testing.T) {
	snaps := &archive.Store{Dir: t.TempDir()}
	rig := catalogueRouter(t, func(d *Deps) { d.Snapshots = snaps })
	at := func(day string, hh, mm int) time.Time {
		d, _ := time.ParseInLocation("2006-01-02", day, archive.Location)
		return d.Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
	}
	for _, w := range []struct {
		id int32
		t  time.Time
	}{{1, at("2026-07-01", 14, 30)}, {1, at("2026-07-01", 9, 0)}, {1, at("2026-06-30", 12, 0)}, {5, at("2026-07-01", 8, 0)}} {
		if _, err := snaps.Write(archive.Key{VideoID: w.id}, w.t, []byte("jpeg")); err != nil {
			t.Fatal(err)
		}
	}

	days := decode[publicFrameDayList](t, rig.get(t, "/cameras/louisiana/pier/beach-cam/frames/days", 200))
	if strings.Join(days.Data, ",") != "2026-07-01,2026-06-30" || days.Timezone != "America/Chicago" {
		t.Errorf("days = %+v", days)
	}
	frames := decode[publicFrameList](t, rig.get(t, "/cameras/louisiana/pier/beach-cam/frames?day=2026-07-01", 200))
	if frames.Day != "2026-07-01" || len(frames.Data) != 2 || frames.Data[0].LocalTime != "09:00" ||
		frames.Data[0].URL != "/api/snapshots/1/2026-07-01/0900.jpg" ||
		!frames.Data[1].TakenAt.Equal(time.Date(2026, 7, 1, 19, 30, 0, 0, time.UTC)) {
		t.Errorf("frames = %+v", frames)
	}
	if empty := decode[publicFrameList](t, rig.get(t, "/cameras/louisiana/pier/beach-cam/frames?day=2026-01-01", 200)); empty.Data == nil || len(empty.Data) != 0 {
		t.Errorf("an empty day = %+v", empty)
	}
	rig.get(t, "/cameras/louisiana/pier/beach-cam/frames?day=yesterday", 422)
	// A private camera's frames are captured but not listed here.
	rig.get(t, "/cameras/louisiana/pier/private-cam/frames?day=2026-07-01", 404)
	rig.get(t, "/cameras/louisiana/pier/private-cam/frames/days", 404)
}

// ── Notes, events, weather ───────────────────────────────────────────

func TestCataloguePostsAndEvents(t *testing.T) {
	rig := catalogueRouter(t)
	one, five := int32(1), int32(5)
	post := func(id int32, status string, day int, mut func(*db.Post)) db.Post {
		p := db.Post{PostID: id, Title: fmt.Sprintf("Note %d", id), Slug: fmt.Sprintf("note-%d", id), Status: status, BodyMd: "text"}
		if status == "published" {
			p.PublishedAt = pgtype.Timestamptz{Time: time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC), Valid: true}
		}
		if mut != nil {
			mut(&p)
		}
		return p
	}
	rig.store.cat.posts = []db.Post{
		post(1, "published", 1, func(p *db.Post) { p.StateID = &five }),
		post(2, "published", 2, func(p *db.Post) { p.VideoID = &one }),
		post(3, "draft", 0, func(p *db.Post) { p.VideoID = &one }),
		post(4, "published", 3, nil),
	}

	page := decode[postPage](t, rig.get(t, "/posts?limit=2", 200))
	if len(page.Data) != 2 || page.Data[0].Slug != "note-4" || page.Data[1].Slug != "note-2" || page.NextCursor == "" {
		t.Fatalf("first page = %+v", page)
	}
	if page.Data[1].CameraID == nil || *page.Data[1].CameraID != 1 || page.Data[0].PublishedAt == nil {
		t.Errorf("post = %+v", page.Data[1])
	}
	rest := decode[postPage](t, rig.get(t, "/posts?limit=2&cursor="+page.NextCursor, 200))
	if len(rest.Data) != 1 || rest.Data[0].Slug != "note-1" || rest.NextCursor != "" ||
		rest.Data[0].State == nil || rest.Data[0].State.Slug != "louisiana" || rest.Data[0].Camera != nil {
		t.Errorf("second page = %+v", rest)
	}
	// About one camera: its published notes only.
	if got := decode[postPage](t, rig.get(t, "/posts?camera_id=1", 200)).Data; len(got) != 1 || got[0].ID != 2 {
		t.Errorf("by camera = %+v", got)
	}
	if got := decode[postPage](t, rig.get(t, "/posts?location_id=9", 200)).Data; got == nil || len(got) != 0 {
		t.Errorf("by a location with none = %v", got)
	}
	if p := decode[Post](t, rig.get(t, "/posts/note-1", 200)); p.ID != 1 || p.BodyMD != "text" {
		t.Errorf("post = %+v", p)
	}
	rig.get(t, "/posts/note-3", 404) // a draft
	rig.get(t, "/posts/nope", 404)

	ev := func(id, loc int32, cam *int32, slug string) db.ListUpcomingEventsRow {
		return db.ListUpcomingEventsRow{
			EventID: id, Title: fmt.Sprintf("Event %d", id), StartsAt: time.Date(2027, 1, int(id), 18, 0, 0, 0, time.FixedZone("CST", -6*3600)),
			SublocationID: loc, SublocationName: "Pier", SublocationSlug: "pier", StateName: "Louisiana", StateSlug: "louisiana",
			VideoID: cam, VideoTitle: strings.ToUpper(slug), VideoSlug: slug,
		}
	}
	hidden := int32(5)
	rig.store.cat.events = []db.ListUpcomingEventsRow{ev(1, 1, &one, "beach-cam"), ev(2, 1, nil, ""), ev(3, 1, &hidden, "")}
	events := decode[struct{ Data []Event }](t, rig.get(t, "/events", 200)).Data
	if len(events) != 3 || events[0].Camera == nil || events[0].Camera.Slug != "beach-cam" || events[0].Location.Slug != "pier" ||
		!events[0].StartsAt.Equal(time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC)) || events[0].StartsAt.Location() != time.UTC ||
		events[1].Camera != nil || events[0].EndsAt != nil {
		t.Errorf("events = %+v", events)
	}
	// The query blanks a private camera's name; the event then names none.
	if events[2].Camera != nil {
		t.Errorf("an event names a private camera: %+v", events[2].Camera)
	}
	if got := decode[struct{ Data []Event }](t, rig.get(t, "/events?camera_id=1", 200)).Data; len(got) != 1 || got[0].ID != 1 {
		t.Errorf("events by camera = %+v", got)
	}
	if got := decode[struct{ Data []Event }](t, rig.get(t, "/events?location_id=1", 200)).Data; len(got) != 3 {
		t.Errorf("events by location = %d, want 3 (the cap)", len(got))
	}
}

func TestCatalogueLocationReadings(t *testing.T) {
	rig := catalogueRouter(t)
	var asked []string
	rig.feed = func(feed, slug string) (int, []byte) {
		asked = append(asked, feed+":"+slug)
		if slug != "pier" {
			return 404, []byte(`{"error":"no coordinates for this sublocation"}`)
		}
		switch feed {
		case FeedWeather:
			return 200, []byte(`{"temp_f":81.5,"condition":"Clear","wind_dir":"SE","marine":null,"fetched_at":"2026-12-04T12:00:00Z","uv_index":7,"heat_stress":{"level":"moderate","label":"Moderate (estimate)"}}`)
		case FeedConditions:
			return 200, []byte(`{"forecast":[{"date":"2026-12-04","high_f":70}],"hourly":[],"tides":{"station_name":"Grand Isle","predictions":[{"time":"06:10","height_ft":1.2,"type":"high"}],"source":"nearest"},"river":null}`)
		case FeedLightning:
			return 200, []byte(`{"status":"caution","nearest_mi":12.3,"last_strike_at":"2026-12-04T11:58:00Z","strikes_10mi_30min":0,"strikes_30mi_30min":4,"all_clear_at":null,"source":"NOAA GOES-19 GLM","updated_at":"2026-12-04T12:00:00Z"}`)
		}
		return 200, []byte(`{"alerts":[{"id":"a1","event":"Heat Advisory","severity":"Moderate","instruction":null,"ends":"2026-12-04T20:00:00-06:00"}]}`)
	}

	w := decode[Weather](t, rig.get(t, "/locations/pier/weather", 200))
	if w.TempF != 81.5 || w.Marine != nil || w.UvIndex == nil || *w.UvIndex != 7 || w.HeatStress == nil || w.HeatStress.Level != "moderate" || w.DewPointF != nil {
		t.Errorf("weather = %+v", w)
	}
	c := decode[Conditions](t, rig.get(t, "/locations/pier/conditions", 200))
	if len(c.Forecast) != 1 || c.Tides == nil || c.Tides.Predictions[0].Type != "high" || c.River != nil {
		t.Errorf("conditions = %+v", c)
	}
	rec := call(t, rig.h, http.MethodGet, "/v1/catalogue/locations/pier/lightning", site(), nil)
	l := decode[Lightning](t, rec.Body.Bytes())
	if rec.Code != 200 || l.Status != "caution" || l.NearestMi == nil || *l.NearestMi != 12.3 || l.AllClearAt != nil || l.Strikes30mi30min != 4 ||
		rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("lightning = %d %+v (cache-control %q)", rec.Code, l, rec.Header().Get("Cache-Control"))
	}
	a := decode[struct{ Data []Alert }](t, rig.get(t, "/locations/pier/alerts", 200)).Data
	if len(a) != 1 || a[0].Event != "Heat Advisory" || a[0].Instruction != nil || a[0].Ends == nil {
		t.Errorf("alerts = %+v", a)
	}
	if got := strings.Join(asked, " "); got != "weather:pier conditions:pier lightning:pier alerts:pier" {
		t.Errorf("asked = %q", got)
	}

	// A private location has no readings: the lookup behind them is the
	// public one.
	for _, feed := range []string{"weather", "conditions", "lightning", "alerts"} {
		rig.get(t, "/locations/yard/"+feed, 404)
	}
	// What the sources answer when they cannot.
	rig.feed = func(feed, _ string) (int, []byte) {
		switch feed {
		case FeedWeather:
			return 502, []byte(`{"error":"weather unavailable"}`)
		case FeedLightning:
			return 503, []byte(`{"error":"lightning data unavailable","updated_at":null}`)
		case FeedAlerts:
			return 200, []byte(`{"alerts":[]}`)
		}
		return 500, []byte(`{"error":"lookup failed: 10.0.0.5"}`)
	}
	if e := decode[struct{ Error ErrorBody }](t, rig.get(t, "/locations/pier/weather", 502)); e.Error.Code != "upstream_failed" {
		t.Errorf("weather down: %+v", e)
	}
	if e := decode[struct{ Error ErrorBody }](t, rig.get(t, "/locations/pier/lightning", 503)); e.Error.Code != "unavailable" {
		t.Errorf("lightning stale: %+v", e)
	}
	if got := decode[struct{ Data []Alert }](t, rig.get(t, "/locations/pier/alerts", 200)).Data; got == nil || len(got) != 0 {
		t.Errorf("no alerts = %v, want an empty list", got)
	}
	if body := rig.get(t, "/locations/pier/conditions", 500); strings.Contains(string(body), "10.0.0.5") {
		t.Errorf("a 500 carries the cause: %s", body)
	}
}

// ── Audio, ads, the form ─────────────────────────────────────────────

func TestCatalogueAudioAndAds(t *testing.T) {
	var asked []AdQuery
	rig := catalogueRouter(t, func(d *Deps) {
		d.AudioStations = func(_ context.Context, cameraID int32) []AudioStation {
			if cameraID == 1 {
				return []AudioStation{{Name: "Pier Radio", Shortcode: "db-3", StreamURL: "https://radio.example/pier"}}
			}
			return nil
		}
		d.Ad = func(_ context.Context, q AdQuery) (*db.ResolveAdsRow, error) {
			asked = append(asked, q)
			switch {
			case q.Type == "preroll_video" && *q.CameraID == 1:
				return &db.ResolveAdsRow{AdID: 4, Name: "Bait shop", Type: "preroll_video", VideoUrl: "https://ads.example/bait.mp4", ClickUrl: "https://bait.example", Weight: 3}, nil
			case q.Type == "banner_html" && q.Placement == "left":
				return &db.ResolveAdsRow{AdID: 5, Name: "House", Type: "banner_html", HtmlCode: "<b>hi</b>", Placement: "left", ClickUrl: "javascript:alert(1)"}, nil
			}
			return nil, nil
		}
	})

	st := decode[struct{ Data []AudioStation }](t, rig.get(t, "/audio-stations?camera_id=1", 200)).Data
	if len(st) != 1 || st[0].Shortcode != "db-3" || st[0].StreamURL != "https://radio.example/pier" {
		t.Errorf("stations = %+v", st)
	}
	if st := decode[struct{ Data []AudioStation }](t, rig.get(t, "/audio-stations", 200)).Data; st == nil || len(st) != 0 {
		t.Errorf("no stations = %v, want an empty list", st)
	}

	body := rig.get(t, "/ads/next?camera_id=1", 200)
	next := decode[struct{ Ad *Ad }](t, body).Ad
	if next == nil || next.ID != 4 || next.VideoURL != "https://ads.example/bait.mp4" || next.TrackedClickURL != "/api/ads/4/click?video_id=1" {
		t.Errorf("next ad = %+v", next)
	}
	if strings.Contains(string(body), "weight") {
		t.Errorf("the ad carries its weight: %s", body)
	}
	// Nothing sold: an answer with no ad, not an error.
	if got := strings.TrimSpace(string(rig.get(t, "/ads/next?camera_id=2", 200))); got != "{}" {
		t.Errorf("nothing sold = %s", got)
	}
	rig.get(t, "/ads/next", 422)

	banner := decode[struct{ Ad *Ad }](t, rig.get(t, "/ads/banner?placement=left&location_id=1", 200)).Ad
	// A click address that is not http(s) gets no tracked link.
	if banner == nil || banner.HTMLCode != "<b>hi</b>" || banner.TrackedClickURL != "" {
		t.Errorf("banner = %+v", banner)
	}
	last := asked[len(asked)-1]
	if last.Type != "banner_html" || last.Placement != "left" || last.CameraID != nil || last.LocationID == nil || *last.LocationID != 1 || last.StateID != nil {
		t.Errorf("banner query = %+v", last)
	}
	rig.get(t, "/ads/banner?placement=top", 422)

	// One impression, one row.
	rec := call(t, rig.h, http.MethodPost, "/v1/catalogue/ads/4/impression?camera_id=1", site(), nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("impression: %d %s", rec.Code, rec.Body.String())
	}
	call(t, rig.h, http.MethodPost, "/v1/catalogue/ads/5/impression", site(), nil)
	ev := rig.store.cat.adEvents
	if len(ev) != 2 || ev[0].AdID != 4 || ev[0].VideoID == nil || *ev[0].VideoID != 1 || ev[0].Kind != "impression" || ev[1].VideoID != nil {
		t.Errorf("ad events = %+v", ev)
	}
	rec = call(t, rig.h, http.MethodPost, "/v1/catalogue/ads/999/impression", site(), nil)
	if rec.Code != http.StatusNotFound || len(rig.store.cat.adEvents) != 2 {
		t.Errorf("unknown ad: %d, %d rows", rec.Code, len(rig.store.cat.adEvents))
	}
}

func TestCatalogueSubmission(t *testing.T) {
	allowed := true
	rig := catalogueRouter(t, func(d *Deps) {
		// Stands in for the server's checker: trims, and refuses an address
		// with no @.
		d.CheckSubmission = func(s Submission) (db.CreateSubmissionParams, string) {
			if !strings.Contains(s.Email, "@") {
				return db.CreateSubmissionParams{}, "email is invalid"
			}
			if _, bad := s.Details["Bad Key"]; bad {
				return db.CreateSubmissionParams{}, `details key "Bad Key" is invalid`
			}
			details, _ := json.Marshal(s.Details)
			return db.CreateSubmissionParams{Name: strings.TrimSpace(s.Name), Email: s.Email, Message: s.Message, Kind: "contact", SiteCity: s.SiteCity, Details: details}, ""
		}
		d.SubmissionAllowed = func() bool { return allowed }
	})
	post := func(body any) (int, ErrorBody) {
		rec := call(t, rig.h, http.MethodPost, "/v1/catalogue/submissions", site("203.0.113.7"), body)
		if rec.Code >= 400 {
			return rec.Code, decodeError(t, rec)
		}
		if got := strings.TrimSpace(rec.Body.String()); got != `{"ok":true}` {
			t.Errorf("body = %s", got)
		}
		return rec.Code, ErrorBody{}
	}

	if s, _ := post(map[string]any{"name": " Ann ", "email": "ann@example.com", "message": "hello", "site_city": "Houma", "details": map[string]any{"cameras": 2}}); s != 201 {
		t.Fatalf("submit: %d", s)
	}
	got := rig.store.cat.forms
	if len(got) != 1 || got[0].Name != "Ann" || got[0].Kind != "contact" || got[0].SiteCity != "Houma" || string(got[0].Details) != `{"cameras":2}` {
		t.Fatalf("stored = %+v", got)
	}

	// The checker's refusal names the field.
	s, e := post(map[string]any{"name": "Ann", "email": "ann.example.com", "message": "hello"})
	if s != 422 || e.Code != "validation_failed" || len(e.Fields) != 1 || e.Fields[0].Field != "body.email" || e.Fields[0].Message != "email is invalid" {
		t.Errorf("bad email: %d %+v", s, e)
	}
	s, e = post(map[string]any{"name": "Ann", "email": "a@b.c", "message": "hello", "details": map[string]any{"Bad Key": 1}})
	if s != 422 || len(e.Fields) != 1 || e.Fields[0].Field != "body.details" {
		t.Errorf("bad details: %d %+v", s, e)
	}
	// The schema's own rules come first.
	if s, e := post(map[string]any{"name": "Ann", "email": "a@b.c"}); s != 422 || e.Code != "validation_failed" {
		t.Errorf("no message: %d %+v", s, e)
	}
	if s, _ := post(map[string]any{"name": "Ann", "email": "a@b.c", "message": strings.Repeat("x", 5001)}); s != 422 {
		t.Errorf("long message: %d", s)
	}
	if s, e := post(map[string]any{"name": "Ann", "email": "a@b.c", "message": "m", "company": strings.Repeat("x", 17<<10)}); s != http.StatusRequestEntityTooLarge || e.Code != "too_large" {
		t.Errorf("oversized body: %d %+v", s, e)
	}
	// The form's own limit.
	allowed = false
	if s, e := post(map[string]any{"name": "Ann", "email": "a@b.c", "message": "m"}); s != 429 || e.Code != "rate_limited" {
		t.Errorf("over the form's limit: %d %+v", s, e)
	}
	if len(rig.store.cat.forms) != 1 {
		t.Errorf("stored %d submissions, want 1", len(rig.store.cat.forms))
	}
}

// ── The connector ────────────────────────────────────────────────────

func TestMCPWithTheSiteCredentialOffersOnlyTheCatalogue(t *testing.T) {
	rig := catalogueRouter(t)

	_, r := rpc(t, rig.h, site(), "tools/list", nil)
	if len(r.Result.Tools) == 0 {
		t.Fatal("no tools for the site credential")
	}
	for _, tool := range r.Result.Tools {
		// get_billing_config is the one operation outside /catalogue the
		// website may read: a visitor who is not signed in is shown "Start
		// now" only where the server takes cards (payments.go).
		if tool.Name != "get_credential" && tool.Name != "get_billing_config" && !strings.Contains(tool.Name, "catalogue") {
			t.Errorf("the site credential is offered %s", tool.Name)
		}
	}
	// Everyone is offered the catalogue; a token is offered what its scopes
	// allow beside it.
	tok := bearer(mustCreate(t, rig.h, "read:cameras").Token)
	_, r = rpc(t, rig.h, tok, "tools/list", nil)
	var names []string
	for _, tool := range r.Result.Tools {
		names = append(names, tool.Name)
	}
	list := " " + strings.Join(names, " ") + " "
	for _, want := range []string{"list_catalogue_cameras", "get_catalogue_camera", "create_catalogue_submission", "get_camera"} {
		if !strings.Contains(list, " "+want+" ") {
			t.Errorf("a token is not offered %s", want)
		}
	}

	_, r = rpc(t, rig.h, site(), "tools/call", map[string]any{"name": "get_catalogue_location", "arguments": map[string]any{"location_slug": "pier"}})
	if r.Result.IsError || !strings.Contains(r.Result.Content[0].Text, `"slug":"pier"`) {
		t.Errorf("catalogue tool call: %+v", r.Result)
	}
	_, r = rpc(t, rig.h, site(), "tools/call", map[string]any{"name": "get_camera", "arguments": map[string]any{"camera_id": 10}})
	if !r.Result.IsError || !strings.Contains(r.Result.Content[0].Text, "forbidden") {
		t.Errorf("an account tool with the site credential: %+v", r.Result)
	}
}
