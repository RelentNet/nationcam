package main

import (
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/brandon-relentnet/nationcam/api/internal/archive"
	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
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

// recorderSites turns the database's list of cameras the weather recorder
// may record into the recorder's sites, as of now.
func recorderSites(rows []db.ListRecorderSitesRow) ([]siteweather.Site, []siteweather.Uncovered) {
	return recorderSitesAt(rows, time.Now())
}

// recorderSitesAt is recorderSites at a given time: who the weather is
// recorded for (DAN-587). A location is recorded when it has coordinates and
// at least one of its cameras belongs to an account that plans.Resolve says
// records the weather right now (Spec.WeatherRecording): on a plan, in
// service. So a camera with no account, a free personal account and a
// company account that never paid are never recorded, and a frozen or ended
// account stops being recorded exactly as it stops being photographed,
// without anything being deleted. An account whose billing status this build
// does not know is not recorded either (fail closed).
//
// A location that would be recorded but has no coordinates is returned in
// the second list, for staff; nothing is recorded for it. Rows must come
// ordered by location, as ListRecorderSites gives them.
func recorderSitesAt(rows []db.ListRecorderSitesRow, now time.Time) ([]siteweather.Site, []siteweather.Uncovered) {
	sites, uncovered := []siteweather.Site{}, []siteweather.Uncovered{}
	// owner is the account stored with a location's samples: the location's
	// own when it has one, else the lowest account id among its recorded
	// cameras, whatever order the rows come in.
	owner := func(have *int32, r db.ListRecorderSitesRow) *int32 {
		if r.LocationAccountID != nil {
			return r.LocationAccountID
		}
		if have == nil || (r.AccountID != nil && *r.AccountID < *have) {
			return r.AccountID
		}
		return have
	}
	for _, r := range rows {
		svc := billing.Columns{HasAccount: r.AccountID != nil, Plan: r.AccountPlan, Status: r.BillingStatus,
			GraceEndsAt: r.GraceEndsAt, Override: r.ServiceOverride, OverrideUntil: r.ServiceOverrideUntil}.Resolve(now)
		// A billing status this build does not know is not recorded. Resolve
		// serves such an account like an exempt one, which is right for its
		// media (nothing of a customer's is switched off or deleted on a
		// guess); recording is the other way round, since it is a paid
		// feature and its rows are kept for good.
		if !svc.Spec.WeatherRecording || svc.State == plans.StateUnknown {
			continue
		}
		if !r.Lat.Valid || !r.Lng.Valid {
			if n := len(uncovered); n > 0 && uncovered[n-1].LocationID == r.SublocationID {
				uncovered[n-1].AccountID = owner(uncovered[n-1].AccountID, r)
				continue
			}
			uncovered = append(uncovered, siteweather.Uncovered{LocationID: r.SublocationID, AccountID: owner(nil, r)})
			continue
		}
		if n := len(sites); n > 0 && sites[n-1].LocationID == r.SublocationID {
			sites[n-1].Cameras = append(sites[n-1].Cameras, r.VideoID)
			sites[n-1].AccountID = owner(sites[n-1].AccountID, r)
			continue
		}
		s := siteweather.Site{
			LocationID: r.SublocationID, AccountID: owner(nil, r), Lat: r.Lat.Float64, Lng: r.Lng.Float64,
			Timezone: r.Timezone.String, StationID: r.NwsStationID.String, Cameras: []int32{r.VideoID},
		}
		if r.NwsStationMi.Valid {
			mi := float64(r.NwsStationMi.Float32)
			s.StationMi = &mi
		}
		sites = append(sites, s)
	}
	return sites, uncovered
}
