package apiv1

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/analytics"
)

type staffAnalyticsInput struct {
	Days int `query:"days" default:"30" enum:"7,30,90" doc:"Trailing UTC days to report (7, 30, or 90)"`
}

type staffAnalyticsOutput struct {
	Body *analytics.Report
}

func registerStaffAnalytics(api huma.API, d Deps) {
	op := staffOp(
		"get-staff-analytics",
		http.MethodGet,
		"/staff/analytics",
		"Site traffic, sponsor ads, and lead analytics",
		"Returns exact Postgres ad impression/click counts, top cameras, business funnel counts, and live Umami web traffic for the trailing 7, 30, or 90 days.",
	)
	huma.Register(api, op, func(ctx context.Context, in *staffAnalyticsInput) (*staffAnalyticsOutput, error) {
		if d.Analytics == nil {
			return nil, fail(ctx, http.StatusServiceUnavailable, "analytics service not configured", nil)
		}
		rep, err := d.Analytics(ctx, in.Days)
		if err != nil {
			return nil, fail(ctx, http.StatusInternalServerError, "could not load analytics", err)
		}
		return &staffAnalyticsOutput{Body: rep}, nil
	})
}
