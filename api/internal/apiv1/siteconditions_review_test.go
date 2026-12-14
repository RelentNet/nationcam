package apiv1

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

// Review fixes to site conditions (DAN-588).

func siteObs(loc int32, source string, ago time.Duration, temp float32) db.ListLatestSiteObservationsRow {
	kind := "observed"
	if source == "open-meteo" {
		kind = "model"
	}
	return db.ListLatestSiteObservationsRow{SublocationID: loc, Source: source, Kind: kind, ObservedAt: testNow.Add(-ago), TempF: f32(temp)}
}

// An alert count is known only when the recorder fetched the location's
// alerts lately. A good weather sample says nothing about alerts: with the
// alert service down (or paused, or not a source) the count is left out,
// never reported as a zero.
func TestSiteAlertsAreUnknownUnlessFetchedLately(t *testing.T) {
	s := newSiteHarness(t)
	s.store.obs = []db.ListLatestSiteObservationsRow{siteObs(7, "open-meteo", 5*time.Minute, 68), siteObs(70, "open-meteo", 5*time.Minute, 70)}

	// Weather is recorded, the alerts were never fetched.
	got := s.list(t, as("alice"))
	if got[7].Reading == nil || got[70].Reading == nil {
		t.Fatalf("readings = %+v", got)
	}
	if got[7].AlertsInForce != nil || got[70].AlertsInForce != nil {
		t.Errorf("alerts never fetched: %v and %v, want both absent", got[7].AlertsInForce, got[70].AlertsInForce)
	}

	// Fetched too long ago (the fetches since failed): unknown, even with an
	// alert row that would otherwise still count.
	s.store.siteAlerts = []fakeSiteAlert{{loc: 7, lastSeen: testNow.Add(-30 * time.Minute)}}
	s.store.alertsChecked = map[int32]time.Time{7: testNow.Add(-36 * time.Minute), 70: testNow.Add(-34 * time.Minute)}
	got = s.list(t, as("alice"))
	if got[7].AlertsInForce != nil {
		t.Errorf("alerts last fetched 36 minutes ago: %d, want absent", *got[7].AlertsInForce)
	}
	// Fetched within 35 minutes and nothing stored: a known zero.
	if n := got[70].AlertsInForce; n == nil || *n != 0 {
		t.Errorf("alerts fetched 34 minutes ago, none in force: %v, want 0", n)
	}

	// Fetched lately, and no weather sample at all: the count is still known.
	s.store.obs = nil
	s.store.alertsChecked[7] = testNow.Add(-time.Minute)
	got = s.list(t, as("alice"))
	if n := got[7].AlertsInForce; n == nil || *n != 1 || got[7].Reading != nil {
		t.Errorf("checked, no weather: alerts %v reading %v", n, got[7].Reading)
	}
}

// The list resolves the account's plan once, however many private locations
// it has (staff included: the service field states it for them too), and
// not at all when it has none.
func TestSiteConditionsListLooksThePlanUpOnce(t *testing.T) {
	s := newSiteHarness(t)
	one := int32(1)
	for id := int32(72); id < 80; id++ {
		l := s.store.locs[0]
		l.SublocationID, l.Name, l.AccountID, l.Visibility = id, fmt.Sprintf("Yard %d", id), &one, "private"
		s.store.locs = append(s.store.locs, l)
	}
	lookups := func(who map[string]string, account int) int {
		s.store.mu.Lock()
		before := s.store.planLookups
		s.store.mu.Unlock()
		if rec := s.get(t, who, fmt.Sprintf("/accounts/%d/site-conditions", account)); rec.Code != http.StatusOK {
			t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
		}
		s.store.mu.Lock()
		defer s.store.mu.Unlock()
		return s.store.planLookups - before
	}
	if n := lookups(as("alice"), 1); n != 1 {
		t.Errorf("nine private locations cost %d plan lookups, want 1", n)
	}
	if n := lookups(as("bob"), 2); n != 0 {
		t.Errorf("an account with no private location cost %d plan lookups, want 0", n)
	}
	if n := lookups(staff(), 1); n != 1 {
		t.Errorf("staff: nine private locations cost %d plan lookups, want 1", n)
	}

	// The answer is the same as before: every private location frozen, the
	// public ones not; staff are told the same and still get the readings.
	s.store.setBilling(1, offStates()["frozen"])
	got := s.list(t, as("alice"))
	for id, line := range got {
		want := "on"
		if id == 7 || id >= 72 {
			want = "frozen"
		}
		if line.Service != want {
			t.Errorf("location %d service = %q, want %q", id, line.Service, want)
		}
	}
	if len(got) != 11 {
		t.Errorf("%d locations listed", len(got))
	}
	for id, line := range s.list(t, staff()) {
		want := "on"
		if id == 7 || id >= 72 {
			want = "frozen"
		}
		if line.Service != want {
			t.Errorf("staff: location %d service = %q, want %q", id, line.Service, want)
		}
	}
}

// Precedence picks among fresh samples only: a better-ranked source that
// went quiet does not hide a newer reading; with nothing fresh, the newest.
func TestSiteReadingPrefersFreshOverPrecedence(t *testing.T) {
	s := newSiteHarness(t)
	source := func() string {
		r := s.list(t, as("alice"))[7].Reading
		if r == nil {
			return ""
		}
		return r.Source
	}
	min := time.Minute

	// The site station stopped 80 minutes ago; the model is 10 minutes old.
	s.store.obs = []db.ListLatestSiteObservationsRow{siteObs(7, "station:12", 80*min, 60), siteObs(7, "open-meteo", 10*min, 68)}
	if got := source(); got != "open-meteo" {
		t.Errorf("a stale site station hid the fresh model: %q", got)
	}
	// Both fresh: precedence decides, not age.
	s.store.obs = []db.ListLatestSiteObservationsRow{siteObs(7, "station:12", 29*min, 60), siteObs(7, "open-meteo", 1*min, 68), siteObs(7, "nws:KMSY", 2*min, 66)}
	if got := source(); got != "station:12" {
		t.Errorf("fresh samples: %q, want the site station", got)
	}
	// A fresh NWS reading beats a stale model.
	s.store.obs = []db.ListLatestSiteObservationsRow{siteObs(7, "open-meteo", 31*min, 68), siteObs(7, "nws:KMSY", 20*min, 66)}
	if got := source(); got != "nws:KMSY" {
		t.Errorf("fresh NWS against a stale model: %q", got)
	}
	// Nothing fresh: the newest in the window, whatever its rank.
	s.store.obs = []db.ListLatestSiteObservationsRow{siteObs(7, "station:12", 85*min, 60), siteObs(7, "open-meteo", 70*min, 68), siteObs(7, "nws:KMSY", 45*min, 66)}
	if got := source(); got != "nws:KMSY" {
		t.Errorf("nothing fresh: %q, want the newest (nws:KMSY)", got)
	}
	// Outside the window altogether: nothing.
	s.store.obs = []db.ListLatestSiteObservationsRow{siteObs(7, "station:12", 91*min, 60)}
	if got := source(); got != "" {
		t.Errorf("a reading older than the window was shown: %q", got)
	}
}

// A camera can stand at a location that is not its account's. Whoever may
// view the camera reads the conditions of that location while it is public
// and approved; a private location still takes membership of its own
// account, and everyone else is answered as for an id that does not exist.
func TestSiteConditionsOfAPublicLocationThroughACamera(t *testing.T) {
	s := newSiteHarness(t)
	s.store.members[2]["vera"] = "viewer"
	seventy, ninety := int32(70), int32(90)
	// Camera 20 (account 2) stands at location 70 (account 1, public); camera
	// 21 (account 2) at location 90 (no account, public).
	for i := range s.store.cameras {
		if s.store.cameras[i].VideoID == 20 {
			s.store.cameras[i].SublocationID = &seventy
		}
	}
	s.store.cameras = append(s.store.cameras, cam(21, 2, "active", func(r *db.ListCamerasV1Row) { r.SublocationID = &ninety }))
	for i := range s.store.locs {
		if s.store.locs[i].SublocationID == 90 {
			s.store.locs[i].Lat, s.store.locs[i].Lng = pgtype.Float8{Float64: 31, Valid: true}, pgtype.Float8{Float64: -91, Valid: true}
		}
	}
	tok2 := s.tokenFor(t, 2, "bob", "read:weather")
	setLoc := func(id int32, f func(*db.ListLocationsV1Row)) {
		s.store.mu.Lock()
		defer s.store.mu.Unlock()
		for i := range s.store.locs {
			if s.store.locs[i].SublocationID == id {
				f(&s.store.locs[i])
			}
		}
	}
	refused := func(who string, hdr map[string]string, loc int) {
		t.Helper()
		for feed, op := range siteOps {
			before := s.askedCount()
			got, unknown := s.get(t, hdr, fmt.Sprintf("/locations/%d%s", loc, op)), s.get(t, hdr, "/locations/424242"+op)
			if got.Code != http.StatusNotFound || sameRefusal(got) != sameRefusal(unknown) {
				t.Errorf("%s %s at %d: %s, want the answer for an unknown id (%s)", who, feed, loc, sameRefusal(got), sameRefusal(unknown))
			}
			if s.askedCount() != before {
				t.Errorf("%s %s at %d: a reading was worked out", who, feed, loc)
			}
		}
	}
	served := func(who string, hdr map[string]string, loc int) {
		t.Helper()
		for feed, op := range siteOps {
			if rec := s.get(t, hdr, fmt.Sprintf("/locations/%d%s", loc, op)); rec.Code != http.StatusOK {
				t.Errorf("%s %s at %d: %d %s", who, feed, loc, rec.Code, rec.Body.String())
			}
		}
	}

	// Members and the token of the camera's account read both locations.
	for who, hdr := range map[string]map[string]string{"admin of the camera's account": as("bob"), "viewer of all its cameras": as("vera"), "its token": tok2} {
		served(who, hdr, 70)
		served(who, hdr, 90)
	}
	// What they are given is for the location's coordinates.
	s.mu.Lock()
	last := s.asked[len(s.asked)-1]
	s.mu.Unlock()
	if last[len(last)-len(" 90 31.0 -91.0"):] != " 90 31.0 -91.0" {
		t.Errorf("asked for %q", last)
	}
	// A frozen camera account changes nothing: the location is public.
	s.store.setBilling(2, offStates()["frozen"])
	served("member of a frozen account", as("bob"), 70)

	// A restricted viewer: only where a camera picked for them stands.
	s.store.picks["vera"] = []int32{21}
	served("restricted viewer, her camera", as("vera"), 90)
	refused("restricted viewer, not her camera", as("vera"), 70)
	delete(s.store.picks, "vera")

	// No camera of theirs there: as before.
	refused("signed in, no account", as("nobody"), 70)
	refused("member with no camera at the staff location", as("alice"), 424243)
	other := int32(9)
	for i := range s.store.cameras {
		if s.store.cameras[i].VideoID == 21 {
			s.store.cameras[i].SublocationID = &other
		}
	}
	refused("the camera moved away", as("bob"), 90)

	// A private location is never reached through a camera, nor an
	// unapproved one.
	setLoc(70, func(l *db.ListLocationsV1Row) { l.Visibility = "private" })
	for who, hdr := range map[string]map[string]string{"admin of the camera's account": as("bob"), "its token": tok2} {
		refused(who+", private location", hdr, 70)
	}
	served("the location's own member", as("alice"), 70)
	setLoc(70, func(l *db.ListLocationsV1Row) { l.Visibility, l.Status = "public", "pending" })
	refused("unapproved location", as("bob"), 70)

	// It opens nothing else: the location itself and the account's list stay
	// closed to the camera's account.
	setLoc(70, func(l *db.ListLocationsV1Row) { l.Status = "approved" })
	if rec := s.get(t, as("bob"), "/accounts/1/site-conditions"); rec.Code != http.StatusNotFound {
		t.Errorf("the other account's list: %d", rec.Code)
	}
}

// Staff pass the membership check for any id, so the list makes sure there
// is an account: 404, as the other account operations answer.
func TestSiteConditionsListOfAnUnknownAccountForStaff(t *testing.T) {
	s := newSiteHarness(t)
	rec := s.get(t, staff(), "/accounts/424242/site-conditions")
	if rec.Code != http.StatusNotFound || decodeError(t, rec).Code != "not_found" {
		t.Errorf("staff, no such account: %d %s", rec.Code, rec.Body.String())
	}
	if rec := s.get(t, staff(), "/accounts/1/site-conditions"); rec.Code != http.StatusOK {
		t.Errorf("staff, an account: %d %s", rec.Code, rec.Body.String())
	}
}
