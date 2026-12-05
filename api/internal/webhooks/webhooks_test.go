package webhooks

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/db"
)

type fakeQueue struct {
	due       []db.ClaimWebhookDeliveriesRow
	delivered []int64
	retries   []db.MarkWebhookRetryParams
	failed    []db.MarkWebhookFailedParams
}

func (f *fakeQueue) ClaimWebhookDeliveries(context.Context, int32) ([]db.ClaimWebhookDeliveriesRow, error) {
	d := f.due
	f.due = nil
	return d, nil
}
func (f *fakeQueue) MarkWebhookDelivered(_ context.Context, a db.MarkWebhookDeliveredParams) error {
	f.delivered = append(f.delivered, a.DeliveryID)
	return nil
}
func (f *fakeQueue) MarkWebhookRetry(_ context.Context, a db.MarkWebhookRetryParams) error {
	f.retries = append(f.retries, a)
	return nil
}
func (f *fakeQueue) MarkWebhookFailed(_ context.Context, a db.MarkWebhookFailedParams) error {
	f.failed = append(f.failed, a)
	return nil
}
func (f *fakeQueue) PruneWebhookDeliveries(context.Context) (int64, error) { return 0, nil }

func TestSenderDeliversSignsAndRetries(t *testing.T) {
	var got *http.Request
	var gotBody []byte
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(strings.Repeat("x", 1000)))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	q := &fakeQueue{}
	s := &Sender{Q: q, Client: srv.Client(), Now: func() time.Time { return now }}
	row := func(id int64, attempts int32) db.ClaimWebhookDeliveriesRow {
		return db.ClaimWebhookDeliveriesRow{DeliveryID: id, WebhookID: 3, Event: "camera.created",
			Payload: []byte(`{"type":"camera.created"}`), Attempts: attempts, Url: srv.URL, Secret: "whsec_test"}
	}

	q.due = []db.ClaimWebhookDeliveriesRow{row(1, 1)}
	if n := s.Process(context.Background()); n != 1 || len(q.delivered) != 1 {
		t.Fatalf("processed %d, delivered %v", n, q.delivered)
	}
	if got.Method != "POST" || got.Header.Get("Content-Type") != "application/json" ||
		got.Header.Get("NationCam-Event") != "camera.created" || got.Header.Get("NationCam-Delivery") != "1" {
		t.Errorf("headers: %v", got.Header)
	}
	// The signature verifies the way a subscriber would check it.
	sig := got.Header.Get("NationCam-Signature")
	ts, v1, ok := strings.Cut(strings.TrimPrefix(sig, "t="), ",v1=")
	mac := hmac.New(sha256.New, []byte("whsec_test"))
	mac.Write([]byte(ts + "." + string(gotBody)))
	if !ok || ts != "1796385600" || v1 != hex.EncodeToString(mac.Sum(nil)) {
		t.Errorf("signature %q does not verify", sig)
	}

	// A failure is retried after the first backoff step.
	status = 500
	q.due = []db.ClaimWebhookDeliveriesRow{row(2, 1), row(3, 3)}
	s.Process(context.Background())
	if len(q.retries) != 2 || !q.retries[0].NextAttemptAt.Equal(now.Add(Backoff[0])) || !q.retries[1].NextAttemptAt.Equal(now.Add(Backoff[2])) ||
		*q.retries[0].LastStatus != 500 || q.retries[0].LastError == "" {
		t.Errorf("retries: %+v", q.retries)
	}
	// After the last backoff step it is given up on.
	q.due = []db.ClaimWebhookDeliveriesRow{row(4, int32(len(Backoff)+1))}
	s.Process(context.Background())
	if len(q.failed) != 1 || q.failed[0].DeliveryID != 4 {
		t.Errorf("failed: %+v", q.failed)
	}
	// A subscriber that cannot be reached at all: retried, with no status.
	srv.Close()
	q.due = []db.ClaimWebhookDeliveriesRow{row(5, 1)}
	s.Process(context.Background())
	if len(q.retries) != 3 || q.retries[2].LastStatus != nil || len(q.retries[2].LastError) > maxErrorLen {
		t.Errorf("unreachable: %+v", q.retries)
	}
}

func TestValidateURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://hooks.example.com/nationcam":  true,
		"https://hooks.example.com:8443/x?y=1": true,
		"https://203.0.113.9/hook":             true,
		"http://hooks.example.com/x":           false,
		"https://user:pw@hooks.example.com/x":  false,
		"https://localhost/x":                  false,
		"https://127.0.0.1/x":                  false,
		"https://10.1.2.3/x":                   false,
		"https://192.168.1.10/x":               false,
		"https://169.254.169.254/latest/meta":  false,
		"https://[::1]/x":                      false,
		"https://[fd00::1]/x":                  false,
		"https://100.64.0.1/x":                 false,
		"https://db.internal/x":                false,
		"https://printer.local/x":              false,
		"ftp://hooks.example.com/x":            false,
		"https:///nohost":                      false,
		"not a url":                            false,
	} {
		if err := ValidateURL(raw); (err == nil) != ok {
			t.Errorf("%s: err = %v, want ok = %v", raw, err, ok)
		}
	}
}

// The safe client refuses a private address even when the name looked fine:
// here a local test server, which is on loopback.
func TestSafeClientRefusesPrivateAddresses(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer srv.Close()
	_, err := SafeClient().Get(srv.URL)
	if err == nil || hit || !strings.Contains(err.Error(), "not a public address") {
		t.Errorf("err = %v, hit = %v", err, hit)
	}
	for ip, want := range map[string]bool{"8.8.8.8": true, "2606:4700::1111": true, "172.16.0.1": false, "198.18.0.1": false, "0.0.0.0": false} {
		if publicIP(net.ParseIP(ip)) != want {
			t.Errorf("publicIP(%s) != %v", ip, want)
		}
	}
}
