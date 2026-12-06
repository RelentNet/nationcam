package apiv1

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// ── Content in the fake store ────────────────────────────────────────

// fakeContent is the content tables. Lists come back newest first, as the
// SQL orders them. State 1 and locations 7, 70 and 71 exist (seedLocs);
// anything else fails its foreign key.
type fakeContent struct {
	seq     int32
	ads     []db.ListAdsRow
	posts   []db.ListAllPostsRow
	events  []db.ListAllEventsRow
	audio   []db.ListAudioStationsRow
	forms   []db.Submission
	flushed []string // ContentChanged calls
}

var errFK = &pgconn.PgError{Code: "23503"}

func (f *fakeStore) known(state, loc, cam *int32) bool {
	if state != nil && *state != 1 {
		return false
	}
	if loc != nil && f.loc(*loc) == nil {
		return false
	}
	return cam == nil || f.camera(*cam) != nil
}

func newestFirst[T any](rows []T) []T {
	out := slices.Clone(rows)
	slices.Reverse(out)
	return out
}

func (f *fakeStore) ListAds(context.Context) ([]db.ListAdsRow, error) {
	return newestFirst(f.con.ads), nil
}

func (f *fakeStore) CreateAd(_ context.Context, a db.CreateAdParams) (db.Ad, error) {
	if !f.known(a.StateID, a.SublocationID, a.VideoID) {
		return db.Ad{}, errFK
	}
	f.con.seq++
	row := db.ListAdsRow{
		AdID: f.con.seq, Name: a.Name, Type: a.Type, VideoUrl: a.VideoUrl, HtmlCode: a.HtmlCode, Placement: a.Placement,
		ClickUrl: a.ClickUrl, Weight: a.Weight, StartsAt: a.StartsAt, EndsAt: a.EndsAt, Enabled: a.Enabled, IsOverride: a.IsOverride,
		StateID: a.StateID, SublocationID: a.SublocationID, VideoID: a.VideoID, CreatedBy: a.CreatedBy,
	}
	if a.StateID != nil {
		row.StateName = "Louisiana"
	}
	f.con.ads = append(f.con.ads, row)
	return db.Ad{AdID: row.AdID}, nil
}

func (f *fakeStore) UpdateAd(_ context.Context, a db.UpdateAdParams) (db.Ad, error) {
	if !f.known(a.StateID, a.SublocationID, a.VideoID) {
		return db.Ad{}, errFK
	}
	for i := range f.con.ads {
		if r := &f.con.ads[i]; r.AdID == a.AdID {
			r.Name, r.Type, r.VideoUrl, r.HtmlCode, r.Placement, r.ClickUrl = a.Name, a.Type, a.VideoUrl, a.HtmlCode, a.Placement, a.ClickUrl
			r.Weight, r.StartsAt, r.EndsAt, r.Enabled, r.IsOverride = a.Weight, a.StartsAt, a.EndsAt, a.Enabled, a.IsOverride
			r.StateID, r.SublocationID, r.VideoID = a.StateID, a.SublocationID, a.VideoID
			return db.Ad{AdID: r.AdID}, nil
		}
	}
	return db.Ad{}, pgx.ErrNoRows
}

func (f *fakeStore) DeleteAd(_ context.Context, id int32) error {
	for i, r := range f.con.ads {
		if r.AdID == id {
			if r.Impressions > 0 || r.Clicks > 0 {
				return errFK
			}
			f.con.ads = slices.Delete(f.con.ads, i, i+1)
		}
	}
	return nil
}

func (f *fakeStore) ListAllPosts(context.Context) ([]db.ListAllPostsRow, error) {
	return newestFirst(f.con.posts), nil
}

func (f *fakeStore) CreatePost(_ context.Context, a db.CreatePostParams) (db.Post, error) {
	if !f.known(a.StateID, a.SublocationID, a.VideoID) {
		return db.Post{}, errFK
	}
	f.con.seq++
	f.con.posts = append(f.con.posts, db.ListAllPostsRow{
		PostID: f.con.seq, Title: a.Title, Slug: strings.ToLower(strings.ReplaceAll(a.Title, " ", "-")), BodyMd: a.BodyMd,
		Excerpt: a.Excerpt, CoverUrl: a.CoverUrl, StateID: a.StateID, SublocationID: a.SublocationID, VideoID: a.VideoID,
		Status: a.Status, PublishedAt: a.PublishedAt, CreatedBy: a.CreatedBy,
	})
	return db.Post{PostID: f.con.seq}, nil
}

func (f *fakeStore) UpdatePost(_ context.Context, a db.UpdatePostParams) (db.Post, error) {
	if !f.known(a.StateID, a.SublocationID, a.VideoID) {
		return db.Post{}, errFK
	}
	for i := range f.con.posts {
		if r := &f.con.posts[i]; r.PostID == a.PostID {
			r.Title, r.BodyMd, r.Excerpt, r.CoverUrl, r.Status, r.PublishedAt = a.Title, a.BodyMd, a.Excerpt, a.CoverUrl, a.Status, a.PublishedAt
			r.StateID, r.SublocationID, r.VideoID = a.StateID, a.SublocationID, a.VideoID
			return db.Post{PostID: r.PostID}, nil
		}
	}
	return db.Post{}, pgx.ErrNoRows
}

func (f *fakeStore) DeletePost(_ context.Context, id int32) error {
	f.con.posts = slices.DeleteFunc(f.con.posts, func(r db.ListAllPostsRow) bool { return r.PostID == id })
	return nil
}

func (f *fakeStore) ListAllEvents(context.Context) ([]db.ListAllEventsRow, error) {
	return newestFirst(f.con.events), nil
}

func (f *fakeStore) eventRow(id int32, title, desc string, starts time.Time, ends pgtype.Timestamptz, link pgtype.Text, loc int32, cam *int32, by string) db.ListAllEventsRow {
	r := db.ListAllEventsRow{
		EventID: id, Title: title, DescriptionMd: desc, StartsAt: starts, EndsAt: ends, Url: link,
		SublocationID: loc, VideoID: cam, CreatedBy: by, StateName: "Louisiana", StateSlug: "louisiana",
	}
	if l := f.loc(loc); l != nil {
		r.SublocationName, r.SublocationSlug = l.Name, l.Slug
	}
	if cam != nil {
		if c := f.camera(*cam); c != nil {
			r.VideoTitle, r.VideoSlug = c.Title, c.Slug
		}
	}
	return r
}

func (f *fakeStore) CreateEvent(_ context.Context, a db.CreateEventParams) (db.Event, error) {
	if f.loc(a.SublocationID) == nil {
		return db.Event{}, errFK
	}
	f.con.seq++
	f.con.events = append(f.con.events, f.eventRow(f.con.seq, a.Title, a.DescriptionMd, a.StartsAt, a.EndsAt, a.Url, a.SublocationID, a.VideoID, a.CreatedBy))
	return db.Event{EventID: f.con.seq}, nil
}

func (f *fakeStore) UpdateEvent(_ context.Context, a db.UpdateEventParams) (db.Event, error) {
	if f.loc(a.SublocationID) == nil {
		return db.Event{}, errFK
	}
	for i, r := range f.con.events {
		if r.EventID == a.EventID {
			f.con.events[i] = f.eventRow(r.EventID, a.Title, a.DescriptionMd, a.StartsAt, a.EndsAt, a.Url, a.SublocationID, a.VideoID, r.CreatedBy)
			return db.Event{EventID: r.EventID}, nil
		}
	}
	return db.Event{}, pgx.ErrNoRows
}

func (f *fakeStore) DeleteEvent(_ context.Context, id int32) error {
	f.con.events = slices.DeleteFunc(f.con.events, func(r db.ListAllEventsRow) bool { return r.EventID == id })
	return nil
}

func (f *fakeStore) ListAudioStations(context.Context) ([]db.ListAudioStationsRow, error) {
	return slices.Clone(f.con.audio), nil
}

func (f *fakeStore) CreateAudioStation(_ context.Context, a db.CreateAudioStationParams) (db.AudioStation, error) {
	if !f.known(a.StateID, a.SublocationID, nil) {
		return db.AudioStation{}, errFK
	}
	f.con.seq++
	f.con.audio = append(f.con.audio, db.ListAudioStationsRow{
		AudioStationID: f.con.seq, Name: a.Name, StreamUrl: a.StreamUrl, Enabled: a.Enabled, SortOrder: a.SortOrder,
		StateID: a.StateID, SublocationID: a.SublocationID,
	})
	return db.AudioStation{AudioStationID: f.con.seq}, nil
}

func (f *fakeStore) UpdateAudioStation(_ context.Context, a db.UpdateAudioStationParams) (db.AudioStation, error) {
	if !f.known(a.StateID, a.SublocationID, nil) {
		return db.AudioStation{}, errFK
	}
	for i := range f.con.audio {
		if r := &f.con.audio[i]; r.AudioStationID == a.AudioStationID {
			r.Name, r.StreamUrl, r.Enabled, r.SortOrder, r.StateID, r.SublocationID = a.Name, a.StreamUrl, a.Enabled, a.SortOrder, a.StateID, a.SublocationID
			return db.AudioStation{AudioStationID: r.AudioStationID}, nil
		}
	}
	return db.AudioStation{}, pgx.ErrNoRows
}

func (f *fakeStore) DeleteAudioStation(_ context.Context, id int32) error {
	f.con.audio = slices.DeleteFunc(f.con.audio, func(r db.ListAudioStationsRow) bool { return r.AudioStationID == id })
	return nil
}

func (f *fakeStore) ListSubmissions(context.Context) ([]db.Submission, error) {
	return newestFirst(f.con.forms), nil
}

func (f *fakeStore) ListSubmissionsByKind(_ context.Context, kinds []string) ([]db.Submission, error) {
	out := []db.Submission{}
	for _, s := range newestFirst(f.con.forms) {
		if slices.Contains(kinds, s.Kind) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeStore) SetSubmissionHandled(_ context.Context, a db.SetSubmissionHandledParams) (db.Submission, error) {
	for i := range f.con.forms {
		if f.con.forms[i].SubmissionID == a.SubmissionID {
			f.con.forms[i].Handled = a.Handled
			return f.con.forms[i], nil
		}
	}
	return db.Submission{}, pgx.ErrNoRows
}

// ── Rules and streams for the tests ──────────────────────────────────

// testRules stand in for the unversioned routes' checks (the real ones are
// tested where they live, in the handler package). They speak the old names
// on purpose: v1 has to translate them.
func testRules() ContentRules {
	scopes := func(ids ...*int32) int {
		n := 0
		for _, id := range ids {
			if id != nil {
				n++
			}
		}
		return n
	}
	return ContentRules{
		Ad: func(p *db.CreateAdParams) string {
			if p.Type == "" {
				p.Type = "preroll_video"
			}
			switch {
			case p.Type == "preroll_video" && p.VideoUrl == "":
				return "video_url is required for a preroll_video ad"
			case p.Type == "banner_html" && p.HtmlCode == "":
				return "html_code is required for a banner_html ad"
			case scopes(p.StateID, p.SublocationID, p.VideoID) > 1:
				return "set at most one of state_id, sublocation_id, video_id"
			case p.StartsAt.Valid && p.EndsAt.Valid && !p.EndsAt.Time.After(p.StartsAt.Time):
				return "ends_at must be after starts_at"
			}
			if p.Type == "banner_html" {
				p.VideoUrl = ""
			} else {
				p.HtmlCode, p.Placement = "", ""
			}
			if p.Weight == 0 {
				p.Weight = 1
			}
			return ""
		},
		Post: func(p *db.CreatePostParams) string {
			if p.Title = strings.TrimSpace(p.Title); p.Title == "" {
				return "title is required"
			}
			if scopes(p.StateID, p.SublocationID, p.VideoID) > 1 {
				return "set at most one of state_id, sublocation_id, video_id"
			}
			if p.Status == "" {
				p.Status = "draft"
			}
			if p.Status == "published" && !p.PublishedAt.Valid {
				p.PublishedAt = pgtype.Timestamptz{Time: time.Now(), Valid: true}
			}
			return ""
		},
		Event: func(p *db.CreateEventParams) string {
			if p.EndsAt.Valid && !p.EndsAt.Time.After(p.StartsAt) {
				return "ends_at must be after starts_at"
			}
			if p.Url.Valid && !IsHTTPURL(p.Url.String) {
				return "url must be an http(s) URL"
			}
			return ""
		},
		AudioStation: func(p *db.CreateAudioStationParams) string {
			if !strings.HasPrefix(p.StreamUrl, "https://") {
				return "stream_url must be an https URL"
			}
			if p.StateID != nil && p.SublocationID != nil {
				return "set at most one of state_id, sublocation_id"
			}
			return ""
		},
	}
}

type fakeStreamAdmin struct {
	streams []Stream
	down    error
	calls   []string
}

func (a *fakeStreamAdmin) find(id string) (int, error) {
	if a.down != nil {
		return 0, a.down
	}
	for i, s := range a.streams {
		if s.ID == id {
			return i, nil
		}
	}
	return 0, ErrStreamNotFound
}

func (a *fakeStreamAdmin) List(context.Context) ([]Stream, error) { return a.streams, a.down }

func (a *fakeStreamAdmin) Get(_ context.Context, id string) (Stream, error) {
	i, err := a.find(id)
	if err != nil {
		return Stream{}, err
	}
	return a.streams[i], nil
}

func (a *fakeStreamAdmin) Create(_ context.Context, name, rtsp string) (Stream, error) {
	if a.down != nil {
		return Stream{}, a.down
	}
	a.calls = append(a.calls, "create "+name+" "+rtsp)
	s := Stream{ID: "new-1", Name: name, HLSURL: "https://streamer.example/memfs/new-1.m3u8", Status: "created"}
	a.streams = append(a.streams, s)
	return s, nil
}

func (a *fakeStreamAdmin) Delete(_ context.Context, id string) error {
	i, err := a.find(id)
	if err != nil {
		return err
	}
	a.streams = slices.Delete(a.streams, i, i+1)
	return nil
}

func (a *fakeStreamAdmin) Restart(_ context.Context, id string) (Stream, error) {
	i, err := a.find(id)
	if err != nil {
		return Stream{}, err
	}
	a.calls = append(a.calls, "restart "+id)
	return Stream{ID: id, HLSURL: a.streams[i].HLSURL, Status: "restarting"}, nil
}

// contentRouter is the test router with the content rules, a streaming
// server and the seeded locations and cameras.
func contentRouter(t *testing.T, mut ...func(*Deps)) (http.Handler, *fakeStore, *fakeStreamAdmin) {
	t.Helper()
	store := newFakeStore()
	store.fs = &fakeStreams{}
	seedCameras(store)
	seedStaff(store)
	sa := &fakeStreamAdmin{streams: []Stream{{ID: "abc-1", Name: "Pier", HLSURL: "https://streamer.example/memfs/abc-1.m3u8", Status: "running", RuntimeSeconds: 90, FPS: 25}}}
	d := Deps{
		Store: store, PlaybackURL: testPlaybackURL, Streams: store.fs,
		CatalogChanged: func(context.Context) { store.changes++ },
		Content:        testRules(),
		ContentChanged: func(_ context.Context, family string) { store.con.flushed = append(store.con.flushed, family) },
		StreamAdmin:    sa,
	}
	for _, m := range mut {
		m(&d)
	}
	return routerFor(t, d), store, sa
}

func (f *fakeStore) flushes() string {
	out := strings.Join(f.con.flushed, ",")
	f.con.flushed = nil
	return out
}

func fieldOf(t *testing.T, rec interface {
	Result() *http.Response
}, e ErrorBody) string {
	t.Helper()
	want(t, rec, 422, "refusal")
	if len(e.Fields) != 1 {
		t.Fatalf("fields = %+v", e.Fields)
	}
	return e.Fields[0].Field + ": " + e.Fields[0].Message
}

// ── Tests ────────────────────────────────────────────────────────────

// Every content operation needs the admin scope, is marked sign-in only, and
// refuses no credential (401), a signed-in person who is not staff (403) and
// a token, whatever its scopes (403), without changing anything.
func TestContentOperationsAreGuarded(t *testing.T) {
	var api huma.API
	store := newFakeStore()
	sa := &fakeStreamAdmin{}
	h := routerFor(t, Deps{Store: store, Content: testRules(), StreamAdmin: sa,
		ContentChanged: func(_ context.Context, family string) { store.con.flushed = append(store.con.flushed, family) }}, &api)
	tok := mustCreate(t, h, TokenScopes...).Token

	seen := map[string]bool{}
	for path, item := range api.OpenAPI().Paths {
		for method, op := range map[string]*huma.Operation{
			http.MethodGet: item.Get, http.MethodPost: item.Post, http.MethodPut: item.Put,
			http.MethodPatch: item.Patch, http.MethodDelete: item.Delete,
		} {
			if op == nil || !slices.Contains(op.Tags, tagContent) {
				continue
			}
			seen[op.OperationID] = true
			if op.Extensions["x-session-only"] != true {
				t.Errorf("%s is not marked sign-in only in the spec", op.OperationID)
			}
			if len(op.Security) != 1 || !slices.Equal(op.Security[0][securityScheme], []string{ScopeAdmin}) {
				t.Errorf("%s security = %v, want the admin scope", op.OperationID, op.Security)
			}
			if !strings.HasPrefix(path, "/staff/") {
				t.Errorf("%s is at %s, want it under /staff/", op.OperationID, path)
			}
			target := "/v1" + pathParam.ReplaceAllString(path, "1")
			for who, tc := range map[string]struct {
				headers map[string]string
				status  int
			}{
				"no credential": {nil, http.StatusUnauthorized},
				"not staff":     {as("alice"), http.StatusForbidden},
				"a token":       {bearer(tok), http.StatusForbidden},
			} {
				if rec := call(t, h, method, target, tc.headers, map[string]any{}); rec.Code != tc.status {
					t.Errorf("%s as %s: status = %d, want %d", op.OperationID, who, rec.Code, tc.status)
				}
			}
		}
	}
	wantOps := []string{
		"list-ads", "create-ad", "update-ad", "delete-ad",
		"list-posts", "create-post", "update-post", "delete-post",
		"list-events", "create-event", "update-event", "delete-event",
		"list-audio-stations", "create-audio-station", "update-audio-station", "delete-audio-station",
		"list-submissions", "update-submission",
		"list-streams", "create-stream", "get-stream", "delete-stream", "restart-stream",
	}
	for _, id := range wantOps {
		if !seen[id] {
			t.Errorf("%s is not a Content operation in the spec", id)
		}
	}
	if len(seen) != len(wantOps) {
		t.Errorf("the spec has %d Content operations, this test knows %d", len(seen), len(wantOps))
	}
	if len(store.con.flushed) != 0 || len(sa.calls) != 0 {
		t.Fatal("a refused call changed something")
	}
}

func TestAds(t *testing.T) {
	h, store, _ := contentRouter(t)

	// Create: defaults filled, recorded against the caller, the ad caches dropped.
	rec := call(t, h, http.MethodPost, "/v1/staff/ads", staff(), map[string]any{
		"name": " Bait shop ", "video_url": "https://cdn.example/a.mp4", "html_code": "<b>dropped</b>", "state_id": 1,
	})
	want(t, rec, 201, "create")
	a := decode[StaffAd](t, rec.Body.Bytes())
	if a.ID == 0 || a.Name != "Bait shop" || a.Type != "preroll_video" || a.HTMLCode != "" || a.Weight != 1 || !a.Enabled || a.IsOverride ||
		a.StateID == nil || *a.StateID != 1 || a.StateName != "Louisiana" || a.CreatedBy != "staff" || a.StartsAt != nil {
		t.Fatalf("created = %+v", a)
	}
	if got := store.flushes(); got != "ads" {
		t.Fatalf("flushed %q, want ads", got)
	}
	ad := "/v1/staff/ads/1"

	// Refusals: the rule's words arrive in v1's names, pointing at the field.
	for name, tc := range map[string]struct {
		body map[string]any
		want string
	}{
		"no video":   {map[string]any{"name": "x"}, "body.video_url: video_url is required for a preroll_video ad"},
		"two scopes": {map[string]any{"name": "x", "video_url": "https://a.example/v.mp4", "state_id": 1, "camera_id": 10}, "body: set at most one of state_id, location_id, camera_id"},
		"dates":      {map[string]any{"name": "x", "video_url": "https://a.example/v.mp4", "starts_at": "2027-01-02T00:00:00Z", "ends_at": "2027-01-01T00:00:00Z"}, "body.ends_at: ends_at must be after starts_at"},
		"no state":   {map[string]any{"name": "x", "video_url": "https://a.example/v.mp4", "state_id": 99}, "body: state_id, location_id or camera_id names something that does not exist"},
	} {
		rec := call(t, h, http.MethodPost, "/v1/staff/ads", staff(), tc.body)
		if got := fieldOf(t, rec, decodeError(t, rec)); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	for name, body := range map[string]map[string]any{
		"no name": {"video_url": "https://a.example/v.mp4"}, "bad type": {"name": "x", "type": "popup"},
		"weight 0": {"name": "x", "weight": 0}, "bad placement": {"name": "x", "placement": "top"},
	} {
		want(t, call(t, h, http.MethodPost, "/v1/staff/ads", staff(), body), 422, name)
	}
	if got := store.flushes(); got != "" {
		t.Fatalf("a refused create flushed %q", got)
	}

	// Edit: only what is sent changes; null clears; the scope can move.
	rec = callRaw(t, h, http.MethodPatch, ad, staff(), `{"weight":5,"ends_at":"2027-06-01T00:00:00Z","state_id":null,"location_id":7}`)
	want(t, rec, 200, "patch")
	a = decode[StaffAd](t, rec.Body.Bytes())
	if a.Name != "Bait shop" || a.VideoURL != "https://cdn.example/a.mp4" || a.Weight != 5 || a.EndsAt == nil || a.StateID != nil || a.LocationID == nil || *a.LocationID != 7 {
		t.Fatalf("patched = %+v", a)
	}
	rec = callRaw(t, h, http.MethodPatch, ad, staff(), `{"ends_at":null,"enabled":false}`)
	if a = decode[StaffAd](t, rec.Body.Bytes()); rec.Code != 200 || a.EndsAt != nil || a.Enabled || a.Weight != 5 {
		t.Fatalf("cleared: %d %+v", rec.Code, a)
	}
	if got := store.flushes(); got != "ads,ads" {
		t.Fatalf("flushed %q", got)
	}
	// The merged ad is checked, not just what was sent: a second scope is refused.
	rec = callRaw(t, h, http.MethodPatch, ad, staff(), `{"camera_id":10}`)
	if got := fieldOf(t, rec, decodeError(t, rec)); !strings.Contains(got, "at most one") {
		t.Errorf("second scope: %q", got)
	}
	// Switching type drops the other type's fields.
	rec = callRaw(t, h, http.MethodPatch, ad, staff(), `{"type":"banner_html","html_code":"<a>x</a>","placement":"left"}`)
	if a = decode[StaffAd](t, rec.Body.Bytes()); rec.Code != 200 || a.Type != "banner_html" || a.VideoURL != "" || a.Placement != "left" {
		t.Fatalf("to banner: %d %+v", rec.Code, a)
	}
	want(t, callRaw(t, h, http.MethodPatch, "/v1/staff/ads/99", staff(), `{"weight":2}`), 404, "patch unknown")

	// List, paged, newest first, with what each billed.
	call(t, h, http.MethodPost, "/v1/staff/ads", staff(), map[string]any{"name": "Second", "video_url": "https://a.example/2.mp4"})
	store.con.ads[0].Impressions, store.con.ads[0].Clicks = 40, 2
	type list struct {
		Data       []StaffAd `json:"data"`
		NextCursor string    `json:"next_cursor"`
	}
	p1 := decode[list](t, call(t, h, http.MethodGet, "/v1/staff/ads?limit=1", staff(), nil).Body.Bytes())
	if len(p1.Data) != 1 || p1.Data[0].Name != "Second" || p1.NextCursor == "" {
		t.Fatalf("page 1 = %+v", p1)
	}
	p2 := decode[list](t, call(t, h, http.MethodGet, "/v1/staff/ads?limit=1&cursor="+p1.NextCursor, staff(), nil).Body.Bytes())
	if len(p2.Data) != 1 || p2.Data[0].ID != 1 || p2.Data[0].Impressions != 40 || p2.Data[0].Clicks != 2 || p2.NextCursor != "" {
		t.Fatalf("page 2 = %+v", p2)
	}
	want(t, call(t, h, http.MethodGet, "/v1/staff/ads?cursor=nope", staff(), nil), 400, "bad cursor")
	store.flushes()

	// Delete: an ad that billed stays (409); one that did not goes.
	rec = call(t, h, http.MethodDelete, ad, staff(), nil)
	if e := decodeError(t, rec); rec.Code != 409 || !strings.Contains(e.Message, "switch it off") {
		t.Fatalf("delete billed: %d %+v", rec.Code, e)
	}
	want(t, call(t, h, http.MethodDelete, "/v1/staff/ads/2", staff(), nil), 204, "delete")
	want(t, call(t, h, http.MethodDelete, "/v1/staff/ads/2", staff(), nil), 404, "delete again")
	if got := store.flushes(); got != "ads" {
		t.Fatalf("flushed %q, want one ads", got)
	}
}

func TestPosts(t *testing.T) {
	h, store, _ := contentRouter(t)

	rec := call(t, h, http.MethodPost, "/v1/staff/posts", staff(), map[string]any{"title": " Storm season ", "body_md": "Batten down.", "camera_id": 10})
	want(t, rec, 201, "create")
	p := decode[StaffPost](t, rec.Body.Bytes())
	if p.Title != "Storm season" || p.Status != "draft" || p.PublishedAt != nil || p.CameraID == nil || *p.CameraID != 10 || p.CreatedBy != "staff" {
		t.Fatalf("created = %+v", p)
	}
	if got := store.flushes(); got != "posts" {
		t.Fatalf("flushed %q", got)
	}
	post := "/v1/staff/posts/1"

	// Publishing fills published_at once; later edits and a draft-and-back
	// round trip never move it.
	rec = callRaw(t, h, http.MethodPatch, post, staff(), `{"status":"published"}`)
	p = decode[StaffPost](t, rec.Body.Bytes())
	if rec.Code != 200 || p.Status != "published" || p.PublishedAt == nil || p.BodyMD != "Batten down." {
		t.Fatalf("published: %d %+v", rec.Code, p)
	}
	first := *p.PublishedAt
	store.con.posts[0].PublishedAt.Time = first.Add(-48 * time.Hour) // as if published two days ago
	first = first.Add(-48 * time.Hour)
	for _, body := range []string{`{"excerpt":"Short"}`, `{"status":"draft"}`, `{"status":"published","camera_id":null,"state_id":1}`} {
		rec = callRaw(t, h, http.MethodPatch, post, staff(), body)
		p = decode[StaffPost](t, rec.Body.Bytes())
		if rec.Code != 200 || p.PublishedAt == nil || !p.PublishedAt.Equal(first) {
			t.Fatalf("after %s: %d published_at = %v, want %v", body, rec.Code, p.PublishedAt, first)
		}
	}
	if p.Excerpt != "Short" || p.CameraID != nil || p.StateID == nil {
		t.Fatalf("final = %+v", p)
	}

	// Refusals.
	rec = callRaw(t, h, http.MethodPatch, post, staff(), `{"location_id":7}`)
	if got := fieldOf(t, rec, decodeError(t, rec)); got != "body: set at most one of state_id, location_id, camera_id" {
		t.Errorf("two scopes: %q", got)
	}
	rec = call(t, h, http.MethodPost, "/v1/staff/posts", staff(), map[string]any{"title": "x", "location_id": 999})
	if got := fieldOf(t, rec, decodeError(t, rec)); !strings.Contains(got, "does not exist") {
		t.Errorf("unknown location: %q", got)
	}
	rec = call(t, h, http.MethodPost, "/v1/staff/posts", staff(), map[string]any{"title": "   "})
	if got := fieldOf(t, rec, decodeError(t, rec)); got != "body.title: title is required" {
		t.Errorf("blank title: %q", got)
	}
	want(t, call(t, h, http.MethodPost, "/v1/staff/posts", staff(), map[string]any{"title": "x", "status": "scheduled"}), 422, "bad status")
	want(t, callRaw(t, h, http.MethodPatch, "/v1/staff/posts/99", staff(), `{"title":"y"}`), 404, "patch unknown")

	// The list has drafts too.
	call(t, h, http.MethodPost, "/v1/staff/posts", staff(), map[string]any{"title": "Draft two"})
	type list struct {
		Data []StaffPost `json:"data"`
	}
	l := decode[list](t, call(t, h, http.MethodGet, "/v1/staff/posts", staff(), nil).Body.Bytes())
	if len(l.Data) != 2 || l.Data[0].Title != "Draft two" || l.Data[0].Status != "draft" || l.Data[1].Status != "published" {
		t.Fatalf("list = %+v", l.Data)
	}
	store.flushes()
	want(t, call(t, h, http.MethodDelete, "/v1/staff/posts/2", staff(), nil), 204, "delete")
	want(t, call(t, h, http.MethodDelete, "/v1/staff/posts/2", staff(), nil), 404, "delete again")
	if got := store.flushes(); got != "posts" {
		t.Fatalf("flushed %q", got)
	}
}

func TestEvents(t *testing.T) {
	h, store, _ := contentRouter(t)
	// Camera 11 is at location 7; camera 15 is at location 70.
	base := map[string]any{"title": "Rodeo", "starts_at": "2027-05-01T15:00:00Z", "location_id": 7, "camera_id": 11, "url": "https://rodeo.example"}
	with := func(k string, v any) map[string]any {
		m := map[string]any{}
		for key, val := range base {
			m[key] = val
		}
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
		return m
	}

	rec := call(t, h, http.MethodPost, "/v1/staff/events", staff(), base)
	want(t, rec, 201, "create")
	e := decode[StaffEvent](t, rec.Body.Bytes())
	if e.Title != "Rodeo" || e.Location.ID != 7 || e.Location.Slug == "" || e.Camera == nil || e.Camera.ID != 11 || e.URL != "https://rodeo.example" ||
		e.EndsAt != nil || e.CreatedBy != "staff" || !e.StartsAt.Equal(time.Date(2027, 5, 1, 15, 0, 0, 0, time.UTC)) {
		t.Fatalf("created = %+v", e)
	}
	if got := store.flushes(); got != "events" {
		t.Fatalf("flushed %q", got)
	}

	for name, tc := range map[string]struct {
		body map[string]any
		want string
	}{
		"camera elsewhere": {with("camera_id", 15), "body.camera_id: does not belong to the chosen location"},
		"no such camera":   {with("camera_id", 999), "body.camera_id: is not a camera"},
		"no such location": {with("camera_id", nil), "body.location_id: is not a location"},
		"ends first":       {with("ends_at", "2027-05-01T14:00:00Z"), "body.ends_at: ends_at must be after starts_at"},
		"bad url":          {with("url", "ftp://x"), "body.url: url must be an http(s) address"},
	} {
		if name == "no such location" {
			tc.body["location_id"] = 999
		}
		rec := call(t, h, http.MethodPost, "/v1/staff/events", staff(), tc.body)
		if got := fieldOf(t, rec, decodeError(t, rec)); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	want(t, call(t, h, http.MethodPost, "/v1/staff/events", staff(), with("starts_at", nil)), 422, "no start")
	want(t, call(t, h, http.MethodPost, "/v1/staff/events", staff(), with("location_id", nil)), 422, "no location")

	ev := "/v1/staff/events/1"
	// Moving the event leaves its camera at the old location: refused until
	// the camera is cleared or changed in the same request.
	rec = callRaw(t, h, http.MethodPatch, ev, staff(), `{"location_id":70}`)
	if got := fieldOf(t, rec, decodeError(t, rec)); got != "body.camera_id: does not belong to the chosen location" {
		t.Errorf("move: %q", got)
	}
	rec = callRaw(t, h, http.MethodPatch, ev, staff(), `{"location_id":70,"camera_id":15,"ends_at":"2027-05-02T00:00:00Z","url":""}`)
	e = decode[StaffEvent](t, rec.Body.Bytes())
	if rec.Code != 200 || e.Location.ID != 70 || e.Camera == nil || e.Camera.ID != 15 || e.EndsAt == nil || e.URL != "" || e.Title != "Rodeo" {
		t.Fatalf("moved: %d %+v", rec.Code, e)
	}
	rec = callRaw(t, h, http.MethodPatch, ev, staff(), `{"camera_id":null,"ends_at":null}`)
	if e = decode[StaffEvent](t, rec.Body.Bytes()); rec.Code != 200 || e.Camera != nil || e.EndsAt != nil {
		t.Fatalf("cleared: %d %+v", rec.Code, e)
	}
	want(t, callRaw(t, h, http.MethodPatch, "/v1/staff/events/99", staff(), `{"title":"y"}`), 404, "patch unknown")

	type list struct {
		Data []StaffEvent `json:"data"`
	}
	if l := decode[list](t, call(t, h, http.MethodGet, "/v1/staff/events", staff(), nil).Body.Bytes()); len(l.Data) != 1 {
		t.Fatalf("list = %+v", l.Data)
	}
	store.flushes()
	want(t, call(t, h, http.MethodDelete, ev, staff(), nil), 204, "delete")
	want(t, call(t, h, http.MethodDelete, ev, staff(), nil), 404, "delete again")
	if got := store.flushes(); got != "events" {
		t.Fatalf("flushed %q", got)
	}
}

func TestAudioStations(t *testing.T) {
	h, store, _ := contentRouter(t)
	rec := call(t, h, http.MethodPost, "/v1/staff/audio-stations", staff(), map[string]any{"name": "Pier Radio", "stream_url": "https://radio.example/pier", "location_id": 7})
	want(t, rec, 201, "create")
	s := decode[StaffAudioStation](t, rec.Body.Bytes())
	if s.Name != "Pier Radio" || !s.Enabled || s.LocationID == nil || *s.LocationID != 7 || s.StateID != nil {
		t.Fatalf("created = %+v", s)
	}
	for name, tc := range map[string]struct {
		body map[string]any
		want string
	}{
		"http":       {map[string]any{"name": "x", "stream_url": "http://radio.example/x"}, "body.stream_url: stream_url must be an https address"},
		"two scopes": {map[string]any{"name": "x", "stream_url": "https://radio.example/x", "state_id": 1, "location_id": 7}, "body: set at most one of state_id, location_id"},
		"no state":   {map[string]any{"name": "x", "stream_url": "https://radio.example/x", "state_id": 42}, "body: state_id or location_id names something that does not exist"},
	} {
		rec := call(t, h, http.MethodPost, "/v1/staff/audio-stations", staff(), tc.body)
		if got := fieldOf(t, rec, decodeError(t, rec)); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	want(t, call(t, h, http.MethodPost, "/v1/staff/audio-stations", staff(), map[string]any{"name": strings.Repeat("n", 81), "stream_url": "https://r.example"}), 422, "long name")

	st := "/v1/staff/audio-stations/1"
	rec = callRaw(t, h, http.MethodPatch, st, staff(), `{"enabled":false,"sort_order":3,"location_id":null,"state_id":1}`)
	if s = decode[StaffAudioStation](t, rec.Body.Bytes()); rec.Code != 200 || s.Enabled || s.SortOrder != 3 || s.LocationID != nil || s.StateID == nil || s.Name != "Pier Radio" {
		t.Fatalf("patched: %d %+v", rec.Code, s)
	}
	want(t, callRaw(t, h, http.MethodPatch, "/v1/staff/audio-stations/9", staff(), `{"enabled":true}`), 404, "patch unknown")
	type list struct {
		Data []StaffAudioStation `json:"data"`
	}
	if l := decode[list](t, call(t, h, http.MethodGet, "/v1/staff/audio-stations", staff(), nil).Body.Bytes()); len(l.Data) != 1 || l.Data[0].Enabled {
		t.Fatalf("list = %+v", l.Data)
	}
	want(t, call(t, h, http.MethodDelete, st, staff(), nil), 204, "delete")
	want(t, call(t, h, http.MethodDelete, st, staff(), nil), 404, "delete again")
	if got := store.flushes(); got != "audio,audio,audio" {
		t.Fatalf("flushed %q", got)
	}
}

func TestSubmissionsInbox(t *testing.T) {
	h, store, _ := contentRouter(t)
	store.con.forms = []db.Submission{
		{SubmissionID: 1, Name: "Ann", Email: "ann@example.com", Message: "Hello", Kind: "contact"},
		{SubmissionID: 2, Name: "Bo", Email: "bo@example.com", Message: "Quote", Kind: "construction", Company: "Bo Build",
			Details: []byte(`{"cameras":4,"power":true}`)},
		{SubmissionID: 3, Name: "Cy", Email: "cy@example.com", Message: "Free?", Kind: "free-camera"},
	}
	type list struct {
		Data []StaffSubmission `json:"data"`
	}
	l := decode[list](t, call(t, h, http.MethodGet, "/v1/staff/submissions", staff(), nil).Body.Bytes())
	if len(l.Data) != 3 || l.Data[0].ID != 3 || l.Data[1].Company != "Bo Build" || l.Data[1].Details["cameras"] != float64(4) || l.Data[2].Details == nil {
		t.Fatalf("list = %+v", l.Data)
	}
	l = decode[list](t, call(t, h, http.MethodGet, "/v1/staff/submissions?kind=construction,free-camera", staff(), nil).Body.Bytes())
	if len(l.Data) != 2 || l.Data[0].Kind != "free-camera" || l.Data[1].Kind != "construction" {
		t.Fatalf("filtered = %+v", l.Data)
	}
	want(t, call(t, h, http.MethodGet, "/v1/staff/submissions?kind="+strings.Repeat("k", 41), staff(), nil), 422, "long kind")
	want(t, call(t, h, http.MethodGet, "/v1/staff/submissions?kind=a,,b", staff(), nil), 422, "empty kind")
	want(t, call(t, h, http.MethodGet, "/v1/staff/submissions?kind=a,b,c,d,e,f,g,h,i,j,k", staff(), nil), 422, "too many kinds")

	rec := call(t, h, http.MethodPatch, "/v1/staff/submissions/2", staff(), map[string]any{"handled": true})
	if s := decode[StaffSubmission](t, rec.Body.Bytes()); rec.Code != 200 || !s.Handled || s.ID != 2 {
		t.Fatalf("handled: %d %+v", rec.Code, s)
	}
	rec = call(t, h, http.MethodPatch, "/v1/staff/submissions/2", staff(), map[string]any{"handled": false})
	if s := decode[StaffSubmission](t, rec.Body.Bytes()); rec.Code != 200 || s.Handled {
		t.Fatalf("unhandled: %d %+v", rec.Code, s)
	}
	want(t, call(t, h, http.MethodPatch, "/v1/staff/submissions/2", staff(), map[string]any{}), 422, "no flag")
	want(t, call(t, h, http.MethodPatch, "/v1/staff/submissions/9", staff(), map[string]any{"handled": true}), 404, "unknown")
	if got := store.flushes(); got != "" {
		t.Fatalf("the inbox flushed %q; nothing public depends on it", got)
	}
}

func TestStreams(t *testing.T) {
	h, _, sa := contentRouter(t)
	type list struct {
		Data []Stream `json:"data"`
	}
	l := decode[list](t, call(t, h, http.MethodGet, "/v1/staff/streams", staff(), nil).Body.Bytes())
	if len(l.Data) != 1 || l.Data[0].ID != "abc-1" || l.Data[0].Status != "running" || l.Data[0].RuntimeSeconds != 90 || l.Data[0].FPS != 25 {
		t.Fatalf("list = %+v", l.Data)
	}
	rec := call(t, h, http.MethodGet, "/v1/staff/streams/abc-1", staff(), nil)
	if s := decode[Stream](t, rec.Body.Bytes()); rec.Code != 200 || s.HLSURL == "" || s.Name != "Pier" {
		t.Fatalf("get: %d %+v", rec.Code, s)
	}
	want(t, call(t, h, http.MethodGet, "/v1/staff/streams/nope", staff(), nil), 404, "get unknown")
	want(t, call(t, h, http.MethodGet, "/v1/staff/streams/a%20b", staff(), nil), 422, "bad id")

	rec = call(t, h, http.MethodPost, "/v1/staff/streams", staff(), map[string]any{"name": " Dock ", "rtsp_url": "rtsp://cam.example.com/1"})
	if s := decode[Stream](t, rec.Body.Bytes()); rec.Code != 201 || s.ID != "new-1" || s.Status != "created" || s.Name != "Dock" {
		t.Fatalf("create: %d %+v", rec.Code, s)
	}
	for name, body := range map[string]map[string]any{
		"not rtsp": {"name": "x", "rtsp_url": "https://cam.example.com/1"}, "blank name": {"name": "  ", "rtsp_url": "rtsp://cam.example.com/1"},
		"no url": {"name": "x"},
	} {
		want(t, call(t, h, http.MethodPost, "/v1/staff/streams", staff(), body), 422, name)
	}
	if len(sa.calls) != 1 || sa.calls[0] != "create Dock rtsp://cam.example.com/1" {
		t.Fatalf("calls = %q", sa.calls)
	}

	rec = call(t, h, http.MethodPost, "/v1/staff/streams/abc-1/restart", staff(), nil)
	if s := decode[Stream](t, rec.Body.Bytes()); rec.Code != 200 || s.Status != "restarting" {
		t.Fatalf("restart: %d %+v", rec.Code, s)
	}
	want(t, call(t, h, http.MethodPost, "/v1/staff/streams/nope/restart", staff(), nil), 404, "restart unknown")
	want(t, call(t, h, http.MethodDelete, "/v1/staff/streams/abc-1", staff(), nil), 204, "delete")
	want(t, call(t, h, http.MethodDelete, "/v1/staff/streams/abc-1", staff(), nil), 404, "delete again")

	// The streaming server failing is a 502 with a fixed message, never its cause.
	sa.down = errors.New("dial tcp 10.0.0.5:8080: connection refused")
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/v1/staff/streams"}, {http.MethodGet, "/v1/staff/streams/new-1"},
		{http.MethodDelete, "/v1/staff/streams/new-1"}, {http.MethodPost, "/v1/staff/streams/new-1/restart"},
	} {
		rec := call(t, h, c.method, c.path, staff(), nil)
		if e := decodeError(t, rec); rec.Code != 502 || e.Code != "upstream_failed" || strings.Contains(e.Message, "10.0.0.5") {
			t.Errorf("%s %s while down: %d %+v", c.method, c.path, rec.Code, e)
		}
	}
	sa.down = ErrStreamExists
	want(t, call(t, h, http.MethodPost, "/v1/staff/streams", staff(), map[string]any{"name": "x", "rtsp_url": "rtsp://cam.example.com/1"}), 409, "exists")
}

// Without a streaming server every stream operation is 503; without the
// content rules a write is 503 and nothing is written, while reads still work.
func TestContentWithoutItsDependencies(t *testing.T) {
	h, store, _ := contentRouter(t, func(d *Deps) { d.StreamAdmin, d.Content = nil, ContentRules{} })
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/v1/staff/streams"}, {http.MethodPost, "/v1/staff/streams"}, {http.MethodGet, "/v1/staff/streams/abc-1"},
		{http.MethodDelete, "/v1/staff/streams/abc-1"}, {http.MethodPost, "/v1/staff/streams/abc-1/restart"},
	} {
		rec := call(t, h, c.method, c.path, staff(), map[string]any{"name": "x", "rtsp_url": "rtsp://cam.example.com/1"})
		if e := decodeError(t, rec); rec.Code != 503 || e.Code != "unavailable" {
			t.Errorf("%s %s: %d %+v", c.method, c.path, rec.Code, e)
		}
	}
	for path, body := range map[string]map[string]any{
		"/v1/staff/ads":            {"name": "x", "video_url": "https://a.example/v.mp4"},
		"/v1/staff/posts":          {"title": "x"},
		"/v1/staff/events":         {"title": "x", "starts_at": "2027-05-01T15:00:00Z", "location_id": 7},
		"/v1/staff/audio-stations": {"name": "x", "stream_url": "https://r.example/x"},
	} {
		want(t, call(t, h, http.MethodPost, path, staff(), body), 503, path)
		want(t, call(t, h, http.MethodGet, path, staff(), nil), 200, "list "+path)
	}
	if store.con.seq != 0 || store.flushes() != "" {
		t.Fatal("a write without rules went through")
	}
}
