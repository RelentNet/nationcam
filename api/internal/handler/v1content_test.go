package handler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

func i32(v int32) *int32 { return &v }

// The rules /api/v1's content admin runs are the unversioned routes' own
// validate methods: what they refuse is refused, and what they tidy reaches
// the row v1 writes.
func TestV1ContentRulesAreTheUnversionedChecks(t *testing.T) {
	rules := v1ContentRules()
	at := func(s string) pgtype.Timestamptz {
		ts, _ := time.Parse(time.RFC3339, s)
		return pgtype.Timestamptz{Time: ts, Valid: true}
	}

	// Ads.
	ad := db.CreateAdParams{Name: "Bait", VideoUrl: "https://cdn.example/a.mp4", HtmlCode: "<b>x</b>", Placement: "left", Enabled: true}
	if msg := rules.Ad(&ad); msg != "" || ad.Type != "preroll_video" || ad.HtmlCode != "" || ad.Placement != "" || ad.Weight != 1 {
		t.Errorf("pre-roll: %q %+v", msg, ad)
	}
	banner := db.CreateAdParams{Name: "Bait", Type: "banner_html", VideoUrl: "https://cdn.example/a.mp4", HtmlCode: "<b>x</b>", Placement: "left", Weight: 3}
	if msg := rules.Ad(&banner); msg != "" || banner.VideoUrl != "" || banner.Weight != 3 {
		t.Errorf("banner: %q %+v", msg, banner)
	}
	for want, p := range map[string]db.CreateAdParams{
		"name is required":      {VideoUrl: "https://a.example/v.mp4"},
		"video_url is required": {Name: "x"},
		"video_url must be":     {Name: "x", VideoUrl: "javascript:alert(1)"},
		"placement must be":     {Name: "x", Type: "banner_html", HtmlCode: "<i/>"},
		"click_url must be":     {Name: "x", VideoUrl: "https://a.example/v.mp4", ClickUrl: "data:x"},
		"set at most one of":    {Name: "x", VideoUrl: "https://a.example/v.mp4", StateID: i32(1), VideoID: i32(2)},
		"ends_at must be after": {Name: "x", VideoUrl: "https://a.example/v.mp4", StartsAt: at("2027-01-02T00:00:00Z"), EndsAt: at("2027-01-01T00:00:00Z")},
		"type must be":          {Name: "x", Type: "popup"},
	} {
		if msg := rules.Ad(&p); !strings.HasPrefix(msg, want) {
			t.Errorf("ad: %q, want it to start %q", msg, want)
		}
	}

	// Field notes: publishing fills published_at the first time only.
	post := db.CreatePostParams{Title: "  Storm season  ", Excerpt: " x "}
	if msg := rules.Post(&post); msg != "" || post.Title != "Storm season" || post.Excerpt != "x" || post.Status != "draft" || post.PublishedAt.Valid {
		t.Errorf("draft: %q %+v", msg, post)
	}
	post.Status = "published"
	if msg := rules.Post(&post); msg != "" || !post.PublishedAt.Valid || time.Since(post.PublishedAt.Time) > time.Minute {
		t.Errorf("published: %q %+v", msg, post.PublishedAt)
	}
	first := at("2026-01-01T00:00:00Z")
	post.PublishedAt = first
	for _, status := range []string{"draft", "published"} {
		post.Status = status
		if msg := rules.Post(&post); msg != "" || !post.PublishedAt.Time.Equal(first.Time) {
			t.Errorf("%s again: %q published_at moved to %v", status, msg, post.PublishedAt.Time)
		}
	}
	for want, p := range map[string]db.CreatePostParams{
		"title is required":  {Title: "  "},
		"status must be":     {Title: "x", Status: "scheduled"},
		"cover_url must be":  {Title: "x", CoverUrl: "/etc/passwd"},
		"set at most one of": {Title: "x", StateID: i32(1), SublocationID: i32(2)},
		"body_md is too":     {Title: "x", BodyMd: strings.Repeat("b", postBodyMaxLen+1)},
	} {
		if msg := rules.Post(&p); !strings.HasPrefix(msg, want) {
			t.Errorf("post: %q, want it to start %q", msg, want)
		}
	}

	// Events.
	start := time.Date(2027, 5, 1, 15, 0, 0, 0, time.UTC)
	ev := db.CreateEventParams{Title: " Rodeo ", StartsAt: start, Url: pgtype.Text{String: " https://rodeo.example ", Valid: true}, SublocationID: 7}
	if msg := rules.Event(&ev); msg != "" || ev.Title != "Rodeo" || ev.Url.String != "https://rodeo.example" {
		t.Errorf("event: %q %+v", msg, ev)
	}
	for want, p := range map[string]db.CreateEventParams{
		"title is required":     {StartsAt: start, SublocationID: 7},
		"starts_at is required": {Title: "x", SublocationID: 7},
		"ends_at must be after": {Title: "x", StartsAt: start, EndsAt: pgtype.Timestamptz{Time: start, Valid: true}, SublocationID: 7},
		"url must be":           {Title: "x", StartsAt: start, Url: pgtype.Text{String: "ftp://x", Valid: true}, SublocationID: 7},
	} {
		if msg := rules.Event(&p); !strings.HasPrefix(msg, want) {
			t.Errorf("event: %q, want it to start %q", msg, want)
		}
	}

	// Audio stations.
	st := db.CreateAudioStationParams{Name: " Pier Radio ", StreamUrl: "https://radio.example/pier", Enabled: true}
	if msg := rules.AudioStation(&st); msg != "" || st.Name != "Pier Radio" {
		t.Errorf("station: %q %+v", msg, st)
	}
	for want, p := range map[string]db.CreateAudioStationParams{
		"name is required":   {StreamUrl: "https://r.example/x"},
		"stream_url must be": {Name: "x", StreamUrl: "http://r.example/x"},
		"set at most one of": {Name: "x", StreamUrl: "https://r.example/x", StateID: i32(1), SublocationID: i32(2)},
	} {
		if msg := rules.AudioStation(&p); !strings.HasPrefix(msg, want) {
			t.Errorf("station: %q, want it to start %q", msg, want)
		}
	}
}

// /api/v1's streams are the /streams handlers run in-process against the
// streaming server.
func TestV1StreamAdminRunsTheStreamsHandlers(t *testing.T) {
	if v1StreamAdmin(nil) != nil {
		t.Fatal("no streaming server must be a nil StreamAdmin")
	}
	fr := newFakeRestreamer(t)
	admin := v1StreamAdmin(fr.client())
	ctx := context.Background()

	s, err := admin.Create(ctx, "Dock", "rtsp://cam.example.com/1")
	if err != nil || s.ID == "" || s.Name != "Dock" || s.Status != "created" || !strings.HasSuffix(s.HLSURL, "/memfs/"+s.ID+".m3u8") {
		t.Fatalf("create: %v %+v", err, s)
	}
	if !fr.has(s.ID) {
		t.Fatal("the stream was not made on the streaming server")
	}
	if err := admin.Delete(ctx, s.ID); err != nil || fr.has(s.ID) {
		t.Fatalf("delete: %v, still there %v", err, fr.has(s.ID))
	}
	if err := admin.Delete(ctx, s.ID); !errors.Is(err, apiv1.ErrStreamNotFound) {
		t.Errorf("delete again: %v, want ErrStreamNotFound", err)
	}
	if _, err := admin.Restart(ctx, "nope"); !errors.Is(err, apiv1.ErrStreamNotFound) {
		t.Errorf("restart unknown: %v, want ErrStreamNotFound", err)
	}
	// A refusal the handler words itself comes back as a plain failure.
	if _, err := admin.Create(ctx, "Dock", "https://not-rtsp.example"); err == nil || errors.Is(err, apiv1.ErrStreamNotFound) {
		t.Errorf("bad source: %v", err)
	}
}
