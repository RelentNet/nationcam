package apiv1

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

func TestBackfillLocationWeather(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	store := newFakeStore()
	acct := int32(1)
	store.locs = []db.ListLocationsV1Row{{SublocationID: 7, Name: "Pier", AccountID: &acct, Status: "approved"}}

	type asked struct {
		loc      int32
		from, to time.Time
	}
	var calls []asked
	var answer siteweather.FillResult
	var answerErr error
	var api huma.API
	h := routerFor(t, Deps{Store: store, Now: func() time.Time { return now },
		WeatherBackfill: func(_ context.Context, loc int32, from, to time.Time) (siteweather.FillResult, error) {
			calls = append(calls, asked{loc, from, to})
			return answer, answerErr
		}}, &api)
	const path = "/v1/staff/locations/7/weather/backfill"
	body := func(from, to time.Time) map[string]any {
		return map[string]any{"from": from.Format(time.RFC3339), "to": to.Format(time.RFC3339)}
	}
	day := 24 * time.Hour

	answer = siteweather.FillResult{Sites: 1, Written: 40, Requests: 3, Days: 2, Sources: []siteweather.FillSource{
		{Source: "backfill:nws:KNEW", Missing: 10, Written: 8, Note: siteweather.FillNoteUnanswered},
		{Source: "backfill:open-meteo", Missing: 32, Written: 32},
	}}
	rec := call(t, h, http.MethodPost, path, staff(), body(now.Add(-7*day), now))
	want(t, rec, 200, "backfill")
	got := decode[WeatherBackfill](t, rec.Body.Bytes())
	if got.LocationID != 7 || got.RowsWritten != 40 || got.Requests != 3 || got.DaysRecomputed != 2 || len(got.Sources) != 2 ||
		got.Sources[0] != (WeatherBackfillSource{Source: "backfill:nws:KNEW", Missing: 10, RowsWritten: 8, Note: siteweather.FillNoteUnanswered}) ||
		got.Sources[1].Note != "" {
		t.Errorf("answer = %+v", got)
	}
	if strings.Contains(rec.Body.String(), `"note":""`) {
		t.Errorf("an empty note is sent: %s", rec.Body.String())
	}
	if len(calls) != 1 || calls[0].loc != 7 || !calls[0].from.Equal(now.Add(-7*day)) || !calls[0].to.Equal(now) {
		t.Fatalf("fill asked = %+v", calls)
	}

	// Refused before anything is fetched.
	calls = nil
	for what, tc := range map[string]struct {
		path   string
		body   map[string]any
		status int
	}{
		"to before from":      {path, body(now, now.Add(-day)), 422},
		"an empty span":       {path, body(now, now), 422},
		"past 92 days":        {path, body(now.Add(-93*day), now), 422},
		"in the future":       {path, body(now.Add(-day), now.Add(time.Hour)), 422},
		"not a time":          {path, map[string]any{"from": "yesterday", "to": now.Format(time.RFC3339)}, 422},
		"an unknown location": {"/v1/staff/locations/99/weather/backfill", body(now.Add(-day), now), 404},
	} {
		if rec := call(t, h, http.MethodPost, tc.path, staff(), tc.body); rec.Code != tc.status {
			t.Errorf("%s: %d, want %d: %s", what, rec.Code, tc.status, rec.Body.String())
		}
	}
	if len(calls) != 0 {
		t.Fatalf("a refused request was filled: %+v", calls)
	}
	// 92 days back exactly is allowed.
	if rec := call(t, h, http.MethodPost, path, staff(), body(now.Add(-92*day), now)); rec.Code != 200 {
		t.Errorf("92 days: %d", rec.Code)
	}

	// The fill's own refusals.
	for err, status := range map[error]int{
		siteweather.ErrNotRecorded: 409, siteweather.ErrFillRunning: 503, siteweather.ErrCannotFill: 503,
		errors.New("pq: relation site_observations is locked at 10.0.0.5"): 500,
	} {
		answerErr = err
		rec := call(t, h, http.MethodPost, path, staff(), body(now.Add(-day), now))
		if rec.Code != status {
			t.Errorf("%v: %d, want %d", err, rec.Code, status)
		}
		if strings.Contains(rec.Body.String(), "10.0.0.5") || strings.Contains(rec.Body.String(), "pq:") {
			t.Errorf("the error's text reached the answer: %s", rec.Body.String())
		}
	}
	answerErr = nil

	// Staff only: no credential, a member and a token are refused.
	tok := mustCreate(t, h, TokenScopes...).Token
	calls = nil
	for who, tc := range map[string]struct {
		headers map[string]string
		status  int
	}{
		"no credential": {nil, 401},
		"a member":      {as("alice"), 403},
		"a token":       {bearer(tok), 403},
	} {
		if rec := call(t, h, http.MethodPost, path, tc.headers, body(now.Add(-day), now)); rec.Code != tc.status {
			t.Errorf("as %s: %d, want %d", who, rec.Code, tc.status)
		}
	}
	if len(calls) != 0 {
		t.Fatal("a refused caller started a fill")
	}
	op := api.OpenAPI().Paths["/staff/locations/{location_id}/weather/backfill"].Post
	if op == nil || op.OperationID != "backfill-location-weather" || op.Tags[0] != "Staff" || op.Extensions["x-session-only"] != true {
		t.Fatalf("backfill-location-weather in the spec = %+v", op)
	}

	// Rate limited, after the checks above (which used some of the hour).
	limited := false
	for i := 0; i < backfillsPerHour+1; i++ {
		if rec := call(t, h, http.MethodPost, path, staff(), body(now.Add(-day), now)); rec.Code == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Error("never rate limited")
	}
}

func TestBackfillWithoutAFillIs503(t *testing.T) {
	store := newFakeStore()
	store.locs = []db.ListLocationsV1Row{{SublocationID: 7, Name: "Pier", Status: "approved"}}
	h := routerFor(t, Deps{Store: store})
	rec := call(t, h, http.MethodPost, "/v1/staff/locations/7/weather/backfill", staff(),
		map[string]any{"from": time.Now().Add(-time.Hour).Format(time.RFC3339), "to": time.Now().Format(time.RFC3339)})
	want(t, rec, 503, "no fill")
}
