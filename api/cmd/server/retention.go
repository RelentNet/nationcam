package main

import (
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// retentionPolicies turns the database's view of every account and every
// account-owned camera into what the archive's reconcile and retention
// passes take, as of now.
func retentionPolicies(accounts []db.ListAccountRetentionRow, cameras []db.ListCameraRetentionRow) archive.Policies {
	return retentionPoliciesAt(accounts, cameras, time.Now())
}

// retentionPoliciesAt is retentionPolicies at a given time. The rule comes
// from plans.Resolve, the one place that says what an account gets: its
// plan's rule while its service is on, "hold" (keep every photo) while it is
// frozen for non-payment, and the standard rule only once the billing job
// has written it off as ended (DAN-627).
func retentionPoliciesAt(accounts []db.ListAccountRetentionRow, cameras []db.ListCameraRetentionRow, now time.Time) archive.Policies {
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
		rule := billing.Columns{HasAccount: true, Plan: a.Plan, PhotoRetention: a.PhotoRetention, Status: a.BillingStatus,
			GraceEndsAt: a.GraceEndsAt, Override: a.ServiceOverride, OverrideUntil: a.ServiceOverrideUntil}.Resolve(now).Spec.Retention
		out.Accounts[a.AccountID] = archive.AccountPolicy{Rule: archive.Rule(rule), ProjectEnd: end(a.ProjectEndDate)}
	}
	for _, r := range cameras {
		rule := billing.Columns{HasAccount: true, Plan: r.Plan, PhotoRetention: r.PhotoRetention, Status: r.BillingStatus,
			GraceEndsAt: r.GraceEndsAt, Override: r.ServiceOverride, OverrideUntil: r.ServiceOverrideUntil}.Resolve(now).Spec.Retention
		out.Cameras[r.VideoID] = archive.Policy{AccountID: r.AccountID, Rule: archive.Rule(rule), ProjectEnd: end(r.ProjectEndDate)}
	}
	return out
}

// archiveSources turns the database's list of cameras to capture into the
// job's, as of now.
func archiveSources(rows []db.ListArchiveSourcesRow) []archive.Source {
	return archiveSourcesAt(rows, time.Now())
}

// archiveSourcesAt is archiveSources at a given time. How often each camera
// is captured is plans' answer, not the row's: the stored interval, or the
// fastest its account is entitled to when that is slower (DAN-208), so a
// camera set to one minute whose account has lost its plan is captured every
// 15 without the row being touched. A private camera of an account whose
// service is off (frozen, DAN-627) is not captured at all; its public
// cameras still are, at the standard interval.
func archiveSourcesAt(rows []db.ListArchiveSourcesRow, now time.Time) []archive.Source {
	sources := make([]archive.Source, 0, len(rows))
	for _, v := range rows {
		svc := billing.Columns{HasAccount: v.AccountID != nil, Plan: v.AccountPlan, Status: v.BillingStatus,
			GraceEndsAt: v.GraceEndsAt, Override: v.ServiceOverride, OverrideUntil: v.ServiceOverrideUntil}.Resolve(now)
		if v.Private && !svc.PrivateOn {
			continue
		}
		sources = append(sources, archive.Source{
			VideoID: v.VideoID, AccountID: archive.KeyOf(v.VideoID, v.AccountID).AccountID,
			Src: v.Src, StillSrc: v.StillSrc, Projection: v.Projection,
			IntervalMinutes: plans.EffectiveCaptureMinutes(int(v.CaptureIntervalMinutes), svc.Spec),
		})
	}
	return sources
}
