package apiv1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// ── The stored history, in memory ────────────────────────────────────

func (f *fakeStore) GetSiteWeatherMeta(_ context.Context, id int32) (db.GetSiteWeatherMetaRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	tz, ok := f.siteZones[id]
	if !ok {
		return db.GetSiteWeatherMetaRow{}, pgx.ErrNoRows
	}
	return db.GetSiteWeatherMetaRow{SublocationID: id, Timezone: pgtype.Text{String: tz, Valid: tz != ""}}, nil
}

// ListSiteObservationsPage applies the SQL's rules: one location, the span
// open at its start and closed at its end, the source, the key after which
// the page starts, the order and the limit.
func (f *fakeStore) ListSiteObservationsPage(_ context.Context, arg db.ListSiteObservationsPageParams) ([]db.ListSiteObservationsPageRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.obsReads++
	out := []db.ListSiteObservationsPageRow{}
	for _, r := range f.history {
		switch {
		case r.SublocationID != arg.LocationID, !r.ObservedAt.After(arg.Since), r.ObservedAt.After(arg.Until):
			continue
		case arg.Source.Valid && r.Source != arg.Source.String:
			continue
		case arg.AfterAt.Valid && (r.ObservedAt.Before(arg.AfterAt.Time) || (r.ObservedAt.Equal(arg.AfterAt.Time) && r.Source <= arg.AfterSource)):
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(a, b int) bool {
		if !out[a].ObservedAt.Equal(out[b].ObservedAt) {
			return out[a].ObservedAt.Before(out[b].ObservedAt)
		}
		return out[a].Source < out[b].Source
	})
	if int(arg.RowLimit) < len(out) {
		out = out[:arg.RowLimit]
	}
	return out, nil
}

func (f *fakeStore) ListSiteAlertHistory(_ context.Context, arg db.ListSiteAlertHistoryParams) ([]db.SiteAlert, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []db.SiteAlert{}
	for _, a := range f.alertSpans {
		begins := a.FirstSeenAt
		if a.Onset.Valid && a.Onset.Time.Before(begins) {
			begins = a.Onset.Time
		}
		switch {
		case a.SublocationID != arg.LocationID, begins.After(arg.Until), a.LastSeenAt.Before(arg.Since):
			continue
		case arg.BeforeSeen.Valid && (a.FirstSeenAt.After(arg.BeforeSeen.Time) || (a.FirstSeenAt.Equal(arg.BeforeSeen.Time) && a.AlertID >= arg.BeforeID)):
			continue
		}
		out = append(out, db.SiteAlert{SublocationID: a.SublocationID, Source: "nws", AlertID: a.AlertID, Event: a.Event,
			Severity: a.Severity, Headline: a.Event + " headline", Onset: a.Onset, Ends: a.Ends, FirstSeenAt: a.FirstSeenAt, LastSeenAt: a.LastSeenAt})
	}
	sort.Slice(out, func(a, b int) bool {
		if !out[a].FirstSeenAt.Equal(out[b].FirstSeenAt) {
			return out[a].FirstSeenAt.After(out[b].FirstSeenAt)
		}
		return out[a].AlertID > out[b].AlertID
	})
	if int(arg.RowLimit) < len(out) {
		out = out[:arg.RowLimit]
	}
	return out, nil
}

func (f *fakeStore) ListSiteDays(_ context.Context, arg db.ListSiteDaysParams) ([]db.SiteDay, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []db.SiteDay{}
	for _, d := range f.siteDays {
		if d.SublocationID == arg.LocationID && !d.Day.Time.Before(arg.FromDay.Time) && !d.Day.Time.After(arg.ToDay.Time) {
			out = append(out, d)
		}
	}
	return out, nil
}

func (f *fakeStore) GetAccountWeatherDayRules(_ context.Context, id int32) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[id]; !ok {
		return nil, pgx.ErrNoRows
	}
	return f.dayRules[id], nil
}

func (f *fakeStore) SetAccountWeatherDayRules(_ context.Context, arg db.SetAccountWeatherDayRulesParams) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.apiAccess[arg.AccountID]; !ok {
		return 0, nil
	}
	if f.dayRules == nil {
		f.dayRules = map[int32]json.RawMessage{}
	}
	if arg.Rules == nil {
		delete(f.dayRules, arg.AccountID)
	} else {
		f.dayRules[arg.AccountID] = arg.Rules
	}
	return 1, nil
}

// ── Rig ──────────────────────────────────────────────────────────────

func f4v(v float64) pgtype.Float4 { return pgtype.Float4{Float32: float32(v), Valid: true} }

// sample is one good model sample of a location ending at at.
func histSample(loc int32, at time.Time, mut ...func(*db.ListSiteObservationsPageRow)) db.ListSiteObservationsPageRow {
	interval := int32(900)
	r := db.ListSiteObservationsPageRow{SublocationID: loc, Source: siteweather.SourceOpenMeteo, Kind: siteweather.KindModel,
		ObservedAt: at, RecordedAt: at.Add(20 * time.Second), Status: "ok",
		TempF: f4v(60), WindMph: f4v(5), GustMph: f4v(9), PrecipIn: f4v(0), PrecipIntervalS: &interval,
		WeatherCode: pgtype.Int2{Int16: 3, Valid: true}}
	for _, m := range mut {
		m(&r)
	}
	return r
}

func glmSample(loc int32, at time.Time, alertMin int16) db.ListSiteObservationsPageRow {
	return db.ListSiteObservationsPageRow{SublocationID: loc, Source: siteweather.SourceGLM, Kind: siteweather.KindObserved,
		ObservedAt: at, RecordedAt: at, Status: "ok", LightningStatus: pgtype.Text{String: "clear", Valid: true},
		LightningAlertMin: pgtype.Int2{Int16: alertMin, Valid: true}, LightningCautionMin: pgtype.Int2{Int16: alertMin, Valid: true}}
}

// fill stores n quarter-hour samples of a source kind after from.
func fill(s *siteHarness, from time.Time, n int, make func(time.Time) db.ListSiteObservationsPageRow) {
	for i := 1; i <= n; i++ {
		s.store.history = append(s.store.history, make(from.Add(time.Duration(i)*15*time.Minute)))
	}
}

// The three history operations of one location, as paths under it.
var historyOps = []string{"/observations", "/alerts/history", "/weather-days"}

type obsList struct {
	Data       []Observation `json:"data"`
	NextCursor string        `json:"next_cursor"`
	Note       string        `json:"note"`
}

type alertList struct {
	Data       []AlertRecord `json:"data"`
	NextCursor string        `json:"next_cursor"`
	Note       string        `json:"note"`
}

type dayList struct {
	LocationID        int32             `json:"location_id"`
	Timezone          string            `json:"timezone"`
	TimezoneKnown     bool              `json:"timezone_known"`
	Rules             siteweather.Rules `json:"rules"`
	RulesAccountID    *int32            `json:"rules_account_id"`
	RulesDefault      bool              `json:"rules_default"`
	CoverageThreshold float64           `json:"coverage_threshold"`
	Note              string            `json:"note"`
	Data              []WeatherDay      `json:"data"`
}

func chicago(t *testing.T) *time.Location {
	t.Helper()
	tz, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	return tz
}

// historyHarness is the site harness with location 7 in Chicago and one
// sample stored, so "something was recorded" is true where a test needs it.
func historyHarness(t *testing.T) *siteHarness {
	s := newSiteHarness(t)
	s.store.siteZones = map[int32]string{7: "America/Chicago", 70: "America/Chicago"}
	return s
}

// ── Who is answered ──────────────────────────────────────────────────

func TestSiteHistoryForThoseWhoMaySee(t *testing.T) {
	s := historyHarness(t)
	tok := s.tokenFor(t, 1, "alice", "read:weather")
	for who, hdr := range map[string]map[string]string{"admin": as("alice"), "viewer": as("victor"), "token": tok, "staff": staff()} {
		for _, op := range historyOps {
			rec := s.get(t, hdr, "/locations/7"+op)
			if rec.Code != http.StatusOK {
				t.Errorf("%s %s: %d %s", who, op, rec.Code, rec.Body.String())
			}
			if cc := rec.Header().Get("Cache-Control"); cc != sitePrivateCache {
				t.Errorf("%s %s: Cache-Control = %q", who, op, cc)
			}
		}
	}
	if s.askedCount() != 0 {
		t.Errorf("a history read asked a weather service: %v", s.asked)
	}
	// Never recorded: empty lists with a note, not an error; and a location
	// with no coordinates is answered the same way (its record is its record).
	for _, loc := range []int{7, 71} {
		o := decode[obsList](t, s.get(t, as("alice"), fmt.Sprintf("/locations/%d/observations", loc)).Body.Bytes())
		a := decode[alertList](t, s.get(t, as("alice"), fmt.Sprintf("/locations/%d/alerts/history", loc)).Body.Bytes())
		d := decode[dayList](t, s.get(t, as("alice"), fmt.Sprintf("/locations/%d/weather-days", loc)).Body.Bytes())
		if o.Data == nil || len(o.Data) != 0 || o.Note != noteNothingRecorded {
			t.Errorf("location %d observations = %+v", loc, o)
		}
		if a.Data == nil || len(a.Data) != 0 || a.Note == "" {
			t.Errorf("location %d alert history = %+v", loc, a)
		}
		if d.Data == nil || len(d.Data) != 0 || d.Note != noteNothingRecorded {
			t.Errorf("location %d weather days = %+v", loc, d)
		}
	}
}

// Everyone who may not see a location is answered exactly as for an id that
// does not exist, and is shown nothing stored for it.
func TestSiteHistoryHidesWhatTheCallerMayNotSee(t *testing.T) {
	s := historyHarness(t)
	fill(s, testNow.Add(-6*time.Hour), 8, func(at time.Time) db.ListSiteObservationsPageRow { return histSample(7, at) })
	s.store.picks["victor"] = []int32{14} // victor: location 70 only
	other := s.tokenFor(t, 2, "bob", "read:weather", "read:locations")
	outsiders := map[string]struct {
		hdr map[string]string
		loc int
	}{
		"member of another account":   {as("bob"), 7},
		"another account's token":     {other, 7},
		"restricted viewer, not here": {as("victor"), 7},
		"signed in, no account":       {as("nobody"), 7},
		"member, a staff location":    {as("alice"), 90},
		"own token, a staff location": {s.tokenFor(t, 1, "alice", "read:weather"), 90},
	}
	for who, o := range outsiders {
		for _, op := range historyOps {
			got := s.get(t, o.hdr, fmt.Sprintf("/locations/%d%s", o.loc, op))
			unknown := s.get(t, o.hdr, "/locations/424242"+op)
			if got.Code != http.StatusNotFound {
				t.Errorf("%s %s: %d %s, want 404", who, op, got.Code, got.Body.String())
			}
			if sameRefusal(got) != sameRefusal(unknown) {
				t.Errorf("%s %s: a location that exists and one that does not are told apart:\n exists  %s\n unknown %s", who, op, sameRefusal(got), sameRefusal(unknown))
			}
			if strings.Contains(got.Body.String(), "open-meteo") || strings.Contains(got.Body.String(), "Chicago") {
				t.Errorf("%s %s: the refusal carries something stored: %s", who, op, got.Body.String())
			}
		}
	}
	// The restricted viewer still reads the location that holds his camera.
	for _, op := range historyOps {
		if rec := s.get(t, as("victor"), "/locations/70"+op); rec.Code != http.StatusOK {
			t.Errorf("restricted viewer, his own location %s: %d %s", op, rec.Code, rec.Body.String())
		}
	}
	// The rules of an account: not a member, and no such account, are one answer.
	for who, hdr := range map[string]map[string]string{"member of another account": as("bob"), "another account's token": other, "signed in, no account": as("nobody")} {
		got, unknown := s.get(t, hdr, "/accounts/1/weather-day-rules"), s.get(t, hdr, "/accounts/424242/weather-day-rules")
		if got.Code != http.StatusNotFound || sameRefusal(got) != sameRefusal(unknown) {
			t.Errorf("%s: rules: %s vs %s", who, sameRefusal(got), sameRefusal(unknown))
		}
		put := call(t, s.h, http.MethodPut, "/v1/accounts/1/weather-day-rules", hdr, map[string]any{"rules": nil})
		if put.Code == http.StatusOK || len(s.store.dayRules) != 0 {
			t.Errorf("%s set another account's rules: %d %s", who, put.Code, put.Body.String())
		}
	}
	if rec := s.get(t, staff(), "/accounts/424242/weather-day-rules"); rec.Code != http.StatusNotFound {
		t.Errorf("staff, no such account: %d", rec.Code)
	}
}

func TestSiteHistoryNeedsTheScope(t *testing.T) {
	s := historyHarness(t)
	tok := s.tokenFor(t, 1, "alice", "read:locations", "write:locations", "read:cameras", "read:archive")
	paths := []string{"/accounts/1/weather-day-rules"}
	for _, op := range historyOps {
		paths = append(paths, "/locations/7"+op)
	}
	for _, p := range paths {
		rec := s.get(t, tok, p)
		if rec.Code != http.StatusForbidden || decodeError(t, rec).Code != "forbidden" {
			t.Errorf("%s without read:weather: %d %s", p, rec.Code, rec.Body.String())
		}
	}
	if rec := s.get(t, nil, "/locations/7/weather-days"); rec.Code != http.StatusUnauthorized {
		t.Errorf("no credential: %d", rec.Code)
	}
	// Setting the rules takes both scopes.
	body := map[string]any{"rules": map[string]any{"rain_in": 0.25}}
	for _, scopes := range [][]string{{"read:weather"}, {"write:locations"}} {
		rec := call(t, s.h, http.MethodPut, "/v1/accounts/1/weather-day-rules", s.tokenFor(t, 1, "alice", scopes...), body)
		if rec.Code != http.StatusForbidden {
			t.Errorf("set with only %v: %d %s", scopes, rec.Code, rec.Body.String())
		}
	}
	if len(s.store.dayRules) != 0 {
		t.Fatalf("rules were stored without the scopes")
	}
	if rec := call(t, s.h, http.MethodPut, "/v1/accounts/1/weather-day-rules", s.tokenFor(t, 1, "alice", "read:weather", "write:locations"), body); rec.Code != http.StatusOK {
		t.Errorf("set with both scopes: %d %s", rec.Code, rec.Body.String())
	}
}

// A private location of an account whose service is off: its members and
// its token are refused with the reason; staff are served; a public
// location of the same account is not affected.
func TestSiteHistoryFrozenAccount(t *testing.T) {
	for name, freeze := range offStates() {
		s := historyHarness(t)
		tok := s.tokenFor(t, 1, "alice", "read:weather")
		fill(s, testNow.Add(-6*time.Hour), 8, func(at time.Time) db.ListSiteObservationsPageRow { return histSample(7, at) })
		s.store.setBilling(1, freeze)
		for _, op := range historyOps {
			for who, hdr := range map[string]map[string]string{"admin": as("alice"), "viewer": as("victor"), "token": tok} {
				rec := s.get(t, hdr, "/locations/7"+op)
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), billing.FrozenViewing) {
					t.Errorf("%s: %s %s: %d %s, want 403 with the reason", name, who, op, rec.Code, rec.Body.String())
				}
				if strings.Contains(rec.Body.String(), "open-meteo") {
					t.Errorf("%s: %s %s: a frozen answer carries a sample", name, who, op)
				}
				if rec := s.get(t, hdr, "/locations/70"+op); rec.Code != http.StatusOK {
					t.Errorf("%s: %s %s at the public location: %d %s", name, who, op, rec.Code, rec.Body.String())
				}
			}
			if rec := s.get(t, staff(), "/locations/7"+op); rec.Code != http.StatusOK {
				t.Errorf("%s: staff %s: %d %s", name, op, rec.Code, rec.Body.String())
			}
			if got, unknown := s.get(t, as("bob"), "/locations/7"+op), s.get(t, as("bob"), "/locations/424242"+op); sameRefusal(got) != sameRefusal(unknown) {
				t.Errorf("%s: an outsider is told the frozen location apart on %s", name, op)
			}
		}
	}
}

// ── Observations ─────────────────────────────────────────────────────

func q(v url.Values) string { return "?" + v.Encode() }

func TestListLocationObservationsPagesAndLimits(t *testing.T) {
	s := historyHarness(t)
	base := testNow.Add(-3 * time.Hour)
	fill(s, base, 5, func(at time.Time) db.ListSiteObservationsPageRow { return histSample(7, at) })
	fill(s, base, 5, func(at time.Time) db.ListSiteObservationsPageRow { return glmSample(7, at, 3) })
	s.store.history = append(s.store.history,
		db.ListSiteObservationsPageRow{SublocationID: 7, Source: "nws:KMSY", Kind: "observed", ObservedAt: base.Add(30 * time.Minute), RecordedAt: base.Add(31 * time.Minute), Status: "failed", Error: siteweather.ReasonTimeout},
		histSample(7, base), // exactly at from: not in the span
		histSample(9, base.Add(15*time.Minute), func(r *db.ListSiteObservationsPageRow) { r.TempF = f4v(-99) }), // another account's
	)
	span := url.Values{"from": {base.Format(time.RFC3339)}, "to": {testNow.Format(time.RFC3339)}}

	var all []Observation
	cursor, pages := "", 0
	for {
		v := url.Values{"limit": {"4"}}
		for k, x := range span {
			v[k] = x
		}
		if cursor != "" {
			v.Set("cursor", cursor)
		}
		rec := s.get(t, as("alice"), "/locations/7/observations"+q(v))
		if rec.Code != http.StatusOK {
			t.Fatalf("page: %d %s", rec.Code, rec.Body.String())
		}
		page := decode[obsList](t, rec.Body.Bytes())
		if len(page.Data) > 4 {
			t.Fatalf("a page of %d", len(page.Data))
		}
		all = append(all, page.Data...)
		pages++
		if cursor = page.NextCursor; cursor == "" {
			break
		}
		if pages > 10 {
			t.Fatal("paging does not end")
		}
	}
	if len(all) != 11 || pages != 3 {
		t.Fatalf("%d rows over %d pages, want 11 over 3", len(all), pages)
	}
	seen := map[string]bool{}
	for i, o := range all {
		key := o.ObservedAt.Format(time.RFC3339) + o.Source
		if seen[key] {
			t.Errorf("row %s returned twice", key)
		}
		seen[key] = true
		if i > 0 && o.ObservedAt.Before(all[i-1].ObservedAt) {
			t.Errorf("rows are not oldest first")
		}
		if o.TempF != nil && *o.TempF == -99 {
			t.Errorf("another location's sample was returned")
		}
	}
	// The shapes: a reading, a lightning sample, a gap row.
	var model, glm, gap *Observation
	for i := range all {
		switch o := &all[i]; {
		case o.Status == "failed":
			gap = o
		case o.Source == siteweather.SourceGLM:
			glm = o
		default:
			model = o
		}
	}
	if model == nil || model.Kind != "model" || *model.TempF != 60 || model.Condition != "Overcast" || *model.PrecipIntervalS != 900 || model.Lightning != nil || model.Backfilled {
		t.Errorf("model row = %+v", model)
	}
	if glm == nil || glm.Lightning == nil || glm.Lightning.Status != "clear" || *glm.Lightning.AlertMinutes != 3 || glm.TempF != nil {
		t.Errorf("lightning row = %+v", glm)
	}
	if gap == nil || gap.Reason != "timeout" || gap.Source != "nws:KMSY" || gap.TempF != nil {
		t.Errorf("gap row = %+v", gap)
	}

	// One source only.
	v := url.Values{"source": {"goes-glm"}}
	for k, x := range span {
		v[k] = x
	}
	if only := decode[obsList](t, s.get(t, as("alice"), "/locations/7/observations"+q(v)).Body.Bytes()); len(only.Data) != 5 || only.NextCursor != "" {
		t.Errorf("source filter: %d rows", len(only.Data))
	}
	// The default span is the last 24 hours.
	if def := decode[obsList](t, s.get(t, as("alice"), "/locations/7/observations").Body.Bytes()); len(def.Data) != 12 {
		t.Errorf("default span: %d rows, want 12", len(def.Data))
	}

	// Limits.
	for name, c := range map[string]struct {
		query string
		code  int
	}{
		"more than 31 days": {q(url.Values{"from": {testNow.Add(-32 * 24 * time.Hour).Format(time.RFC3339)}, "to": {testNow.Format(time.RFC3339)}}), 422},
		"exactly 31 days":   {q(url.Values{"from": {testNow.Add(-31 * 24 * time.Hour).Format(time.RFC3339)}, "to": {testNow.Format(time.RFC3339)}}), 200},
		"backwards":         {q(url.Values{"from": {testNow.Format(time.RFC3339)}, "to": {base.Format(time.RFC3339)}}), 422},
		"limit over 1000":   {"?limit=1001", 422},
		"limit zero":        {"?limit=0", 422},
		"not a time":        {"?from=yesterday", 422},
		"a made-up cursor":  {"?cursor=bm9wZQ", 400},
	} {
		if rec := s.get(t, as("alice"), "/locations/7/observations"+c.query); rec.Code != c.code {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body.String(), c.code)
		}
	}
}

// ── Alert history ────────────────────────────────────────────────────

func TestListLocationAlertHistory(t *testing.T) {
	s := historyHarness(t)
	ts := func(d time.Duration) pgtype.Timestamptz { return pgtype.Timestamptz{Time: testNow.Add(d), Valid: true} }
	for i, ev := range []string{"Heat Advisory", "Flood Watch", "Tornado Warning", "Gale Warning", "Dense Fog Advisory"} {
		seen := testNow.Add(-time.Duration(i+1) * 24 * time.Hour)
		s.store.alertSpans = append(s.store.alertSpans, db.ListSiteAlertsBetweenRow{SublocationID: 7, AlertID: fmt.Sprintf("urn:%d", i), Event: ev, Severity: "Moderate",
			Onset: pgtype.Timestamptz{Time: seen, Valid: true}, Ends: pgtype.Timestamptz{Time: seen.Add(6 * time.Hour), Valid: true}, FirstSeenAt: seen, LastSeenAt: seen.Add(5 * time.Hour)})
	}
	s.store.alertSpans = append(s.store.alertSpans,
		db.ListSiteAlertsBetweenRow{SublocationID: 7, AlertID: "urn:old", Event: "Old", Severity: "Minor", FirstSeenAt: ts(-60 * 24 * time.Hour).Time, LastSeenAt: ts(-59 * 24 * time.Hour).Time},
		db.ListSiteAlertsBetweenRow{SublocationID: 9, AlertID: "urn:theirs", Event: "Theirs", Severity: "Minor", FirstSeenAt: ts(-time.Hour).Time, LastSeenAt: ts(-time.Minute).Time},
	)
	var events []string
	cursor := ""
	for pages := 0; ; pages++ {
		path := "/locations/7/alerts/history?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		page := decode[alertList](t, s.get(t, as("victor"), path).Body.Bytes())
		for _, a := range page.Data {
			events = append(events, a.Event)
			if a.Onset == nil || a.Ends == nil || a.Headline == "" || a.Source != "nws" || a.LastSeenAt.Sub(a.FirstSeenAt) != 5*time.Hour {
				t.Errorf("alert = %+v", a)
			}
		}
		if cursor = page.NextCursor; cursor == "" || pages > 5 {
			break
		}
	}
	if want := []string{"Heat Advisory", "Flood Watch", "Tornado Warning", "Gale Warning", "Dense Fog Advisory"}; !slices.Equal(events, want) {
		t.Errorf("history = %v, want %v (newest first, the default 30 days, this location only)", events, want)
	}
	for name, c := range map[string]struct {
		query string
		code  int
	}{
		"more than 366 days": {q(url.Values{"from": {testNow.Add(-367 * 24 * time.Hour).Format(time.RFC3339)}}), 422},
		"a year":             {q(url.Values{"from": {testNow.Add(-366 * 24 * time.Hour).Format(time.RFC3339)}}), 200},
		"limit over 200":     {"?limit=201", 422},
		"a made-up cursor":   {"?cursor=!!", 400},
	} {
		if rec := s.get(t, as("alice"), "/locations/7/alerts/history"+c.query); rec.Code != c.code {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body.String(), c.code)
		}
	}
	if year := decode[alertList](t, s.get(t, as("alice"), "/locations/7/alerts/history"+q(url.Values{"from": {testNow.Add(-366 * 24 * time.Hour).Format(time.RFC3339)}})).Body.Bytes()); len(year.Data) != 6 {
		t.Errorf("a year of history: %d alerts, want 6", len(year.Data))
	}
}

// ── Weather days ─────────────────────────────────────────────────────

func dayOf(t *testing.T, l dayList, day string) WeatherDay {
	t.Helper()
	for _, d := range l.Data {
		if d.Day == day {
			return d
		}
	}
	t.Fatalf("no %s in %d days", day, len(l.Data))
	return WeatherDay{}
}

func reasonRules(d WeatherDay) []string {
	out := []string{}
	for _, r := range d.WeatherDay.Reasons {
		out = append(out, r.Rule)
	}
	return out
}

// testNow is 2027-03-01 12:00 UTC: 06:00 on 1 March in Chicago.
func TestListLocationWeatherDays(t *testing.T) {
	s := historyHarness(t)
	tz := chicago(t)
	bounds := func(day string) (time.Time, time.Time) {
		from, to, _ := siteweather.DayBounds(day, tz)
		return from, to
	}
	// 28 Feb: fully recorded, rain in the small hours. 27 Feb: thin (40 of 96)
	// and quiet. 26 Feb: fully recorded and quiet. 25 Feb: nothing. Today: so far.
	from28, _ := bounds("2027-02-28")
	fill(s, from28, 96, func(at time.Time) db.ListSiteObservationsPageRow {
		return histSample(7, at, func(r *db.ListSiteObservationsPageRow) {
			if h := at.In(tz).Hour(); h == 2 {
				r.PrecipIn = f4v(0.06)
			}
		})
	})
	fill(s, from28, 96, func(at time.Time) db.ListSiteObservationsPageRow { return glmSample(7, at, 0) })
	from27, _ := bounds("2027-02-27")
	fill(s, from27, 40, func(at time.Time) db.ListSiteObservationsPageRow { return histSample(7, at) })
	fill(s, from27, 96, func(at time.Time) db.ListSiteObservationsPageRow { return glmSample(7, at, 0) })
	from26, _ := bounds("2027-02-26")
	fill(s, from26, 96, func(at time.Time) db.ListSiteObservationsPageRow { return histSample(7, at) })
	fill(s, from26, 96, func(at time.Time) db.ListSiteObservationsPageRow { return glmSample(7, at, 0) })
	today, _ := bounds("2027-03-01")
	fill(s, today, 24, func(at time.Time) db.ListSiteObservationsPageRow { return histSample(7, at) })
	fill(s, today, 24, func(at time.Time) db.ListSiteObservationsPageRow { return glmSample(7, at, 0) })
	s.store.alertSpans = []db.ListSiteAlertsBetweenRow{{SublocationID: 7, AlertID: "a", Event: "Wind Advisory", Severity: "Minor",
		FirstSeenAt: from26.Add(3 * time.Hour), LastSeenAt: from26.Add(5 * time.Hour)}}

	rec := s.get(t, as("victor"), "/locations/7/weather-days?from=2027-02-25&to=2027-03-05")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	l := decode[dayList](t, rec.Body.Bytes())
	if l.Timezone != "America/Chicago" || !l.TimezoneKnown || !l.RulesDefault || *l.Rules.RainIn != 0.10 || l.CoverageThreshold != 0.75 || l.Note != "" || l.LocationID != 7 {
		t.Errorf("head = %+v", l)
	}
	if len(l.Data) != 5 || l.Data[0].Day != "2027-03-01" || l.Data[4].Day != "2027-02-25" {
		t.Fatalf("days = %d, want 25 Feb to today (a day to come is not listed), newest first", len(l.Data))
	}

	wet := dayOf(t, l, "2027-02-28")
	if wet.WeatherDay.Flag != "weather_day" || !slices.Equal(reasonRules(wet), []string{"rain"}) || wet.PrimarySource == nil || *wet.PrimarySource != "open-meteo" || !wet.Complete || wet.Closed {
		t.Errorf("28 Feb = %+v", wet)
	}
	if src := wet.Sources[0]; *src.RainIn != 0.24 || *src.RainHours != 1 || src.Samples != 96 || src.ExpectedSamples != 96 || src.Coverage != 1 || src.Kind != "model" {
		t.Errorf("28 Feb source = %+v", src)
	}
	if wet.LightningAlertMinutes == nil || *wet.LightningAlertMinutes != 0 || wet.LightningCoverage != 1 {
		t.Errorf("28 Feb lightning = %+v", wet)
	}
	if !wet.From.Equal(from28) || wet.To.Sub(wet.From) != 24*time.Hour {
		t.Errorf("28 Feb is %v to %v", wet.From, wet.To)
	}

	// The thin day: never "none".
	thin := dayOf(t, l, "2027-02-27")
	if thin.WeatherDay.Flag != "unknown" || !slices.Equal(reasonRules(thin), []string{"coverage", "coverage"}) || thin.PrimarySource != nil || thin.Sources[0].Samples != 40 || thin.Sources[0].Coverage != 0.42 {
		t.Errorf("27 Feb (40 of 96 samples, quiet) = %+v", thin)
	}
	quiet := dayOf(t, l, "2027-02-26")
	if quiet.WeatherDay.Flag != "none" || len(quiet.WeatherDay.Reasons) != 0 || len(quiet.Alerts) != 1 || quiet.Alerts[0].Event != "Wind Advisory" {
		t.Errorf("26 Feb = %+v", quiet)
	}
	if blank := dayOf(t, l, "2027-02-25"); blank.WeatherDay.Flag != "unknown" || len(blank.Sources) != 0 || blank.LightningAlertMinutes != nil {
		t.Errorf("25 Feb (nothing recorded) = %+v", blank)
	}
	now := dayOf(t, l, "2027-03-01")
	if now.Complete || now.WeatherDay.Flag != "unknown" || now.WeatherDay.Reasons[0].Rule != "in_progress" || now.Sources[0].Samples != 24 || now.Sources[0].ExpectedSamples != 24 {
		t.Errorf("today = %+v", now)
	}

	// The account's own rules are the ones used, and are returned.
	s.store.dayRules = map[int32]json.RawMessage{1: json.RawMessage(`{"rain_in":0.5,"nws_severity":"Minor"}`)}
	l = decode[dayList](t, s.get(t, as("alice"), "/locations/7/weather-days?from=2027-02-26&to=2027-02-28").Body.Bytes())
	if l.RulesDefault || *l.Rules.RainIn != 0.5 || l.Rules.GustMph != nil {
		t.Errorf("rules = %+v", l.Rules)
	}
	if d := dayOf(t, l, "2027-02-28"); d.WeatherDay.Flag != "none" {
		t.Errorf("0.24 in against a 0.50 in rule = %+v", d.WeatherDay)
	}
	if d := dayOf(t, l, "2027-02-26"); d.WeatherDay.Flag != "weather_day" || !slices.Equal(reasonRules(d), []string{"nws_alert"}) {
		t.Errorf("a Minor advisory against a Minor rule = %+v", d.WeatherDay)
	}

	// Working hours: the 02:00 rain is outside 07:00 to 17:00.
	s.store.dayRules[1] = json.RawMessage(`{"rain_in":0.1,"hours":{"from":"07:00","to":"17:00"}}`)
	l = decode[dayList](t, s.get(t, as("alice"), "/locations/7/weather-days?from=2027-02-28&to=2027-02-28").Body.Bytes())
	if d := dayOf(t, l, "2027-02-28"); d.WeatherDay.Flag != "none" || d.Sources[0].ExpectedSamples != 40 || *d.Sources[0].RainIn != 0 || d.To.Sub(d.From) != 10*time.Hour {
		t.Errorf("working hours = %+v", d)
	}

	// Limits.
	for name, c := range map[string]struct {
		query string
		code  int
	}{
		"366 days":         {"?from=2026-03-01&to=2027-03-01", 200},
		"367 days":         {"?from=2026-02-28&to=2027-03-01", 422},
		"backwards":        {"?from=2027-02-20&to=2027-02-10", 422},
		"from in future":   {"?from=2027-03-09", 422},
		"not a day":        {"?from=2027-02-30", 422},
		"not a day at all": {"?to=yesterday", 422},
	} {
		if rec := s.get(t, as("alice"), "/locations/7/weather-days"+c.query); rec.Code != c.code {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body.String(), c.code)
		}
	}
	// The default is the last 14 days.
	delete(s.store.dayRules, 1)
	if def := decode[dayList](t, s.get(t, as("alice"), "/locations/7/weather-days").Body.Bytes()); len(def.Data) != 14 || def.Data[13].Day != "2027-02-16" {
		t.Errorf("default span = %d days", len(def.Data))
	}
}

// A day the recorder closed is read from its stored summary; a closed row
// cut in another zone, and any day when the rules name hours, is worked out
// from the samples instead.
func TestWeatherDaysReadClosedDays(t *testing.T) {
	s := historyHarness(t)
	tz := chicago(t)
	day := pgtype.Date{Time: time.Date(2027, 2, 20, 0, 0, 0, 0, time.UTC), Valid: true}
	s.store.siteDays = []db.SiteDay{
		{SublocationID: 7, Day: day, Source: "open-meteo", Timezone: "America/Chicago", RainIn: f4v(1.25), RainHours: f4v(3), MaxGustMph: f4v(41),
			MinTempF: f4v(40), MaxTempF: f4v(55), Samples: 96, ExpectedSamples: 96, RainSamples: 96, RainExpected: 96,
			Alerts: json.RawMessage(`[{"event":"Flood Warning","severity":"Severe","from":"2027-02-20T08:00:00Z","to":"2027-02-20T20:00:00Z"}]`)},
		{SublocationID: 7, Day: day, Source: "goes-glm", Timezone: "America/Chicago", LightningAlertMin: func() *int32 { n := int32(44); return &n }(),
			LightningCautionMin: func() *int32 { n := int32(90); return &n }(), Samples: 96, ExpectedSamples: 96, Alerts: json.RawMessage(`[]`)},
	}
	// One sample that day, so the day worked out from samples is told apart.
	from, _, _ := siteweather.DayBounds("2027-02-20", tz)
	s.store.history = append(s.store.history, histSample(7, from.Add(9*time.Hour)))

	l := decode[dayList](t, s.get(t, as("alice"), "/locations/7/weather-days?from=2027-02-20&to=2027-02-20").Body.Bytes())
	d := dayOf(t, l, "2027-02-20")
	if !d.Closed || !d.Complete || d.Sources[0].Samples != 96 || *d.Sources[0].RainIn != 1.25 || *d.LightningAlertMinutes != 44 || len(d.Alerts) != 1 {
		t.Fatalf("closed day = %+v", d)
	}
	if d.WeatherDay.Flag != "weather_day" || !slices.Equal(reasonRules(d), []string{"rain", "gust", "lightning", "nws_alert"}) {
		t.Errorf("closed day flag = %+v", d.WeatherDay)
	}
	// The verdict is not in the stored row: other rules, another flag.
	s.store.dayRules = map[int32]json.RawMessage{1: json.RawMessage(`{"rain_in":5}`)}
	l = decode[dayList](t, s.get(t, as("alice"), "/locations/7/weather-days?from=2027-02-20&to=2027-02-20").Body.Bytes())
	if d := dayOf(t, l, "2027-02-20"); !d.Closed || d.WeatherDay.Flag != "none" {
		t.Errorf("the same closed day under a 5 in rule = %+v", d.WeatherDay)
	}
	// A row stored before rain coverage was: its rain is unknown, never dry.
	s.store.siteDays[0].RainSamples, s.store.siteDays[0].RainExpected = 0, 0
	l = decode[dayList](t, s.get(t, as("alice"), "/locations/7/weather-days?from=2027-02-20&to=2027-02-20").Body.Bytes())
	if d := dayOf(t, l, "2027-02-20"); d.WeatherDay.Flag != "unknown" {
		t.Errorf("a closed row with no rain coverage under a 5 in rule = %+v", d.WeatherDay)
	}
	s.store.siteDays[0].RainSamples, s.store.siteDays[0].RainExpected = 96, 96
	// Hours in the rules: the stored whole-day summary is not used.
	s.store.dayRules[1] = json.RawMessage(`{"rain_in":5,"hours":{"from":"07:00","to":"17:00"}}`)
	l = decode[dayList](t, s.get(t, as("alice"), "/locations/7/weather-days?from=2027-02-20&to=2027-02-20").Body.Bytes())
	if d := dayOf(t, l, "2027-02-20"); d.Closed || d.WeatherDay.Flag != "unknown" {
		t.Errorf("closed day with working hours = %+v", d)
	}
	// The location's zone changed since: the stored day was cut elsewhere.
	delete(s.store.dayRules, 1)
	s.store.siteZones[7] = "America/Denver"
	l = decode[dayList](t, s.get(t, as("alice"), "/locations/7/weather-days?from=2027-02-20&to=2027-02-20").Body.Bytes())
	if d := dayOf(t, l, "2027-02-20"); d.Closed || d.Sources[0].Samples != 1 || l.Timezone != "America/Denver" {
		t.Errorf("a day closed in another zone = %+v", d)
	}
}

// Timezone not known: UTC days, said so, never a guess; and a stored day is
// not used.
func TestWeatherDaysWithNoKnownTimezone(t *testing.T) {
	s := historyHarness(t)
	delete(s.store.siteZones, 7)
	fill(s, time.Date(2027, 2, 28, 0, 0, 0, 0, time.UTC), 96, func(at time.Time) db.ListSiteObservationsPageRow { return histSample(7, at) })
	l := decode[dayList](t, s.get(t, as("alice"), "/locations/7/weather-days?from=2027-02-28&to=2027-02-28").Body.Bytes())
	if l.Timezone != "UTC" || l.TimezoneKnown || l.Note != noteZoneUnknown {
		t.Errorf("head = %+v", l)
	}
	if d := dayOf(t, l, "2027-02-28"); d.Sources[0].Samples != 96 || !d.From.Equal(time.Date(2027, 2, 28, 0, 0, 0, 0, time.UTC)) || d.Closed {
		t.Errorf("UTC day = %+v", d)
	}
	// A zone this server cannot load is the same.
	s.store.siteZones[7] = "Mars/Olympus"
	if l := decode[dayList](t, s.get(t, as("alice"), "/locations/7/weather-days").Body.Bytes()); l.Timezone != "UTC" || l.TimezoneKnown {
		t.Errorf("an unknown zone name = %+v", l.Timezone)
	}
}

// ── Rules ────────────────────────────────────────────────────────────

func putRules(t *testing.T, s *siteHarness, who map[string]string, body string) *httptest.ResponseRecorder {
	t.Helper()
	return callRaw(t, s.h, http.MethodPut, "/v1/accounts/1/weather-day-rules", who, body)
}

func TestWeatherDayRules(t *testing.T) {
	s := historyHarness(t)
	type rulesBody struct {
		Rules     siteweather.Rules `json:"rules"`
		IsDefault bool              `json:"is_default"`
		Defaults  siteweather.Rules `json:"defaults"`
	}
	// Every member reads them; the defaults to begin with.
	for _, who := range []map[string]string{as("alice"), as("victor"), staff(), s.tokenFor(t, 1, "alice", "read:weather")} {
		rec := s.get(t, who, "/accounts/1/weather-day-rules")
		if rec.Code != http.StatusOK {
			t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
		}
		b := decode[rulesBody](t, rec.Body.Bytes())
		if !b.IsDefault || *b.Rules.RainIn != 0.10 || *b.Rules.GustMph != 30 || *b.Rules.LightningAlertMinutes != 30 || *b.Rules.NWSSeverity != "Severe" || b.Rules.Hours != nil || *b.Defaults.RainIn != 0.10 {
			t.Errorf("defaults = %+v", b)
		}
	}

	// A viewer cannot set them.
	rec := putRules(t, s, as("victor"), `{"rules":{"rain_in":0.25}}`)
	if rec.Code != http.StatusForbidden || len(s.store.dayRules) != 0 {
		t.Fatalf("a viewer set the rules: %d %s", rec.Code, rec.Body.String())
	}

	// An admin sets the whole set: what is left out is not applied.
	rec = putRules(t, s, as("alice"), `{"rules":{"rain_in":0.25,"max_temp_f":100,"hours":{"from":"07:00","to":"17:00"}}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("set: %d %s", rec.Code, rec.Body.String())
	}
	b := decode[rulesBody](t, rec.Body.Bytes())
	if b.IsDefault || *b.Rules.RainIn != 0.25 || *b.Rules.MaxTempF != 100 || b.Rules.GustMph != nil || b.Rules.NWSSeverity != nil || b.Rules.Hours.To != "17:00" {
		t.Errorf("set = %+v", b)
	}
	if got := decode[rulesBody](t, s.get(t, as("victor"), "/accounts/1/weather-day-rules").Body.Bytes()); got.IsDefault || *got.Rules.RainIn != 0.25 {
		t.Errorf("read back = %+v", got)
	}
	if _, set := s.store.dayRules[2]; set {
		t.Errorf("another account's rules were written")
	}

	// What is refused, and nothing is stored by a refused write.
	before := string(s.store.dayRules[1])
	for name, body := range map[string]string{
		"rain below range":     `{"rules":{"rain_in":0}}`,
		"rain above range":     `{"rules":{"rain_in":21}}`,
		"gust below range":     `{"rules":{"gust_mph":4}}`,
		"gust above range":     `{"rules":{"gust_mph":201}}`,
		"low below range":      `{"rules":{"min_temp_f":-81}}`,
		"high above range":     `{"rules":{"max_temp_f":151}}`,
		"low above high":       `{"rules":{"min_temp_f":90,"max_temp_f":40}}`,
		"lightning zero":       `{"rules":{"lightning_alert_minutes":0}}`,
		"lightning over a day": `{"rules":{"lightning_alert_minutes":1441}}`,
		"severity":             `{"rules":{"nws_severity":"Bad"}}`,
		"hours backwards":      `{"rules":{"rain_in":1,"hours":{"from":"17:00","to":"07:00"}}}`,
		"hours not a time":     `{"rules":{"rain_in":1,"hours":{"from":"7am","to":"17:00"}}}`,
		"hours 25:00":          `{"rules":{"rain_in":1,"hours":{"from":"07:00","to":"25:00"}}}`,
		"no rule at all":       `{"rules":{}}`,
		"hours only":           `{"rules":{"hours":{"from":"07:00","to":"17:00"}}}`,
		"an unknown rule":      `{"rules":{"snow_in":2}}`,
		"a string for rain":    `{"rules":{"rain_in":"lots"}}`,
		"no rules key":         `{}`,
	} {
		rec := putRules(t, s, as("alice"), body)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s, want 422", name, rec.Code, rec.Body.String())
		}
		if string(s.store.dayRules[1]) != before {
			t.Fatalf("%s: a refused write changed the stored rules to %s", name, s.store.dayRules[1])
		}
	}

	// null goes back to the defaults.
	rec = putRules(t, s, as("alice"), `{"rules":null}`)
	if rec.Code != http.StatusOK || !decode[rulesBody](t, rec.Body.Bytes()).IsDefault {
		t.Errorf("null: %d %s", rec.Code, rec.Body.String())
	}
	if _, set := s.store.dayRules[1]; set {
		t.Errorf("null left rules stored")
	}
	// Staff may set any account's; an account that is not there is 404.
	if rec := putRules(t, s, staff(), `{"rules":{"gust_mph":45}}`); rec.Code != http.StatusOK {
		t.Errorf("staff: %d %s", rec.Code, rec.Body.String())
	}
	if rec := callRaw(t, s.h, http.MethodPut, "/v1/accounts/424242/weather-day-rules", staff(), `{"rules":null}`); rec.Code != http.StatusNotFound {
		t.Errorf("staff, no such account: %d", rec.Code)
	}
	// Rules stored by another build that this one would refuse: the defaults,
	// said to be the defaults, not an error.
	s.store.dayRules[1] = json.RawMessage(`{"rain_in":-4}`)
	if got := decode[rulesBody](t, s.get(t, as("alice"), "/accounts/1/weather-day-rules").Body.Bytes()); !got.IsDefault || *got.Rules.RainIn != 0.10 {
		t.Errorf("unreadable stored rules = %+v", got)
	}
}

// The five operations are in the spec under the Site conditions tag, each
// behind the scope, and none is offered to the website's credential.
func TestSiteHistoryInTheSpec(t *testing.T) {
	s := historyHarness(t)
	want := map[string][]string{
		"list-location-observations":    {scopeReadWeather},
		"list-location-alert-history":   {scopeReadWeather},
		"list-location-weather-days":    {scopeReadWeather},
		"get-account-weather-day-rules": {scopeReadWeather},
		"set-account-weather-day-rules": {scopeReadWeather, "write:locations"},
	}
	found := 0
	for path, item := range s.api.OpenAPI().Paths {
		for _, op := range []*huma.Operation{item.Get, item.Put} {
			if op == nil || want[op.OperationID] == nil {
				continue
			}
			found++
			if len(op.Tags) != 1 || op.Tags[0] != tagSite {
				t.Errorf("%s tags = %v", op.OperationID, op.Tags)
			}
			if len(op.Security) != 1 || !slices.Equal(op.Security[0][securityScheme], want[op.OperationID]) {
				t.Errorf("%s security = %v", op.OperationID, op.Security)
			}
			if strings.Contains(path, "slug") || strings.Contains(path, "catalogue") {
				t.Errorf("%s is at %s", op.OperationID, path)
			}
		}
	}
	if found != len(want) {
		t.Errorf("%d of %d operations in the spec", found, len(want))
	}
	site := newFakeStore()
	seedLocs(site)
	h := routerFor(t, Deps{Store: site, SiteKey: "k"})
	for _, p := range []string{"/v1/locations/7/observations", "/v1/locations/7/alerts/history", "/v1/locations/7/weather-days", "/v1/accounts/1/weather-day-rules"} {
		if rec := call(t, h, http.MethodGet, p, bearer("nc_site_k"), nil); rec.Code == http.StatusOK {
			t.Errorf("the website's credential read %s: %s", p, rec.Body.String())
		}
	}
}
