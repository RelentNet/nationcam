package handler

import (
	"context"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// RecorderAlerts is the weather recorder's read of the NWS products in force
// at a point (DAN-587): the same request and the same parsing as the public
// alerts route (fetchNWSAlerts), under the recorder's own User-Agent, and
// without that route's cache, which is kept per slug and would be no use to
// a job that asks once every 15 minutes.
func RecorderAlerts(userAgent string) func(ctx context.Context, lat, lng float64) ([]siteweather.Alert, error) {
	return func(ctx context.Context, lat, lng float64) ([]siteweather.Alert, error) {
		alerts, err := fetchNWSAlertsAs(ctx, userAgent, lat, lng)
		if err != nil {
			return nil, err
		}
		return recorderAlerts(alerts), nil
	}
}

// recorderAlerts keeps what the alert history stores of each alert.
func recorderAlerts(alerts []nwsAlert) []siteweather.Alert {
	at := func(s string) *time.Time {
		if t, ok := parseNWSTime(s); ok {
			return &t
		}
		return nil
	}
	out := make([]siteweather.Alert, 0, len(alerts))
	for _, a := range alerts {
		rec := siteweather.Alert{ID: a.ID, Event: a.Event, Severity: a.Severity, Headline: a.Headline, Onset: at(a.Onset)}
		if a.Ends != nil {
			rec.Ends = at(*a.Ends)
		}
		out = append(out, rec)
	}
	return out
}
