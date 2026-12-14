package main

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// Every rule the plans package can hand out is one the archive knows, and
// the rows map to the policy their plan's row of the table says.
func TestRetentionPolicies(t *testing.T) {
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }
	end := time.Date(2027, 3, 31, 0, 0, 0, 0, time.UTC)
	policies := retentionPolicies(
		[]db.ListAccountRetentionRow{
			{AccountID: 10},
			{AccountID: 11, Plan: text("essential"), ProjectEndDate: pgtype.Date{Time: end.AddDate(0, 1, 0), Valid: true}},
			{AccountID: 12, Plan: text("pro")},
			{AccountID: 13, Plan: text("premium")},
			{AccountID: 14, Plan: text("pro"), PhotoRetention: text("permanent")},
			{AccountID: 15, PhotoRetention: text("3y")},
			{AccountID: 16, Plan: text("enterprise")},
			{AccountID: 17, Plan: text("pro")}, // an account with no camera
		},
		[]db.ListCameraRetentionRow{
			{VideoID: 1, AccountID: 10},                          // account, no plan
			{VideoID: 2, AccountID: 11, Plan: text("essential")}, // running project
			{VideoID: 3, AccountID: 11, Plan: text("essential"), ProjectEndDate: pgtype.Date{Time: end, Valid: true}},
			{VideoID: 4, AccountID: 12, Plan: text("pro")},
			{VideoID: 5, AccountID: 13, Plan: text("premium")},
			{VideoID: 6, AccountID: 14, Plan: text("pro"), PhotoRetention: text("permanent")}, // override
			{VideoID: 7, AccountID: 15, PhotoRetention: text("3y")},                           // override, no plan
			{VideoID: 8, AccountID: 16, Plan: text("enterprise")},                             // a plan a newer build stored
		})
	got := policies.Cameras
	want := map[int32]archive.Rule{
		1: archive.RuleStandard, 2: archive.RuleProjectPlus1Y, 3: archive.RuleProjectPlus1Y, 4: archive.Rule3Y,
		5: archive.RulePermanent, 6: archive.RulePermanent, 7: archive.Rule3Y, 8: archive.Rule(plans.RetentionUnknown),
	}
	if len(got) != len(want) {
		t.Fatalf("policies = %+v", got)
	}
	for id, rule := range want {
		if got[id].Rule != rule {
			t.Errorf("camera %d: rule = %q, want %q", id, got[id].Rule, rule)
		}
		if (got[id].ProjectEnd != nil) != (id == 3) {
			t.Errorf("camera %d: end = %v", id, got[id].ProjectEnd)
		}
	}
	if !got[3].ProjectEnd.Equal(end) {
		t.Errorf("camera 3 end = %v", got[3].ProjectEnd)
	}
	// Each account's area gets its account's rule and own end date, and each
	// camera names its account: where its frames are filed.
	wantAccounts := map[int32]archive.Rule{
		10: archive.RuleStandard, 11: archive.RuleProjectPlus1Y, 12: archive.Rule3Y, 13: archive.RulePermanent,
		14: archive.RulePermanent, 15: archive.Rule3Y, 16: archive.Rule(plans.RetentionUnknown), 17: archive.Rule3Y,
	}
	if len(policies.Accounts) != len(wantAccounts) {
		t.Fatalf("accounts = %+v", policies.Accounts)
	}
	for id, rule := range wantAccounts {
		a := policies.Accounts[id]
		if a.Rule != rule || (a.ProjectEnd != nil) != (id == 11) {
			t.Errorf("account %d = %+v, want rule %q", id, a, rule)
		}
	}
	if !policies.Accounts[11].ProjectEnd.Equal(end.AddDate(0, 1, 0)) {
		t.Errorf("account 11 end = %v", policies.Accounts[11].ProjectEnd)
	}
	owners := policies.Owners()
	if len(owners) != 8 || owners[1] != 10 || owners[3] != 11 || owners[8] != 16 {
		t.Errorf("owners = %v", owners)
	}
	// The unknown plan deletes nothing, however old the day.
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if d := archive.Decide(got[8].Rule, old, time.Now(), nil); d != archive.KeepAll {
		t.Errorf("an unknown plan's decision = %d, want KeepAll", d)
	}
	// The names the two packages use for the rules are the same strings.
	for a, p := range map[archive.Rule]string{
		archive.RuleStandard: plans.RetentionStandard, archive.RuleProjectPlus1Y: plans.RetentionProjectPlus1Y,
		archive.Rule3Y: plans.Retention3Y, archive.RulePermanent: plans.RetentionPermanent,
	} {
		if string(a) != p {
			t.Errorf("archive rule %q is plans rule %q", a, p)
		}
	}
}

// How often a camera is captured is the slower of what is stored and what
// its account's plan allows.
func TestArchiveSources(t *testing.T) {
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }
	acct := func(id int32) *int32 { return &id }
	rows := []db.ListArchiveSourcesRow{
		{VideoID: 1, Src: "a", CaptureIntervalMinutes: 15},                                                     // no account
		{VideoID: 2, Src: "b", CaptureIntervalMinutes: 1},                                                      // no account, stored 1
		{VideoID: 3, Src: "c", CaptureIntervalMinutes: 1, AccountID: acct(10)},                                 // the account lost its plan
		{VideoID: 4, Src: "d", CaptureIntervalMinutes: 1, AccountID: acct(11), AccountPlan: text("essential")}, // downgraded
		{VideoID: 5, Src: "e", CaptureIntervalMinutes: 1, AccountID: acct(12), AccountPlan: text("pro")},
		{VideoID: 6, Src: "f", CaptureIntervalMinutes: 5, AccountID: acct(13), AccountPlan: text("premium")},
		{VideoID: 7, Src: "g", CaptureIntervalMinutes: 15, AccountID: acct(12), AccountPlan: text("pro")},
		{VideoID: 8, Src: "h", CaptureIntervalMinutes: 1, AccountID: acct(14), AccountPlan: text("enterprise")}, // a plan a newer build stored
		{VideoID: 9, Src: "i", AccountID: acct(12), AccountPlan: text("pro"), Projection: []byte(`{"profile":"x"}`)},
	}
	want := map[int32]int{1: 15, 2: 15, 3: 15, 4: 15, 5: 1, 6: 5, 7: 15, 8: 15, 9: 15}
	got := archiveSources(rows)
	if len(got) != len(rows) {
		t.Fatalf("sources = %+v", got)
	}
	for i, s := range got {
		if s.VideoID != rows[i].VideoID || s.Src != rows[i].Src || string(s.Projection) != string(rows[i].Projection) {
			t.Errorf("source %d = %+v", i, s)
		}
		if wantAccount := archive.KeyOf(s.VideoID, rows[i].AccountID).AccountID; s.AccountID != wantAccount {
			t.Errorf("camera %d: account = %d, want %d", s.VideoID, s.AccountID, wantAccount)
		}
		if s.IntervalMinutes != want[s.VideoID] {
			t.Errorf("camera %d: interval = %d, want %d", s.VideoID, s.IntervalMinutes, want[s.VideoID])
		}
	}
}

// Who the weather is recorded for (DAN-587): a location with coordinates and
// a camera whose account is on a plan, in service. Everyone else is left out
// and nothing is said about them.
func TestRecorderSites(t *testing.T) {
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }
	ts := func(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
	acct := func(id int32) *int32 { return &id }
	at := func(lat, lng float64) (pgtype.Float8, pgtype.Float8) {
		return pgtype.Float8{Float64: lat, Valid: true}, pgtype.Float8{Float64: lng, Valid: true}
	}
	row := func(video, location int32, account *int32, plan, status string) db.ListRecorderSitesRow {
		lat, lng := at(29.95, -90.07)
		return db.ListRecorderSitesRow{VideoID: video, SublocationID: location, AccountID: account,
			Lat: lat, Lng: lng, AccountPlan: text(plan), BillingStatus: status}
	}

	for name, tc := range map[string]struct {
		row      db.ListRecorderSitesRow
		recorded bool
	}{
		// The query never returns the first three; the rule must not depend on that.
		"no account":                         {row(1, 1, nil, "", "exempt"), false},
		"no account, whatever plan is named": {row(1, 1, nil, "pro", "active"), false},
		"free personal account (no plan)":    {row(1, 1, acct(5), "", "exempt"), false},
		"a plan this build does not know":    {row(1, 1, acct(5), "enterprise", "active"), false},
		"company account that never paid":    {row(1, 1, acct(5), "pro", "unpaid"), false},
		"frozen":                             {row(1, 1, acct(5), "pro", "frozen"), false},
		"ended":                              {row(1, 1, acct(5), "pro", "ended"), false},
		"past due, grace run out": {func() db.ListRecorderSitesRow {
			r := row(1, 1, acct(5), "pro", "past_due")
			r.GraceEndsAt = ts(now.Add(-time.Hour))
			return r
		}(), false},
		"paid, frozen by staff": {func() db.ListRecorderSitesRow {
			r := row(1, 1, acct(5), "premium", "active")
			r.ServiceOverride = text("frozen")
			return r
		}(), false},
		// Fail closed: a status a newer build stored is not recorded, though
		// Resolve serves its media like an exempt account's.
		"a status this build does not know": {row(1, 1, acct(5), "pro", "suspended"), false},
		"unknown status, held active by staff": {func() db.ListRecorderSitesRow {
			r := row(1, 1, acct(5), "pro", "suspended")
			r.ServiceOverride = text("active")
			return r
		}(), true},
		"essential":           {row(1, 1, acct(5), "essential", "exempt"), true},
		"pro":                 {row(1, 1, acct(5), "pro", "active"), true},
		"premium":             {row(1, 1, acct(5), "premium", "active"), true},
		"status never stored": {row(1, 1, acct(5), "pro", ""), true},
		"past due, within its grace": {func() db.ListRecorderSitesRow {
			r := row(1, 1, acct(5), "pro", "past_due")
			r.GraceEndsAt = ts(now.Add(time.Hour))
			return r
		}(), true},
		"frozen, held active by staff": {func() db.ListRecorderSitesRow {
			r := row(1, 1, acct(5), "pro", "frozen")
			r.ServiceOverride = text("active")
			return r
		}(), true},
	} {
		sites, uncovered := recorderSitesAt([]db.ListRecorderSitesRow{tc.row}, now)
		if (len(sites) == 1) != tc.recorded || len(uncovered) != 0 {
			t.Errorf("%s: sites %+v uncovered %+v, want recorded %v", name, sites, uncovered, tc.recorded)
		}
	}

	// Several rows: cameras of one location are one site, in order; what is
	// stored for the location is carried; a location with no coordinates is
	// reported and never a site; a camera that is not recorded does not make
	// its location one, and is not listed at a location another camera does.
	stored := row(10, 1, acct(5), "pro", "active")
	stored.Timezone, stored.NwsStationID, stored.NwsStationMi = text("America/Chicago"), text("KNEW"), pgtype.Float4{Float32: 7.5, Valid: true}
	noCoords := row(30, 3, acct(6), "essential", "active")
	noCoords.Lat, noCoords.Lng = pgtype.Float8{}, pgtype.Float8{}
	noCoords2 := noCoords
	noCoords2.VideoID = 31
	halfCoords := row(40, 4, acct(6), "essential", "active")
	halfCoords.Lng = pgtype.Float8{}
	freeNoCoords := row(50, 5, acct(8), "", "exempt")
	freeNoCoords.Lat, freeNoCoords.Lng = pgtype.Float8{}, pgtype.Float8{}
	sites, uncovered := recorderSitesAt([]db.ListRecorderSitesRow{
		stored,
		row(11, 1, acct(9), "", "exempt"), // a free account's camera at a recorded location
		row(12, 1, acct(5), "pro", "active"),
		row(20, 2, acct(7), "pro", "frozen"), // only a frozen account's camera here
		noCoords, noCoords2, halfCoords, freeNoCoords,
		row(60, 6, acct(5), "pro", "active"),
	}, now)
	if len(sites) != 2 || len(uncovered) != 2 {
		t.Fatalf("sites %+v uncovered %+v", sites, uncovered)
	}
	a := sites[0]
	if a.LocationID != 1 || *a.AccountID != 5 || a.Lat != 29.95 || a.Lng != -90.07 || a.Timezone != "America/Chicago" ||
		a.StationID != "KNEW" || a.StationMi == nil || *a.StationMi != 7.5 || len(a.Cameras) != 2 || a.Cameras[0] != 10 || a.Cameras[1] != 12 {
		t.Errorf("site 1 = %+v", a)
	}
	if b := sites[1]; b.LocationID != 6 || b.StationID != "" || b.StationMi != nil || b.Timezone != "" || len(b.Cameras) != 1 {
		t.Errorf("site 6 = %+v", b)
	}
	if uncovered[0].LocationID != 3 || *uncovered[0].AccountID != 6 || uncovered[1].LocationID != 4 {
		t.Errorf("uncovered = %+v", uncovered)
	}
	// The owner stored with a location's samples: the location's own account
	// when it has one, else the lowest account id among its recorded cameras,
	// whatever order the cameras come in.
	own := func(r db.ListRecorderSitesRow, id int32) db.ListRecorderSitesRow {
		r.LocationAccountID = &id
		return r
	}
	bare := func(r db.ListRecorderSitesRow) db.ListRecorderSitesRow {
		r.Lat, r.Lng = pgtype.Float8{}, pgtype.Float8{}
		return r
	}
	sites, uncovered = recorderSitesAt([]db.ListRecorderSitesRow{
		row(10, 1, acct(9), "pro", "active"), row(11, 1, acct(4), "pro", "active"), row(12, 1, acct(6), "pro", "active"),
		row(13, 1, acct(2), "pro", "frozen"), // not recorded: its account does not count
		own(row(20, 2, acct(9), "pro", "active"), 30), own(row(21, 2, acct(4), "pro", "active"), 30),
		bare(row(30, 3, acct(9), "pro", "active")), bare(row(31, 3, acct(4), "pro", "active")),
	}, now)
	if len(sites) != 2 || len(uncovered) != 1 {
		t.Fatalf("sites %+v uncovered %+v", sites, uncovered)
	}
	if *sites[0].AccountID != 4 || len(sites[0].Cameras) != 3 {
		t.Errorf("several accounts' cameras: owner %d, want the lowest recorded one (4); cameras %v", *sites[0].AccountID, sites[0].Cameras)
	}
	if *sites[1].AccountID != 30 {
		t.Errorf("a location with its own account: owner %d, want 30", *sites[1].AccountID)
	}
	if *uncovered[0].AccountID != 4 {
		t.Errorf("uncovered location's owner = %d, want 4", *uncovered[0].AccountID)
	}
	if s, u := recorderSitesAt(nil, now); s == nil || u == nil || len(s)+len(u) != 0 {
		t.Errorf("no rows: %v %v", s, u)
	}
}
