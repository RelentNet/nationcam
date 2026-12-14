package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"github.com/brandon-relentnet/nationcam/api/internal/lightning"
)

// The catalogue's readings are the unversioned handlers run in-process: the
// slug must reach them, and what they answer must fit the v1 shape.
func TestV1LocationFeedRunsTheUnversionedHandlers(t *testing.T) {
	now := time.Date(2026, 9, 27, 20, 0, 0, 0, time.UTC)
	site := func(_ context.Context, slug string) (float64, float64, bool, error) {
		return testLat, testLon, slug == "venice-marina", nil
	}
	fresh := lightning.NewStore()
	fresh.MarkFetched(now)
	echo := func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, map[string]string{"n": "x"}) }
	feedWith := func(store *lightning.Store) func(context.Context, string, string) (int, []byte) {
		return v1LocationFeed(echo, echo, getLightning(site, store, func() time.Time { return now }), echo)
	}

	status, body := feedWith(fresh)(context.Background(), apiv1.FeedLightning, "venice-marina")
	var l apiv1.Lightning
	if err := json.Unmarshal(body, &l); status != http.StatusOK || err != nil || l.Status != "clear" || l.Source == "" || l.UpdatedAt != "2026-09-27T20:00:00Z" || l.NearestMi != nil {
		t.Fatalf("lightning: %d %v %+v (%s)", status, err, l, body)
	}
	if status, _ := feedWith(fresh)(context.Background(), apiv1.FeedLightning, "nowhere"); status != http.StatusNotFound {
		t.Errorf("unknown location: %d, want 404", status)
	}
	// A stale or missing feed is 503, never a false clear.
	if status, _ := feedWith(nil)(context.Background(), apiv1.FeedLightning, "venice-marina"); status != http.StatusServiceUnavailable {
		t.Errorf("no store: %d, want 503", status)
	}
	if status, _ := feedWith(fresh)(context.Background(), "tides", "venice-marina"); status != http.StatusInternalServerError {
		t.Errorf("unknown feed: %d, want 500", status)
	}
}

func TestV1AudioStationsPassTheCamera(t *testing.T) {
	var asked []string
	stations := v1AudioStations(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.RawQuery)
		writeJSON(w, http.StatusOK, []audioStation{{Name: "Pier Radio", Shortcode: "db-3", StreamURL: "https://radio.example/pier"}})
	})
	got := stations(context.Background(), 12)
	if len(got) != 1 || got[0].Name != "Pier Radio" || got[0].Shortcode != "db-3" || got[0].StreamURL != "https://radio.example/pier" {
		t.Errorf("stations = %+v", got)
	}
	stations(context.Background(), 0)
	if strings.Join(asked, "|") != "video_id=12|" {
		t.Errorf("asked = %q", asked)
	}
	down := v1AudioStations(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadRequest) })
	if got := down(context.Background(), 1); got != nil {
		t.Errorf("a failing source = %+v, want none", got)
	}
}

func TestV1CheckSubmissionIsThePublicFormsRules(t *testing.T) {
	row, problem := v1CheckSubmission(apiv1.Submission{
		Name: "  Ann  ", Email: " ann@example.com ", Message: " hello ", Company: " Acme ",
		Details: map[string]any{"cameras": 2, "power": true, "views": []any{"north", "gate"}},
	})
	if problem != "" || row.Name != "Ann" || row.Email != "ann@example.com" || row.Message != "hello" || row.Kind != "contact" || row.Company != "Acme" {
		t.Fatalf("row = %+v, problem %q", row, problem)
	}
	if string(row.Details) != `{"cameras":2,"power":true,"views":["north","gate"]}` {
		t.Errorf("details = %s", row.Details)
	}
	if row, _ := v1CheckSubmission(apiv1.Submission{Name: "A", Email: "a@b", Message: "m", Kind: "construction"}); row.Kind != "construction" || string(row.Details) != "{}" {
		t.Errorf("row = %+v", row)
	}
	for want, s := range map[string]apiv1.Submission{
		"name is required":    {Email: "a@b", Message: "m"},
		"email is invalid":    {Name: "A", Email: "nope", Message: "m"},
		"message is required": {Name: "A", Email: "a@b", Message: "   "},
		"phone is too long":   {Name: "A", Email: "a@b", Message: "m", Phone: strings.Repeat("1", 41)},
		`details key "Bad Key" is invalid (lowercase letters, digits and underscores, max 40 characters)`: {
			Name: "A", Email: "a@b", Message: "m", Details: map[string]any{"Bad Key": 1}},
		"details value for nested must be a string, number, boolean or list of strings": {
			Name: "A", Email: "a@b", Message: "m", Details: map[string]any{"nested": map[string]any{"a": 1}}},
	} {
		if _, got := v1CheckSubmission(s); got != want {
			t.Errorf("problem = %q, want %q", got, want)
		}
	}
}

func TestV1PosterURL(t *testing.T) {
	if got := v1PosterURL(7, "https://streamer.example/memfs/abc-123.m3u8", ""); got != "/api/hls/7/poster.jpg" {
		t.Errorf("a camera on the streaming server: %q", got)
	}
	if got := v1PosterURL(7, "https://elsewhere.example/live.m3u8", ""); got != "" {
		t.Errorf("an outside source: %q", got)
	}
	if got := v1PosterURL(7, "https://elsewhere.example/live.m3u8", "https://elsewhere.example/live.jpg"); got != "/api/hls/7/poster.jpg" {
		t.Errorf("an outside source with a still source: %q", got)
	}
}
