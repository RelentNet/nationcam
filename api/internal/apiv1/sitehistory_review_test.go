package apiv1

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// Review fixes to weather days (DAN-577).

// 2. Weather days are judged by the rules of the caller's own account that
// gives them access: a member of account 2 reading account 1's public
// location through a camera of account 2 standing there gets account 2's
// rules, is told so, and is never shown account 1's.
func TestWeatherDayRulesAreTheCallersOwnAccount(t *testing.T) {
	s := historyHarness(t)
	seventy := int32(70)
	for i := range s.store.cameras {
		if s.store.cameras[i].VideoID == 20 { // account 2's camera
			s.store.cameras[i].SublocationID = &seventy
		}
	}
	from, _, _ := siteweather.DayBounds("2027-02-28", chicago(t))
	fill(s, from, 96, func(at time.Time) db.ListSiteObservationsPageRow { return histSample(70, at) })
	s.store.dayRules = map[int32]json.RawMessage{
		1: json.RawMessage(`{"gust_mph":5,"min_temp_f":-11}`), // account 1's: every day here is a weather day
		2: json.RawMessage(`{"rain_in":1.5}`),
	}
	tok2 := s.tokenFor(t, 2, "bob", "read:weather")
	for who, c := range map[string]struct {
		hdr     map[string]string
		account int32
	}{
		"member of account 2, through its camera": {as("bob"), 2},
		"token of account 2, through its camera":  {tok2, 2},
		"admin of account 1":                      {as("alice"), 1},
		"staff":                                   {staff(), 1},
	} {
		rec := s.get(t, c.hdr, "/locations/70/weather-days?from=2027-02-28&to=2027-02-28")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", who, rec.Code, rec.Body.String())
		}
		l := decode[dayList](t, rec.Body.Bytes())
		if l.RulesAccountID == nil || *l.RulesAccountID != c.account || l.RulesDefault {
			t.Errorf("%s: rules_account_id = %v, want %d", who, l.RulesAccountID, c.account)
		}
		flag := dayOf(t, l, "2027-02-28").WeatherDay.Flag
		if c.account == 2 {
			if l.Rules.RainIn == nil || *l.Rules.RainIn != 1.5 || l.Rules.GustMph != nil || flag != siteweather.FlagNone {
				t.Errorf("%s: rules %+v, flag %s; want account 2's", who, l.Rules, flag)
			}
			if strings.Contains(rec.Body.String(), `"gust_mph":5`) || strings.Contains(rec.Body.String(), "-11") {
				t.Errorf("%s: account 1's rules are in the answer: %s", who, rec.Body.String())
			}
		} else if l.Rules.GustMph == nil || *l.Rules.GustMph != 5 || flag != siteweather.FlagWeatherDay {
			t.Errorf("%s: rules %+v, flag %s; want account 1's", who, l.Rules, flag)
		}
	}
	// Account 2 with no rules of its own: the defaults, still account 2's.
	delete(s.store.dayRules, 2)
	l := decode[dayList](t, s.get(t, as("bob"), "/locations/70/weather-days?from=2027-02-28&to=2027-02-28").Body.Bytes())
	if l.RulesAccountID == nil || *l.RulesAccountID != 2 || !l.RulesDefault || l.Rules.GustMph == nil || *l.Rules.GustMph != 30 {
		t.Errorf("account 2 with no rules: %+v %v", l.Rules, l.RulesAccountID)
	}
}

// 6. A year of days is one read of the samples, every day right; a span
// past the read's cap is a clear 422, never a silently short answer.
func TestWeatherDaysForAYear(t *testing.T) {
	s := historyHarness(t)
	s.store.dayRules = map[int32]json.RawMessage{1: json.RawMessage(`{"rain_in":0.1,"hours":{"from":"00:00","to":"24:00"}}`)} // every day from the samples
	tz := chicago(t)
	first, _, _ := siteweather.DayBounds("2026-03-01", tz)
	_, last, _ := siteweather.DayBounds("2027-02-28", tz)
	n := 0
	for at := first.Add(15 * time.Minute); !at.After(last); at = at.Add(15 * time.Minute) {
		r := histSample(7, at)
		if at.In(tz).Day() == 15 && at.In(tz).Hour() == 12 && at.Minute() == 0 {
			r.PrecipIn = f4v(0.25)
		}
		s.store.history = append(s.store.history, r)
		n++
	}
	reads := s.store.obsReads
	rec := s.get(t, as("alice"), "/locations/7/weather-days?from=2026-03-01&to=2027-02-28")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if got := s.store.obsReads - reads; got != 1 {
		t.Errorf("%d reads of the samples for a year, want 1", got)
	}
	l := decode[dayList](t, rec.Body.Bytes())
	if len(l.Data) != 365 {
		t.Fatalf("%d days", len(l.Data))
	}
	for _, d := range l.Data {
		want := 96
		switch d.Day {
		case "2026-03-08":
			want = 92
		case "2026-11-01":
			want = 100
		}
		src := d.Sources[0]
		if src.Samples != want || src.ExpectedSamples != want || src.RainSamples != want {
			t.Fatalf("%s: %d of %d samples, %d rain; want %d", d.Day, src.Samples, src.ExpectedSamples, src.RainSamples, want)
		}
		wet := strings.HasSuffix(d.Day, "-15")
		if (d.WeatherDay.Flag == siteweather.FlagWeatherDay) != wet || (!wet && d.WeatherDay.Flag != siteweather.FlagNone) {
			t.Fatalf("%s: %+v", d.Day, d.WeatherDay)
		}
	}

	// Past the cap: 422 asking for a shorter span.
	old := siteweather.StoredMax
	siteweather.StoredMax = n - 1
	defer func() { siteweather.StoredMax = old }()
	rec = s.get(t, as("alice"), "/locations/7/weather-days?from=2026-03-01&to=2027-02-28")
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "ask for fewer days") {
		t.Errorf("past the cap: %d %s", rec.Code, rec.Body.String())
	}
}
