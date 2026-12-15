package analytics

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestUmamiClientFetchAndCacheAndSingleflightReauth(t *testing.T) {
	var logins atomic.Int32
	var statsHits atomic.Int32
	var forceExpired atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/login":
			n := logins.Add(1)
			time.Sleep(25 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"token": "tok-" + string(rune('0'+n)),
			})
			return
		}

		if forceExpired.Load() && r.Header.Get("Authorization") == "Bearer tok-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/websites/site-1/active":
			_, _ = w.Write([]byte(`{"visitors":7}`))
		case "/api/websites/site-1/stats":
			statsHits.Add(1)
			_, _ = w.Write([]byte(`{"pageviews":1200,"visitors":450,"visits":500,"bounces":180,"totaltime":42000,"comparison":{"pageviews":900,"visitors":350}}`))
		case "/api/websites/site-1/pageviews":
			_, _ = w.Write([]byte(`{"pageviews":[{"x":"2026-12-14 00:00:00","y":600},{"x":"2026-12-15 00:00:00","y":600}],"sessions":[{"x":"2026-12-14 00:00:00","y":210},{"x":"2026-12-15 00:00:00","y":240}]}`))
		case "/api/websites/site-1/metrics":
			switch r.URL.Query().Get("type") {
			case "path":
				_, _ = w.Write([]byte(`[{"x":"/","y":700},{"x":"/construction","y":180}]`))
			case "referrer":
				_, _ = w.Write([]byte(`[{"x":"","y":300},{"x":"google.com","y":150}]`))
			case "country":
				_, _ = w.Write([]byte(`[{"x":"US","y":430}]`))
			case "device":
				_, _ = w.Write([]byte(`[{"x":"desktop","y":290},{"x":"mobile","y":160}]`))
			case "event":
				_, _ = w.Write([]byte(`[{"x":"construction_quote","y":4}]`))
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	client := NewUmamiClient(srv.URL, "site-1", "relentnet-reader", "secret")
	client.Now = func() time.Time { return now }
	client.CacheTTL = 60 * time.Second

	got, err := client.Fetch(context.Background(), 30)
	if err != nil {
		t.Fatalf("Fetch(30): %v", err)
	}
	if got.ActiveVisitors != 7 || got.Pageviews != 1200 || got.Visitors != 450 || got.PrevPageviews != 900 {
		t.Fatalf("unexpected stats: %+v", got)
	}
	if len(got.Daily) != 2 || got.Daily[0].Date != "2026-12-14" || got.Daily[0].Sessions != 210 {
		t.Fatalf("unexpected daily: %+v", got.Daily)
	}
	if len(got.TopReferrers) != 2 || got.TopReferrers[0].Label != "(direct)" {
		t.Fatalf("unexpected referrers: %+v", got.TopReferrers)
	}
	if logins.Load() != 1 || statsHits.Load() != 1 {
		t.Fatalf("expected 1 login and 1 stats hit, got %d / %d", logins.Load(), statsHits.Load())
	}

	// Second call within TTL uses cache.
	if _, err := client.Fetch(context.Background(), 30); err != nil {
		t.Fatalf("cached Fetch(30): %v", err)
	}
	if statsHits.Load() != 1 {
		t.Fatalf("expected cache hit, got %d stats hits", statsHits.Load())
	}

	// Advance past TTL and simulate expired JWT -> 8 parallel 401s coalesce to 1 refresh.
	now = now.Add(2 * time.Minute)
	forceExpired.Store(true)
	if _, err := client.Fetch(context.Background(), 30); err != nil {
		t.Fatalf("reauth Fetch(30): %v", err)
	}
	if logins.Load() != 2 {
		t.Fatalf("expected exactly 2 total logins after coalesced re-auth, got %d", logins.Load())
	}
}

func TestUmamiClientBlocksRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/steal", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	client := NewUmamiClient(srv.URL, "site-1", "u", "p")
	if _, err := client.Fetch(context.Background(), 7); err == nil {
		t.Fatal("expected redirect to fail login rather than forwarding credentials")
	}
}

func TestServiceHandlesTypedNilUmamiClient(t *testing.T) {
	var nilClient *UmamiClient
	svc := &Service{Traffic: nilClient}
	rep, err := svc.Report(context.Background(), 7)
	if err != nil {
		t.Fatalf("typed-nil UmamiClient should not fail: %v", err)
	}
	if rep.TrafficStatus != "unconfigured" || rep.Traffic != nil {
		t.Fatalf("expected unconfigured report, got %+v", rep)
	}
}

func TestServiceDegradesWhenUmamiErrors(t *testing.T) {
	bad := NewUmamiClient("http://127.0.0.1:1", "site-1", "u", "p")
	bad.HTTP = &http.Client{Timeout: 200 * time.Millisecond}

	svc := &Service{Traffic: bad}
	rep, err := svc.Report(context.Background(), 7)
	if err != nil {
		t.Fatalf("Report should degrade gracefully, got error: %v", err)
	}
	if rep.Days != 7 || rep.TrafficStatus != "error" || rep.Traffic != nil {
		t.Fatalf("unexpected report: %+v", rep)
	}
}

func TestNewUmamiClientValidation(t *testing.T) {
	if NewUmamiClient("", "id", "u", "p") != nil {
		t.Fatal("expected nil when URL missing")
	}
	if NewUmamiClient("ftp://analytics.relentnet.dev", "id", "u", "p") != nil {
		t.Fatal("expected nil for non-http scheme")
	}
	if NewUmamiClient("https://analytics.relentnet.dev", "id", "u", "") != nil {
		t.Fatal("expected nil when password missing")
	}
}
