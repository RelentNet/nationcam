package main

import (
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// retentionPolicies turns the database's view of every account and every
// account-owned camera into what the archive's reconcile and retention
// passes take. The rule itself comes from plans.For, the one place that says
// what a plan gives.
func retentionPolicies(accounts []db.ListAccountRetentionRow, cameras []db.ListCameraRetentionRow) archive.Policies {
	rule := func(plan, override pgtype.Text) archive.Rule {
		var p, o *string
		if plan.Valid {
			p = &plan.String
		}
		if override.Valid {
			o = &override.String
		}
		return archive.Rule(plans.For(true, p, o).Retention)
	}
	end := func(d pgtype.Date) *time.Time {
		if !d.Valid {
			return nil
		}
		t := d.Time
		return &t
	}
	out := archive.Policies{
		Accounts: make(map[int32]archive.AccountPolicy, len(accounts)),
		Cameras:  make(map[int32]archive.Policy, len(cameras)),
	}
	for _, a := range accounts {
		out.Accounts[a.AccountID] = archive.AccountPolicy{Rule: rule(a.Plan, a.PhotoRetention), ProjectEnd: end(a.ProjectEndDate)}
	}
	for _, r := range cameras {
		out.Cameras[r.VideoID] = archive.Policy{AccountID: r.AccountID, Rule: rule(r.Plan, r.PhotoRetention), ProjectEnd: end(r.ProjectEndDate)}
	}
	return out
}

// archiveSources turns the database's list of cameras to capture into the
// job's. How often each is captured is plans' answer, not the row's: the
// stored interval, or the plan's fastest when that is slower (DAN-208), so a
// camera set to one minute whose account has lost its plan is captured every
// 15 without the row being touched.
func archiveSources(rows []db.ListArchiveSourcesRow) []archive.Source {
	sources := make([]archive.Source, 0, len(rows))
	for _, v := range rows {
		var plan *string
		if v.AccountPlan.Valid {
			plan = &v.AccountPlan.String
		}
		spec := plans.For(v.AccountID != nil, plan, nil)
		sources = append(sources, archive.Source{
			VideoID: v.VideoID, AccountID: archive.KeyOf(v.VideoID, v.AccountID).AccountID,
			Src: v.Src, StillSrc: v.StillSrc, Projection: v.Projection,
			IntervalMinutes: plans.EffectiveCaptureMinutes(int(v.CaptureIntervalMinutes), spec),
		})
	}
	return sources
}
