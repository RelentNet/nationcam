package handler

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/brandon-relentnet/nationcam/api/internal/siteweather"
)

// The weather recorder reads alerts with the public route's own request and
// parsing, under its own User-Agent; the public route's request is what it
// was.
func TestRecorderAlerts(t *testing.T) {
	var agents, urls []string
	status := http.StatusOK
	prev := alertsClient.Transport
	alertsClient.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		agents, urls = append(agents, r.Header.Get("User-Agent")), append(urls, r.URL.String())
		f, err := os.Open("testdata/nws_alerts.json")
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: status, Body: f, Header: http.Header{}, Request: r}, nil
	})
	t.Cleanup(func() { alertsClient.Transport = prev })

	ua := siteweather.NWSUserAgent("")
	got, err := RecorderAlerts(ua)(context.Background(), 29.95, -90.07)
	if err != nil {
		t.Fatal(err)
	}
	public, err := fetchNWSAlerts(context.Background(), 29.95, -90.07)
	if err != nil {
		t.Fatal(err)
	}
	if len(agents) != 2 || agents[0] != ua || strings.Contains(agents[0], "@") {
		t.Fatalf("the recorder's User-Agent = %q, want %q with no email address", agents, ua)
	}
	if agents[1] != nwsUserAgent || urls[0] != urls[1] || urls[0] != "https://api.weather.gov/alerts/active?point=29.9500,-90.0700" {
		t.Errorf("the public fetch changed: agent %q, urls %q", agents[1], urls)
	}

	// The same alerts, reduced to what the history keeps.
	if len(got) == 0 || len(got) != len(public) {
		t.Fatalf("%d recorder alerts, %d public", len(got), len(public))
	}
	for i, a := range got {
		p := public[i]
		if a.ID != p.ID || a.ID == "" || a.Event != p.Event || a.Severity != p.Severity || a.Headline != p.Headline {
			t.Errorf("alert %d = %+v, public %+v", i, a, p)
		}
		if onset, ok := parseNWSTime(p.Onset); ok != (a.Onset != nil) || (ok && !a.Onset.Equal(onset)) {
			t.Errorf("alert %d onset = %v, public %q", i, a.Onset, p.Onset)
		}
		if (p.Ends != nil) != (a.Ends != nil) {
			t.Errorf("alert %d ends = %v, public %v", i, a.Ends, p.Ends)
		}
	}

	// A failing upstream is an error for the recorder to count, not an empty list.
	status = http.StatusServiceUnavailable
	if _, err := RecorderAlerts(ua)(context.Background(), 29.95, -90.07); err == nil {
		t.Error("a 503 from the NWS read as no alerts")
	}
}
