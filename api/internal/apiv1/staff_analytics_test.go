package apiv1

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/brandon-relentnet/nationcam/api/internal/analytics"
)

func TestStaffAnalyticsAuthAndDays(t *testing.T) {
	var seenDays int
	deps := Deps{
		Store: &fakeStore{},
		Analytics: func(_ context.Context, days int) (*analytics.Report, error) {
			seenDays = days
			return &analytics.Report{
				Days:          days,
				GeneratedAt:   "2026-12-15T09:00:00Z",
				TrafficStatus: "ok",
				Traffic: &analytics.TrafficReport{
					ActiveVisitors: 3,
					Pageviews:      500,
					Visitors:       200,
					Daily:          []analytics.TrafficDay{},
					TopPages:       []analytics.MetricRow{},
					TopReferrers:   []analytics.MetricRow{},
					TopCountries:   []analytics.MetricRow{},
					TopDevices:     []analytics.MetricRow{},
					TopEvents:      []analytics.MetricRow{},
				},
				Ads: analytics.AdReport{
					TotalImpressions: 120,
					TotalClicks:      6,
					Daily:            []analytics.AdDay{},
					Campaigns:        []analytics.AdCampaignRow{},
				},
				Business:   analytics.BusinessReport{LeadsByKind: []analytics.KindCount{}},
				TopCameras: []analytics.CameraRank{},
			}, nil
		},
	}
	h := routerFor(t, deps)

	// Non-staff user is refused.
	if rec := call(t, h, http.MethodGet, "/v1/staff/analytics", map[string]string{"X-Test-User": "alice"}, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-staff status = %d, want 403", rec.Code)
	}

	// Invalid days rejected.
	if rec := call(t, h, http.MethodGet, "/v1/staff/analytics?days=15", staff(), nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid days status = %d, want 422", rec.Code)
	}

	// Staff succeeds and passes days through.
	rec := call(t, h, http.MethodGet, "/v1/staff/analytics?days=7", staff(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("staff status = %d: %s", rec.Code, rec.Body.String())
	}
	if seenDays != 7 {
		t.Fatalf("seenDays = %d, want 7", seenDays)
	}
	var body analytics.Report
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Ads.TotalImpressions != 120 || body.Traffic == nil || body.Traffic.ActiveVisitors != 3 {
		t.Fatalf("unexpected body: %+v", body)
	}
}
