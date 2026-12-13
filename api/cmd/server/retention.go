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
