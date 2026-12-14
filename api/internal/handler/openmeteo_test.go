package handler

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
)

const testOpenMeteoKey = "om-secret-key-7f3a9"

// keyedUpstream records every URL asked for, then answers as the golden
// stand-in would for the free host. failMarine makes the marine call a 400
// and failAir the air-quality call a transport error, so their error
// messages (which name the URL) can be checked.
type keyedUpstream struct {
	golden              *goldenUpstream
	mu                  sync.Mutex
	urls                []string
	failMarine, failAir bool
}

func (k *keyedUpstream) RoundTrip(req *http.Request) (*http.Response, error) {
	k.mu.Lock()
	k.urls = append(k.urls, req.URL.String())
	k.mu.Unlock()
	if k.failAir && strings.Contains(req.URL.Host, "air-quality") {
		return nil, errors.New("connection refused")
	}
	if k.failMarine && strings.Contains(req.URL.Host, "marine") {
		rec := httptest.NewRecorder()
		rec.WriteHeader(http.StatusBadRequest)
		res := rec.Result()
		res.Request = req
		return res, nil
	}
	free := req.Clone(req.Context())
	u := *req.URL
	u.Host = strings.TrimPrefix(u.Host, "customer-")
	q := u.Query()
	q.Del("apikey")
	u.RawQuery = q.Encode()
	free.URL = &u
	return k.golden.RoundTrip(free)
}

func (k *keyedUpstream) asked() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]string(nil), k.urls...)
}

func useKeyedUpstream(t *testing.T, key string) *keyedUpstream {
	t.Helper()
	u := &keyedUpstream{golden: &goldenUpstream{}}
	old := weatherClient.Transport
	weatherClient.Transport = u
	SetOpenMeteoKey(key)
	t.Cleanup(func() { weatherClient.Transport = old; SetOpenMeteoKey("") })
	return u
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

func siteRouter(t *testing.T) (http.Handler, *fakeRedisServer) {
	t.Helper()
	c, fr := newReadableCache(t)
	r := chi.NewRouter()
	r.Get("/sublocations/{slug}/weather", getWeather(publicSiteFake, c))
	r.Get("/sublocations/{slug}/conditions", getConditions(publicSiteFake, c))
	return r, fr
}

func getBody(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

// Without a key every Open-Meteo URL is exactly what it was: the free host
// and no apikey (the public goldens pin the bodies).
func TestOpenMeteoURLsWithoutKey(t *testing.T) {
	SetOpenMeteoKey("")
	q := url.Values{"latitude": {"29.9500"}, "longitude": {"-90.0700"}, "current": {"us_aqi"}}
	for host, path := range map[string]string{
		"api.open-meteo.com": "/v1/forecast", "air-quality-api.open-meteo.com": "/v1/air-quality", "marine-api.open-meteo.com": "/v1/marine",
	} {
		if got, want := openMeteoURL(host, path, q), "https://"+host+path+"?"+q.Encode(); got != want {
			t.Errorf("%s: %s, want %s", host, got, want)
		}
	}
	up := useKeyedUpstream(t, "")
	h, _ := siteRouter(t)
	for _, p := range []string{"/sublocations/" + goldenVenice + "/weather", "/sublocations/" + goldenVenice + "/conditions"} {
		if code, body := getBody(t, h, p); code != 200 {
			t.Fatalf("%s: %d %s", p, code, body)
		}
	}
	n := 0
	for _, u := range up.asked() {
		if !strings.Contains(u, "open-meteo.com") {
			continue
		}
		n++
		if strings.Contains(u, "customer-") || strings.Contains(u, "apikey") {
			t.Errorf("without a key: %s", u)
		}
	}
	if n != 4 { // forecast, marine and air quality for the panel; forecast for the page
		t.Errorf("%d Open-Meteo calls: %v", n, up.asked())
	}
}

// With the key every Open-Meteo call the weather panel and the conditions
// page make goes to the customer host with it, the answers are the same,
// and the key is in no log line, cache key or response.
func TestOpenMeteoURLsWithKey(t *testing.T) {
	// The bodies without the key, to compare with.
	SetOpenMeteoKey("")
	plain := map[string]string{}
	{
		old := weatherClient.Transport
		weatherClient.Transport = &goldenUpstream{}
		h, _ := siteRouter(t)
		for _, p := range []string{"/sublocations/" + goldenVenice + "/weather", "/sublocations/" + goldenVenice + "/conditions"} {
			_, plain[p] = getBody(t, h, p)
		}
		weatherClient.Transport = old
	}

	logs := captureLogs(t)
	up := useKeyedUpstream(t, testOpenMeteoKey)
	h, fr := siteRouter(t)
	for p, want := range plain {
		code, body := getBody(t, h, p)
		if code != 200 || body != want {
			t.Errorf("%s with the key: %d\n got %s\nwant %s", p, code, body, want)
		}
	}
	hosts := map[string]bool{}
	for _, raw := range up.asked() {
		if !strings.Contains(raw, "open-meteo.com") {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		hosts[u.Host] = true
		if !strings.HasPrefix(u.Host, "customer-") || u.Query().Get("apikey") != testOpenMeteoKey {
			t.Errorf("with the key: %s", raw)
		}
	}
	for _, h := range []string{"customer-api.open-meteo.com", "customer-air-quality-api.open-meteo.com", "customer-marine-api.open-meteo.com"} {
		if !hosts[h] {
			t.Errorf("%s was never called: %v", h, hosts)
		}
	}
	for _, k := range fr.keys() {
		if strings.Contains(k, testOpenMeteoKey) {
			t.Errorf("cache key holds the key: %s", k)
		}
	}
	fr.mu.Lock()
	for k, v := range fr.data {
		if strings.Contains(v, testOpenMeteoKey) {
			t.Errorf("cache entry %s holds the key", k)
		}
	}
	fr.mu.Unlock()
	if strings.Contains(logs.String(), testOpenMeteoKey) {
		t.Errorf("a log line holds the key: %s", logs.String())
	}
}

// An upstream that refuses, or cannot be reached, gives an error that names
// the URL; with the key that URL must not carry it.
func TestOpenMeteoErrorsNeverEchoTheKey(t *testing.T) {
	logs := captureLogs(t)
	up := useKeyedUpstream(t, testOpenMeteoKey)
	up.failMarine, up.failAir = true, true
	ctx := context.Background()

	_, airErr := fetchAirQuality(ctx, testLat, testLon)
	q := url.Values{"latitude": {"1"}}
	marineErr := fetchJSON(ctx, openMeteoURL("marine-api.open-meteo.com", "/v1/marine", q), &struct{}{})
	for name, err := range map[string]error{"transport error": airErr, "status error": marineErr} {
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		msg := err.Error()
		if strings.Contains(msg, testOpenMeteoKey) {
			t.Errorf("%s echoes the key: %s", name, msg)
		}
		if !strings.Contains(msg, "customer-") || !strings.Contains(msg, "REDACTED") {
			t.Errorf("%s should still name the (redacted) URL: %s", name, msg)
		}
	}
	var ue *url.Error
	if !errors.As(airErr, &ue) {
		t.Errorf("the transport error lost its type: %T", airErr)
	}

	// The whole panel with both best-effort calls failing logs them, keyless.
	h, _ := siteRouter(t)
	if code, body := getBody(t, h, "/sublocations/"+goldenVenice+"/weather"); code != 200 || strings.Contains(body, testOpenMeteoKey) {
		t.Errorf("weather: %d %s", code, body)
	}
	if !strings.Contains(logs.String(), "marine weather fetch failed") || !strings.Contains(logs.String(), "air quality fetch failed") {
		t.Errorf("the failures were not logged: %s", logs.String())
	}
	if strings.Contains(logs.String(), testOpenMeteoKey) {
		t.Errorf("a log line holds the key: %s", logs.String())
	}
}
