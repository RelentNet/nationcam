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
	got := retentionPolicies([]db.ListCameraRetentionRow{
		{VideoID: 1, AccountID: 10},                          // account, no plan
		{VideoID: 2, AccountID: 11, Plan: text("essential")}, // running project
		{VideoID: 3, AccountID: 11, Plan: text("essential"), ProjectEndDate: pgtype.Date{Time: end, Valid: true}},
		{VideoID: 4, AccountID: 12, Plan: text("pro")},
		{VideoID: 5, AccountID: 13, Plan: text("premium")},
		{VideoID: 6, AccountID: 14, Plan: text("pro"), PhotoRetention: text("permanent")}, // override
		{VideoID: 7, AccountID: 15, PhotoRetention: text("3y")},                           // override, no plan
		{VideoID: 8, AccountID: 16, Plan: text("enterprise")},                             // a plan a newer build stored
	})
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
