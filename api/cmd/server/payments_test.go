package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/config"
)

// Obvious fakes: nothing here is a key.
const (
	fakeKey    = "sk_test_NOT_A_REAL_KEY"
	fakeSecret = "whsec_test_NOT_A_REAL_SECRET"
	fakePrices = "essential=price_test_e,pro=price_test_p,premium=price_test_x"
)

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// With any of the three settings unset there is no provider: one info line
// naming what is missing, and never a value.
func TestNewPaymentsUnsetIsOffWithOneInfoLine(t *testing.T) {
	cases := map[string]config.Config{
		"nothing set":       {},
		"no key":            {StripeWebhookSecret: fakeSecret, StripePrices: fakePrices},
		"no webhook secret": {StripeSecretKey: fakeKey, StripePrices: fakePrices},
		"no prices":         {StripeSecretKey: fakeKey, StripeWebhookSecret: fakeSecret},
	}
	for name, cfg := range cases {
		logs := captureLogs(t)
		p := newPayments(&cfg)
		if p != nil || p.Configured() || p.Ready() {
			t.Errorf("%s: payments = %+v", name, p)
		}
		out := logs.String()
		if strings.Count(out, "\n") != 1 || !strings.Contains(out, "level=INFO") || !strings.Contains(out, "card payment is not set up") {
			t.Errorf("%s: log = %q", name, out)
		}
		for _, secret := range []string{fakeKey, fakeSecret, "price_test_"} {
			if strings.Contains(out, secret) {
				t.Errorf("%s: the log has a setting's value: %q", name, out)
			}
		}
	}
	// What is named is what is missing.
	logs := captureLogs(t)
	newPayments(&config.Config{StripeSecretKey: fakeKey})
	if out := logs.String(); strings.Contains(out, "STRIPE_SECRET_KEY") || !strings.Contains(out, "STRIPE_WEBHOOK_SECRET, STRIPE_PRICES") {
		t.Errorf("log = %q", out)
	}
}

func TestNewPaymentsConfigured(t *testing.T) {
	logs := captureLogs(t)
	p := newPayments(&config.Config{StripeSecretKey: fakeKey, StripeWebhookSecret: fakeSecret, StripePrices: fakePrices})
	// Configured, and not selling until the prices have been checked.
	if !p.Configured() || p.Ready() {
		t.Fatalf("configured %v ready %v", p.Configured(), p.Ready())
	}
	if out := logs.String(); strings.Contains(out, fakeKey) || strings.Contains(out, fakeSecret) {
		t.Errorf("the log has a secret: %q", out)
	}
	// Settings that cannot be read: off, one ERROR, still no value.
	logs = captureLogs(t)
	p = newPayments(&config.Config{StripeSecretKey: fakeKey, StripeWebhookSecret: fakeSecret, StripePrices: "pro"})
	if out := logs.String(); p != nil || !strings.Contains(out, "level=ERROR") || strings.Contains(out, fakeKey) || strings.Contains(out, fakeSecret) {
		t.Errorf("bad prices: %+v %q", p, out)
	}
}

func TestBillingReturnOrigin(t *testing.T) {
	captureLogs(t)
	const def = "https://nationcam.com"
	for in, want := range map[string]string{
		"":                                def,
		"https://nationcam.com":           def,
		"https://nationcam.com/":          def,
		"https://staging.nationcam.com":   "https://staging.nationcam.com",
		"http://localhost:3000":           "http://localhost:3000",
		"http://127.0.0.1:3000":           "http://127.0.0.1:3000",
		"http://nationcam.com":            def, // not https
		"https://nationcam.com/dashboard": def, // a path
		"https://nationcam.com?x=1":       def,
		"https://user:pw@nationcam.com":   def,
		"javascript:alert(1)":             def,
		"//evil.example.test":             def,
		"nationcam.com":                   def,
	} {
		if got := billingReturnOrigin(in); got != want {
			t.Errorf("billingReturnOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}

// The boot check: matching prices turn self-serve on; a mismatch leaves it
// off for good; a provider that cannot be asked is asked again.
func TestStartPayments(t *testing.T) {
	rec := func(f *billing.Fake) billing.Reconciler {
		return billing.Reconciler{Provider: f, Store: noStripeAccounts{}}
	}

	logs := captureLogs(t)
	f := billing.NewFake(fakeSecret)
	p := &billing.Payments{Provider: f}
	startPayments(context.Background(), p, rec(f), time.Millisecond)
	if !p.Ready() || !strings.Contains(logs.String(), "card payment is on") {
		t.Errorf("matching prices: ready %v, log %q", p.Ready(), logs.String())
	}

	logs = captureLogs(t)
	f = billing.NewFake(fakeSecret)
	f.PriceErr = errors.Join(billing.ErrPriceMismatch, errors.New("pro: 19900 cents a month, the plan table says 22900"))
	p = &billing.Payments{Provider: f}
	done := make(chan struct{})
	go func() { startPayments(context.Background(), p, rec(f), time.Millisecond); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a price mismatch must not be retried")
	}
	if out := logs.String(); p.Ready() || !strings.Contains(out, "level=ERROR") || !strings.Contains(out, "OFF") {
		t.Errorf("mismatch: ready %v, log %q", p.Ready(), out)
	}

	// Down at boot, back a moment later.
	logs = captureLogs(t)
	f = billing.NewFake(fakeSecret)
	f.PriceErr = errors.New("stripe: HTTP 503")
	p = &billing.Payments{Provider: f}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done = make(chan struct{})
	go func() { startPayments(ctx, p, rec(f), 5*time.Millisecond); close(done) }()
	time.Sleep(30 * time.Millisecond)
	if p.Ready() {
		t.Fatal("ready while the provider is down")
	}
	f.SetPriceErr(nil)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("never came up")
	}
	if out := logs.String(); !p.Ready() || !strings.Contains(out, "level=WARN") {
		t.Errorf("retry: ready %v, log %q", p.Ready(), out)
	}
}

// noStripeAccounts is a store with no card accounts: the boot pass has
// nothing to read.
type noStripeAccounts struct{ billing.ReconcileStore }

func (noStripeAccounts) ListStripeAccounts(context.Context) ([]int32, error) { return nil, nil }
