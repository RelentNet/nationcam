package main

import (
	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// retentionPolicies turns the database's view of every account-owned camera
// into what the archive's retention pass takes. The rule itself comes from
// plans.For, the one place that says what a plan gives.
func retentionPolicies(rows []db.ListCameraRetentionRow) map[int32]archive.Policy {
	out := make(map[int32]archive.Policy, len(rows))
	for _, r := range rows {
		var plan, override *string
		if r.Plan.Valid {
			plan = &r.Plan.String
		}
		if r.PhotoRetention.Valid {
			override = &r.PhotoRetention.String
		}
		p := archive.Policy{Rule: archive.Rule(plans.For(true, plan, override).Retention)}
		if r.ProjectEndDate.Valid {
			end := r.ProjectEndDate.Time
			p.ProjectEnd = &end
		}
		out[r.VideoID] = p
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
			VideoID: v.VideoID, Src: v.Src, Projection: v.Projection,
			IntervalMinutes: plans.EffectiveCaptureMinutes(int(v.CaptureIntervalMinutes), spec),
		})
	}
	return sources
}
