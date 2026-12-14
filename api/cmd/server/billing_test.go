package main

import (
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

var billNow = time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)

func btext(s string) pgtype.Text         { return pgtype.Text{String: s, Valid: s != ""} }
func bts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// An exempt account, with or without a plan, and a camera with no account
// are captured exactly as before billing existed: the row with its billing
// columns filled in as the database fills them ('exempt') gives the same
// sources as the row without them, public or private.
func TestArchiveSourcesExemptIsUnchanged(t *testing.T) {
	acct := func(id int32) *int32 { return &id }
	base := []db.ListArchiveSourcesRow{
		{VideoID: 1, Src: "a", CaptureIntervalMinutes: 15},
		{VideoID: 2, Src: "b", CaptureIntervalMinutes: 1},
		{VideoID: 3, Src: "c", CaptureIntervalMinutes: 1, AccountID: acct(10)},
		{VideoID: 4, Src: "d", CaptureIntervalMinutes: 1, AccountID: acct(11), AccountPlan: btext("essential")},
		{VideoID: 5, Src: "e", CaptureIntervalMinutes: 1, AccountID: acct(12), AccountPlan: btext("pro")},
		{VideoID: 6, Src: "f", CaptureIntervalMinutes: 5, AccountID: acct(13), AccountPlan: btext("premium")},
		{VideoID: 7, Src: "g", CaptureIntervalMinutes: 1, AccountID: acct(14), AccountPlan: btext("enterprise")},
	}
	want := archiveSources(base)
	for _, private := range []bool{false, true} {
		rows := append([]db.ListArchiveSourcesRow(nil), base...)
		for i := range rows {
			rows[i].BillingStatus, rows[i].Private = plans.StatusExempt, private
			// Dates left over from an earlier state change nothing.
			rows[i].GraceEndsAt = bts(billNow.Add(-time.Hour))
		}
		if got := archiveSourcesAt(rows, billNow); !reflect.DeepEqual(got, want) {
			t.Errorf("private=%v:\n got %+v\nwant %+v", private, got, want)
		}
	}
	if want[4].IntervalMinutes != 1 || want[2].IntervalMinutes != 15 {
		t.Fatalf("the baseline itself is off: %+v", want)
	}
}

// A frozen account's private cameras are not photographed; its public ones
// are, at the standard interval. Capture is back the moment the account is.
func TestArchiveSourcesFreeze(t *testing.T) {
	acct := func(id int32) *int32 { return &id }
	row := func(id int32, private bool, status string, mut ...func(*db.ListArchiveSourcesRow)) db.ListArchiveSourcesRow {
		// Every camera has a still source: one that is not on the streaming
		// server is skipped while frozen like any other.
		r := db.ListArchiveSourcesRow{VideoID: id, Src: "s", StillSrc: "https://dot.example/cam.jpg", CaptureIntervalMinutes: 1, AccountID: acct(20),
			AccountPlan: btext("pro"), Private: private, BillingStatus: status}
		for _, m := range mut {
			m(&r)
		}
		return r
	}
	graceAt := func(t time.Time) func(*db.ListArchiveSourcesRow) {
		return func(r *db.ListArchiveSourcesRow) { r.GraceEndsAt = bts(t) }
	}
	override := func(mode string, until *time.Time) func(*db.ListArchiveSourcesRow) {
		return func(r *db.ListArchiveSourcesRow) {
			r.ServiceOverride = btext(mode)
			if until != nil {
				r.ServiceOverrideUntil = bts(*until)
			}
		}
	}
	later, earlier := billNow.Add(time.Hour), billNow.Add(-time.Hour)
	rows := []db.ListArchiveSourcesRow{
		row(1, true, plans.StatusActive),
		row(2, true, plans.StatusPastDue, graceAt(later)),
		row(3, true, plans.StatusPastDue, graceAt(billNow)), // grace over: frozen without the job
		row(4, false, plans.StatusPastDue, graceAt(earlier)),
		row(5, true, plans.StatusFrozen),
		row(6, false, plans.StatusFrozen),
		row(7, true, plans.StatusEnded),
		row(8, false, plans.StatusEnded),
		row(9, true, plans.StatusUnpaid),
		row(10, true, plans.StatusFrozen, override(plans.OverrideActive, nil)),
		row(11, true, plans.StatusActive, override(plans.OverrideFrozen, &later)),
		row(12, true, plans.StatusActive, override(plans.OverrideFrozen, &earlier)),
		row(13, true, "suspended"), // a status a newer build stored: served
	}
	got := map[int32]int{}
	for _, s := range archiveSourcesAt(rows, billNow) {
		got[s.VideoID] = s.IntervalMinutes
		if s.StillSrc != "https://dot.example/cam.jpg" {
			t.Errorf("camera %d: still source = %q, not carried to the job", s.VideoID, s.StillSrc)
		}
	}
	want := map[int32]int{1: 1, 2: 1, 4: 15, 6: 15, 8: 15, 10: 1, 12: 1, 13: 1}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("captured = %v\n    want %v", got, want)
	}
}

// Retention by billing state: the plan's rule while service is on, every
// photo held while frozen (and past grace, with no job having run), standard
// only once ended.
func TestRetentionPoliciesByBillingState(t *testing.T) {
	later, earlier := billNow.Add(time.Hour), billNow.Add(-time.Hour)
	accounts := []db.ListAccountRetentionRow{
		{AccountID: 1, Plan: btext("pro"), BillingStatus: plans.StatusExempt},
		{AccountID: 2, Plan: btext("pro"), BillingStatus: plans.StatusActive},
		{AccountID: 3, Plan: btext("pro"), BillingStatus: plans.StatusPastDue, GraceEndsAt: bts(later)},
		{AccountID: 4, Plan: btext("pro"), BillingStatus: plans.StatusPastDue, GraceEndsAt: bts(earlier)},
		{AccountID: 5, Plan: btext("premium"), BillingStatus: plans.StatusFrozen},
		{AccountID: 6, Plan: btext("premium"), BillingStatus: plans.StatusEnded},
		{AccountID: 7, BillingStatus: plans.StatusUnpaid},
		{AccountID: 8, Plan: btext("pro"), BillingStatus: plans.StatusFrozen, ServiceOverride: btext(plans.OverrideActive)},
		{AccountID: 9, Plan: btext("pro"), BillingStatus: plans.StatusActive, ServiceOverride: btext(plans.OverrideFrozen)},
		{AccountID: 10, Plan: btext("pro"), BillingStatus: "suspended"},
		{AccountID: 11, BillingStatus: plans.StatusFrozen}, // no plan: still held
	}
	var cameras []db.ListCameraRetentionRow
	for _, a := range accounts {
		cameras = append(cameras, db.ListCameraRetentionRow{VideoID: 100 + a.AccountID, AccountID: a.AccountID, Plan: a.Plan,
			PhotoRetention: a.PhotoRetention, BillingStatus: a.BillingStatus, GraceEndsAt: a.GraceEndsAt,
			ServiceOverride: a.ServiceOverride, ServiceOverrideUntil: a.ServiceOverrideUntil})
	}
	p := retentionPoliciesAt(accounts, cameras, billNow)
	hold := archive.Rule(plans.RetentionHold)
	want := map[int32]archive.Rule{
		1: archive.Rule3Y, 2: archive.Rule3Y, 3: archive.Rule3Y, 4: hold, 5: hold, 6: archive.RuleStandard,
		7: archive.RuleStandard, 8: archive.Rule3Y, 9: hold, 10: archive.Rule(plans.RetentionUnknown), 11: hold,
	}
	for id, rule := range want {
		if got := p.Accounts[id].Rule; got != rule {
			t.Errorf("account %d: rule %q, want %q", id, got, rule)
		}
		if got := p.Cameras[100+id].Rule; got != rule {
			t.Errorf("camera of account %d: rule %q, want %q", id, got, rule)
		}
	}
	if hold != archive.RuleHold {
		t.Errorf("archive calls the rule %q, plans %q", archive.RuleHold, plans.RetentionHold)
	}
	// Held and unknown rules delete nothing, however old the day.
	old := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, id := range []int32{4, 5, 9, 10, 11} {
		if d := archive.Decide(p.Accounts[id].Rule, old, billNow, nil); d != archive.KeepAll {
			t.Errorf("account %d: decision %d, want KeepAll", id, d)
		}
	}
}

// An exempt account's policy is the one its plan gave before billing.
func TestRetentionPoliciesExemptIsUnchanged(t *testing.T) {
	base := []db.ListAccountRetentionRow{
		{AccountID: 10}, {AccountID: 11, Plan: btext("essential")}, {AccountID: 12, Plan: btext("pro")},
		{AccountID: 13, Plan: btext("premium")}, {AccountID: 14, Plan: btext("pro"), PhotoRetention: btext("permanent")},
		{AccountID: 15, PhotoRetention: btext("3y")}, {AccountID: 16, Plan: btext("enterprise")},
	}
	var cams []db.ListCameraRetentionRow
	for _, a := range base {
		cams = append(cams, db.ListCameraRetentionRow{VideoID: a.AccountID, AccountID: a.AccountID, Plan: a.Plan, PhotoRetention: a.PhotoRetention})
	}
	want := retentionPolicies(base, cams)
	for i := range base {
		base[i].BillingStatus, cams[i].BillingStatus = plans.StatusExempt, plans.StatusExempt
		base[i].GraceEndsAt, cams[i].GraceEndsAt = bts(billNow.Add(-time.Hour)), bts(billNow.Add(-time.Hour))
	}
	if got := retentionPoliciesAt(base, cams, billNow); !reflect.DeepEqual(got, want) {
		t.Errorf("exempt policies differ:\n got %+v\nwant %+v", got, want)
	}
	for id, rule := range map[int32]archive.Rule{10: archive.RuleStandard, 11: archive.RuleProjectPlus1Y, 12: archive.Rule3Y,
		13: archive.RulePermanent, 14: archive.RulePermanent, 15: archive.Rule3Y, 16: archive.Rule(plans.RetentionUnknown)} {
		if want.Accounts[id].Rule != rule {
			t.Errorf("account %d: %q, want %q", id, want.Accounts[id].Rule, rule)
		}
	}
}
