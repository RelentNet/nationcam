package billing

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Nothing here talks to Stripe. The client is pointed at an httptest server
// and held to the request shapes Stripe documents; the events are the files
// in testdata/, signed in the test. Every key and secret is an obvious fake.

const (
	testKey    = "sk_test_NOT_A_REAL_KEY"
	testSecret = "whsec_test_NOT_A_REAL_SECRET"
)

var testPrices = map[string]string{"essential": "price_test_essential", "pro": "price_test_pro", "premium": "price_test_premium"}

// recorded is one request the fake Stripe received.
type recorded struct {
	Method, Path, Auth, ContentType, Idem string
	Query, Form                           url.Values
}

type stripeStub struct {
	mu      sync.Mutex
	got     []recorded
	respond func(r recorded) (status int, body string)
	srv     *httptest.Server
}

func newStripeStub(t *testing.T, respond func(r recorded) (int, string)) (*Stripe, *stripeStub) {
	t.Helper()
	st := &stripeStub{respond: respond}
	st.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(body))
		rec := recorded{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization"),
			ContentType: r.Header.Get("Content-Type"), Idem: r.Header.Get("Idempotency-Key"), Query: r.URL.Query(), Form: form}
		st.mu.Lock()
		st.got = append(st.got, rec)
		st.mu.Unlock()
		status, out := st.respond(rec)
		w.Header().Set("Request-Id", "req_test_123")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, out)
	}))
	t.Cleanup(st.srv.Close)
	s, err := NewStripe(StripeConfig{SecretKey: testKey, WebhookSecret: testSecret, Prices: testPrices})
	if err != nil {
		t.Fatal(err)
	}
	s.base = st.srv.URL // only a test can do this: the field is not exported and nothing sets it from configuration
	s.now = func() time.Time { return time.Date(2027, 3, 1, 12, 0, 30, 0, time.UTC) }
	return s, st
}

func (st *stripeStub) last(t *testing.T) recorded {
	t.Helper()
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.got) == 0 {
		t.Fatal("no request reached Stripe")
	}
	return st.got[len(st.got)-1]
}

func TestStripeTalksOnlyToStripe(t *testing.T) {
	s, err := NewStripe(StripeConfig{SecretKey: testKey, WebhookSecret: testSecret, Prices: testPrices})
	if err != nil {
		t.Fatal(err)
	}
	if s.base != "https://api.stripe.com" {
		t.Errorf("base = %q", s.base)
	}
	if s.hc == http.DefaultClient || s.hc.Timeout != stripeTimeout || s.hc.Timeout > 15*time.Second {
		t.Errorf("the client must be its own, with a short timeout: %+v", s.hc)
	}
	// Any one of the three missing: no provider.
	for _, c := range []StripeConfig{
		{WebhookSecret: testSecret, Prices: testPrices},
		{SecretKey: testKey, Prices: testPrices},
		{SecretKey: testKey, WebhookSecret: testSecret},
	} {
		if p, err := NewStripe(c); err == nil || p != nil {
			t.Errorf("NewStripe(%+v) = %v, %v; want an error", c.Prices, p, err)
		}
	}
	if _, err := NewStripe(StripeConfig{SecretKey: testKey, WebhookSecret: testSecret,
		Prices: map[string]string{"pro": "price_x", "premium": "price_x"}}); err == nil {
		t.Error("two plans on one price must be refused")
	}
}

func TestParseStripePrices(t *testing.T) {
	got, err := ParseStripePrices(" essential=price_a , pro=price_b,premium=price_c,")
	if err != nil || len(got) != 3 || got["pro"] != "price_b" {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := ParseStripePrices(""); err != nil || len(got) != 0 {
		t.Errorf("empty: %v, %v", got, err)
	}
	for _, bad := range []string{"pro", "pro=", "=price_a", "pro=price_a,pro=price_b"} {
		if _, err := ParseStripePrices(bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}

func TestStripeCustomer(t *testing.T) {
	s, st := newStripeStub(t, func(recorded) (int, string) { return 200, `{"id":"cus_test_new","object":"customer"}` })
	ref, err := s.Customer(context.Background(), 7, "Example Builders & Sons")
	if err != nil || ref != "cus_test_new" {
		t.Fatalf("Customer = %q, %v", ref, err)
	}
	r := st.last(t)
	if r.Method != "POST" || r.Path != "/v1/customers" {
		t.Errorf("request = %s %s", r.Method, r.Path)
	}
	if r.Auth != "Bearer "+testKey {
		t.Errorf("Authorization = %q", r.Auth)
	}
	if r.ContentType != "application/x-www-form-urlencoded" {
		t.Errorf("Content-Type = %q", r.ContentType)
	}
	if r.Form.Get("name") != "Example Builders & Sons" || r.Form.Get("metadata[account_id]") != "7" || len(r.Form) != 2 {
		t.Errorf("form = %v", r.Form)
	}
	if r.Idem == "" {
		t.Error("a write must carry an Idempotency-Key")
	}
	// The same request again is the same key, so Stripe makes one customer;
	// another account is another key.
	first := r.Idem
	_, _ = s.Customer(context.Background(), 7, "Example Builders & Sons")
	if again := st.last(t).Idem; again != first {
		t.Errorf("the same customer asked for twice: keys %q and %q", first, again)
	}
	_, _ = s.Customer(context.Background(), 8, "Example Builders & Sons")
	if other := st.last(t).Idem; other == first {
		t.Error("another account must have another key")
	}
}

func TestStripeCheckout(t *testing.T) {
	s, st := newStripeStub(t, func(recorded) (int, string) {
		return 200, `{"id":"cs_test_1","object":"checkout.session","url":"https://checkout.stripe.com/c/pay/cs_test_1"}`
	})
	req := CheckoutRequest{AccountID: 7, CustomerRef: "cus_test_7", Plan: "pro", Cameras: 3,
		SuccessURL: "https://nationcam.com/dashboard/billing/7?checkout=done", CancelURL: "https://nationcam.com/dashboard/billing/7?checkout=cancelled"}
	got, err := s.Checkout(context.Background(), req)
	if err != nil || got != "https://checkout.stripe.com/c/pay/cs_test_1" {
		t.Fatalf("Checkout = %q, %v", got, err)
	}
	r := st.last(t)
	if r.Method != "POST" || r.Path != "/v1/checkout/sessions" || r.Auth != "Bearer "+testKey {
		t.Errorf("request = %s %s %q", r.Method, r.Path, r.Auth)
	}
	want := map[string]string{
		"mode": "subscription", "customer": "cus_test_7", "client_reference_id": "7",
		"metadata[account_id]": "7", "subscription_data[metadata][account_id]": "7",
		"line_items[0][price]": "price_test_pro", "line_items[0][quantity]": "3",
		"success_url": req.SuccessURL, "cancel_url": req.CancelURL,
		// The page closes by itself: half an hour (the least Stripe takes)
		// from the end of the minute it was made in.
		"expires_at": strconv.FormatInt(s.now().UTC().Truncate(time.Minute).Add(CheckoutLifetime+time.Minute).Unix(), 10),
	}
	for k, v := range want {
		if r.Form.Get(k) != v {
			t.Errorf("form[%s] = %q, want %q", k, r.Form.Get(k), v)
		}
	}
	if len(r.Form) != len(want) {
		t.Errorf("form has fields that were not expected: %v", r.Form)
	}
	if r.Idem == "" {
		t.Error("a write must carry an Idempotency-Key")
	}
	// A double click (the same request in the same minute) is one page; a
	// different request is not.
	first := r.Idem
	_, _ = s.Checkout(context.Background(), req)
	if st.last(t).Idem != first {
		t.Error("the same checkout within a minute must reuse its key")
	}
	req.Cameras = 4
	_, _ = s.Checkout(context.Background(), req)
	if st.last(t).Idem == first {
		t.Error("a different checkout must not reuse the key")
	}

	// Tax, when switched on.
	s.tax = true
	_, _ = s.Checkout(context.Background(), req)
	if f := st.last(t).Form; f.Get("automatic_tax[enabled]") != "true" || f.Get("customer_update[address]") != "auto" {
		t.Errorf("tax fields missing: %v", f)
	}

	// Refused before anything is sent.
	n := len(st.got)
	for _, bad := range []CheckoutRequest{
		{AccountID: 7, CustomerRef: "cus_test_7", Plan: "gold", Cameras: 1, SuccessURL: "https://a", CancelURL: "https://b"},
		{AccountID: 7, Plan: "pro", Cameras: 1, SuccessURL: "https://a", CancelURL: "https://b"},
		{AccountID: 7, CustomerRef: "cus_test_7", Plan: "pro", Cameras: 0, SuccessURL: "https://a", CancelURL: "https://b"},
		{AccountID: 7, CustomerRef: "cus_test_7", Plan: "pro", Cameras: 1},
	} {
		if _, err := s.Checkout(context.Background(), bad); err == nil {
			t.Errorf("%+v must be refused", bad)
		}
	}
	if len(st.got) != n {
		t.Error("a refused checkout reached Stripe")
	}
}

func TestStripePortal(t *testing.T) {
	s, st := newStripeStub(t, func(recorded) (int, string) {
		return 200, `{"id":"bps_test_1","object":"billing_portal.session","url":"https://billing.stripe.com/p/session/test_1"}`
	})
	got, err := s.Portal(context.Background(), "cus_test_7", "https://nationcam.com/dashboard/billing/7")
	if err != nil || got != "https://billing.stripe.com/p/session/test_1" {
		t.Fatalf("Portal = %q, %v", got, err)
	}
	r := st.last(t)
	if r.Method != "POST" || r.Path != "/v1/billing_portal/sessions" || r.Idem == "" ||
		r.Form.Get("customer") != "cus_test_7" || r.Form.Get("return_url") != "https://nationcam.com/dashboard/billing/7" || len(r.Form) != 2 {
		t.Errorf("request = %+v", r)
	}
	if _, err := s.Portal(context.Background(), "", "https://nationcam.com"); err == nil {
		t.Error("a portal with no customer must be refused")
	}
}

const subscriptionList = `{"object":"list","data":[
 {"id":"sub_test_new","customer":"cus_test_7","status":"incomplete_expired","cancel_at_period_end":false,"cancel_at":null,
  "items":{"data":[{"quantity":1,"current_period_end":1806580800,"price":{"id":"price_test_essential","unit_amount":7900}}]}},
 {"id":"sub_test_live","customer":"cus_test_7","status":"active","cancel_at_period_end":true,"cancel_at":null,
  "items":{"data":[{"quantity":4,"current_period_end":1806580800,"price":{"id":"price_test_pro","unit_amount":22900}}]}},
 {"id":"sub_test_other","customer":"cus_test_SOMEONE_ELSE","status":"active",
  "items":{"data":[{"quantity":9,"price":{"id":"price_test_premium","unit_amount":34900}}]}}
]}`

func TestStripeSubscriptions(t *testing.T) {
	body := subscriptionList
	s, st := newStripeStub(t, func(recorded) (int, string) { return 200, body })
	subs, err := s.Subscriptions(context.Background(), "cus_test_7")
	if err != nil {
		t.Fatal(err)
	}
	r := st.last(t)
	if r.Method != "GET" || r.Path != "/v1/subscriptions" || r.Idem != "" || r.Auth != "Bearer "+testKey ||
		r.Query.Get("customer") != "cus_test_7" || r.Query.Get("status") != "all" || r.Query.Get("limit") == "" {
		t.Errorf("request = %+v", r)
	}
	// Every one of the customer's, newest first; another customer's never.
	if len(subs) != 2 || subs[0].Ref != "sub_test_new" || subs[0].Status != SubIncompleteExpired || subs[1].Ref != "sub_test_live" {
		t.Fatalf("Subscriptions = %+v", subs)
	}
	want := Subscription{Ref: "sub_test_live", CustomerRef: "cus_test_7", Status: SubActive, Plan: "pro", PriceRef: "price_test_pro",
		Quantity: 4, MonthlyCents: 22900, PeriodEnd: time.Unix(1806580800, 0).UTC(), CancelAtPeriodEnd: true}
	if *subs[1] != want {
		t.Errorf("Subscription = %+v\nwant %+v", subs[1], want)
	}
	// The live one is followed, not the newest: the newest never completed.
	if st := Follow("", subs); st.Sub == nil || *st.Sub != want {
		t.Errorf("followed = %+v", st.Sub)
	}

	// The paid period on the subscription itself (older API versions), a
	// customer sent as an object, a date to cancel on, and a price that is
	// not in the map.
	body = `{"data":[{"id":"sub_test_old","customer":{"id":"cus_test_7","object":"customer"},"status":"past_due",
	  "cancel_at":1806580800,"current_period_end":1805000000,
	  "items":{"data":[{"quantity":2,"price":{"id":"price_test_UNKNOWN","unit_amount":5000}}]}}]}`
	subs, err = s.Subscriptions(context.Background(), "cus_test_7")
	if err != nil || len(subs) != 1 {
		t.Fatalf("Subscriptions = %v, %v", subs, err)
	}
	sub := subs[0]
	if sub.Plan != "" || sub.PriceRef != "price_test_UNKNOWN" || sub.Quantity != 2 || !sub.CancelAtPeriodEnd ||
		!sub.PeriodEnd.Equal(time.Unix(1805000000, 0)) || sub.Status != SubPastDue || sub.CustomerRef != "cus_test_7" {
		t.Errorf("Subscription = %+v", sub)
	}
	if sub.Serves() {
		t.Error("a subscription on a price that is not in the map serves")
	}

	// Only cancelled ones: the newest first. None: none. Another customer's: never.
	body = `{"data":[{"id":"sub_test_b","customer":"cus_test_7","status":"canceled"},{"id":"sub_test_a","customer":"cus_test_7","status":"canceled"}]}`
	if subs, _ = s.Subscriptions(context.Background(), "cus_test_7"); len(subs) != 2 || subs[0].Ref != "sub_test_b" || subs[0].Live() {
		t.Errorf("only cancelled: %+v", subs)
	}
	body = `{"data":[]}`
	if subs, err = s.Subscriptions(context.Background(), "cus_test_7"); len(subs) != 0 || err != nil {
		t.Errorf("none: %+v, %v", subs, err)
	}
	body = `{"data":[{"id":"sub_test_x","customer":"cus_test_SOMEONE_ELSE","status":"active"}]}`
	if subs, err = s.Subscriptions(context.Background(), "cus_test_7"); len(subs) != 0 || err != nil {
		t.Errorf("another customer's subscription was returned: %+v, %v", subs, err)
	}
}

func TestStripeSubscriptionByRefAndOpenCheckout(t *testing.T) {
	status, body := 200, `{"id":"sub_test_live","customer":"cus_test_7","status":"canceled",
	  "items":{"data":[{"quantity":4,"current_period_end":1806580800,"price":{"id":"price_test_pro","unit_amount":22900}}]}}`
	s, st := newStripeStub(t, func(recorded) (int, string) { return status, body })
	sub, err := s.SubscriptionByRef(context.Background(), "sub_test_live")
	r := st.last(t)
	if err != nil || sub == nil || sub.Ref != "sub_test_live" || sub.Status != SubCanceled || sub.CustomerRef != "cus_test_7" || sub.Plan != "pro" || sub.Quantity != 4 {
		t.Fatalf("SubscriptionByRef = %+v, %v", sub, err)
	}
	if r.Method != "GET" || r.Path != "/v1/subscriptions/sub_test_live" || r.Idem != "" || len(r.Query) != 0 {
		t.Errorf("request = %+v", r)
	}
	// One Stripe does not have is no subscription, not an error; an answer
	// about another subscription is not believed.
	status, body = 404, `{"error":{"type":"invalid_request_error","code":"resource_missing"}}`
	if sub, err = s.SubscriptionByRef(context.Background(), "sub_test_gone"); sub != nil || err != nil {
		t.Errorf("a missing subscription: %+v, %v", sub, err)
	}
	status, body = 200, `{"id":"sub_test_OTHER","customer":"cus_test_7","status":"active"}`
	if sub, err = s.SubscriptionByRef(context.Background(), "sub_test_live"); sub != nil || err != nil {
		t.Errorf("another subscription was returned: %+v, %v", sub, err)
	}
	status, body = 500, `{}`
	if _, err = s.SubscriptionByRef(context.Background(), "sub_test_live"); err == nil {
		t.Error("a failing read must be an error, never \"no subscription\"")
	}
	n := len(st.got)
	if _, err = s.SubscriptionByRef(context.Background(), ""); err == nil || len(st.got) != n {
		t.Error("no id must be refused before anything is sent")
	}

	// Open payment pages.
	status, body = 200, `{"object":"list","data":[{"id":"cs_test_1","status":"open"}]}`
	open, err := s.OpenCheckout(context.Background(), "cus_test_7")
	r = st.last(t)
	if err != nil || !open || r.Method != "GET" || r.Path != "/v1/checkout/sessions" ||
		r.Query.Get("customer") != "cus_test_7" || r.Query.Get("status") != "open" || r.Idem != "" {
		t.Errorf("OpenCheckout = %v, %v; request %+v", open, err, r)
	}
	body = `{"object":"list","data":[]}`
	if open, err = s.OpenCheckout(context.Background(), "cus_test_7"); open || err != nil {
		t.Errorf("no open page: %v, %v", open, err)
	}
	status = 500
	if _, err = s.OpenCheckout(context.Background(), "cus_test_7"); err == nil {
		t.Error("a failing read must be an error, never \"none open\"")
	}
}

func priceJSON(cents int, mut string) string {
	p := map[string]any{"id": "x", "object": "price", "active": true, "currency": "usd", "unit_amount": cents, "type": "recurring",
		"billing_scheme": "per_unit", "recurring": map[string]any{"interval": "month", "interval_count": 1, "usage_type": "licensed"}}
	switch mut {
	case "inactive":
		p["active"] = false
	case "yearly":
		p["recurring"].(map[string]any)["interval"] = "year"
	case "quarterly":
		p["recurring"].(map[string]any)["interval_count"] = 3
	case "one_time":
		p["type"], p["recurring"] = "one_time", nil
	case "eur":
		p["currency"] = "eur"
	case "metered":
		p["recurring"].(map[string]any)["usage_type"] = "metered"
	case "tiered":
		p["billing_scheme"], p["unit_amount"] = "tiered", nil
	}
	b, _ := json.Marshal(p)
	return string(b)
}

func TestStripeVerifyPrices(t *testing.T) {
	cents := map[string]int{"price_test_essential": 7900, "price_test_pro": 22900, "price_test_premium": 34900}
	mut := map[string]string{}
	status := map[string]int{}
	s, st := newStripeStub(t, func(r recorded) (int, string) {
		id := strings.TrimPrefix(r.Path, "/v1/prices/")
		if code := status[id]; code != 0 {
			return code, `{"error":{"type":"invalid_request_error","code":"resource_missing","message":"No such price"}}`
		}
		return 200, priceJSON(cents[id], mut[id])
	})
	if err := s.VerifyPrices(context.Background()); err != nil {
		t.Fatalf("matching prices: %v", err)
	}
	if len(st.got) != 3 || st.got[0].Method != "GET" || st.got[0].Path != "/v1/prices/price_test_essential" || st.got[0].Idem != "" {
		t.Errorf("requests = %+v", st.got)
	}

	// Every way a price can be wrong is a mismatch, naming the plan.
	cents["price_test_pro"] = 19900
	err := s.VerifyPrices(context.Background())
	if !errors.Is(err, ErrPriceMismatch) || !strings.Contains(err.Error(), "pro") || !strings.Contains(err.Error(), "19900") {
		t.Errorf("another amount: %v", err)
	}
	cents["price_test_pro"] = 22900
	for _, m := range []string{"inactive", "yearly", "quarterly", "one_time", "eur", "metered", "tiered"} {
		mut["price_test_premium"] = m
		if err := s.VerifyPrices(context.Background()); !errors.Is(err, ErrPriceMismatch) || !strings.Contains(err.Error(), "premium") {
			t.Errorf("%s: %v", m, err)
		}
	}
	delete(mut, "price_test_premium")
	status["price_test_essential"] = 404
	if err := s.VerifyPrices(context.Background()); !errors.Is(err, ErrPriceMismatch) {
		t.Errorf("a price that does not exist: %v", err)
	}
	// Stripe being down is not a mismatch: it is asked again later.
	status["price_test_essential"] = 503
	if err := s.VerifyPrices(context.Background()); err == nil || errors.Is(err, ErrPriceMismatch) {
		t.Errorf("stripe down: %v", err)
	}
	delete(status, "price_test_essential")

	// A plan with no price in STRIPE_PRICES.
	short, _ := NewStripe(StripeConfig{SecretKey: testKey, WebhookSecret: testSecret,
		Prices: map[string]string{"essential": "price_test_essential", "pro": "price_test_pro"}})
	short.base = st.srv.URL
	if err := short.VerifyPrices(context.Background()); !errors.Is(err, ErrPriceMismatch) || !strings.Contains(err.Error(), "premium") {
		t.Errorf("a missing plan: %v", err)
	}
}

func TestStripeErrorsCarryNoSecretAndNoMessage(t *testing.T) {
	s, _ := newStripeStub(t, func(recorded) (int, string) {
		return 401, `{"error":{"type":"invalid_request_error","code":"api_key_invalid","param":"key","message":"Invalid API Key provided: ` + testKey + `"}}`
	})
	_, err := s.Customer(context.Background(), 1, "x")
	var se *StripeError
	if !errors.As(err, &se) {
		t.Fatalf("err = %T %v", err, err)
	}
	if se.Status != 401 || se.Type != "invalid_request_error" || se.Code != "api_key_invalid" || se.Param != "key" || se.RequestID != "req_test_123" {
		t.Errorf("StripeError = %+v", se)
	}
	if msg := err.Error(); strings.Contains(msg, testKey) || strings.Contains(msg, "Invalid API Key") {
		t.Errorf("the error quotes Stripe's message: %q", msg)
	}

	// An answer that is not JSON, and a 200 that is not what was asked for.
	s, _ = newStripeStub(t, func(recorded) (int, string) { return 502, "<html>bad gateway</html>" })
	if _, err := s.Portal(context.Background(), "cus_test_1", "https://nationcam.com"); !errors.As(err, &se) || se.Status != 502 {
		t.Errorf("html 502: %v", err)
	}
	s, _ = newStripeStub(t, func(recorded) (int, string) { return 200, `{"object":"checkout.session"}` })
	if _, err := s.Checkout(context.Background(), CheckoutRequest{AccountID: 1, CustomerRef: "cus_test_1", Plan: "pro", Cameras: 1,
		SuccessURL: "https://a", CancelURL: "https://b"}); err == nil {
		t.Error("a checkout with no address must be an error")
	}
}

func TestStripeTimesOutAndFollowsNoRedirect(t *testing.T) {
	// A server that never answers in time.
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer slow.Close()
	defer close(release)
	s, _ := NewStripe(StripeConfig{SecretKey: testKey, WebhookSecret: testSecret, Prices: testPrices})
	s.base = slow.URL
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := s.Subscriptions(ctx, "cus_test_1")
	if err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("a call that hangs must fail fast: %v after %v", err, time.Since(start))
	}
	if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "cus_test_1") {
		t.Errorf("the error names what was sent: %q", err)
	}
	// And by its own clock, with no deadline from the caller.
	s.hc.Timeout = 100 * time.Millisecond
	if _, err := s.Subscriptions(context.Background(), "cus_test_1"); err == nil {
		t.Error("the client's own timeout did not fire")
	}

	// A redirect is never followed: the key goes to one host only.
	var elsewhere int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere++ }))
	defer other.Close()
	redirecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}))
	defer redirecting.Close()
	s2, _ := NewStripe(StripeConfig{SecretKey: testKey, WebhookSecret: testSecret, Prices: testPrices})
	s2.base = redirecting.URL
	if _, err := s2.Subscriptions(context.Background(), "cus_test_1"); err == nil {
		t.Error("a redirect must be an error")
	}
	if elsewhere != 0 {
		t.Error("the client followed a redirect to another host")
	}
}

// ── Events ───────────────────────────────────────────────────────────

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

var eventTypes = []string{
	"checkout.session.completed", "customer.subscription.created", "customer.subscription.updated",
	"customer.subscription.deleted", "invoice.paid", "invoice.payment_failed",
}

func TestStripeEventsAreReadFromTheRecordedShapes(t *testing.T) {
	s, _ := NewStripe(StripeConfig{SecretKey: testKey, WebhookSecret: testSecret, Prices: testPrices})
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	seen := map[string]bool{}
	for _, name := range eventTypes {
		payload := fixture(t, name)
		ev, err := s.ParseEvent(payload, SignStripePayload(payload, testSecret, now), now)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if ev.Type != name || !strings.HasPrefix(ev.ID, "evt_test_") || seen[ev.ID] {
			t.Errorf("%s: event = %+v", name, ev)
		}
		seen[ev.ID] = true
		if ev.CustomerRef != "cus_test_1" || ev.AccountID != 1 {
			t.Errorf("%s: customer %q, account %d; want cus_test_1 and 1", name, ev.CustomerRef, ev.AccountID)
		}
	}
}

func TestStripeSignature(t *testing.T) {
	now := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	payload := fixture(t, "invoice.paid")
	good := SignStripePayload(payload, testSecret, now)
	parse := func(body []byte, header string, at time.Time) error {
		_, err := ParseStripeEvent(body, header, testSecret, at)
		return err
	}
	if err := parse(payload, good, now); err != nil {
		t.Fatalf("a good signature: %v", err)
	}
	// Within the tolerance, either way.
	for _, d := range []time.Duration{4 * time.Minute, -4 * time.Minute} {
		if err := parse(payload, good, now.Add(d)); err != nil {
			t.Errorf("%v off: %v", d, err)
		}
	}

	tampered := append([]byte{}, payload...)
	tampered = []byte(strings.Replace(string(tampered), `"cus_test_1"`, `"cus_test_2"`, 1))
	stamp := strings.SplitN(good, ",", 2)[0]
	cases := map[string]struct {
		body   []byte
		header string
		at     time.Time
	}{
		"tampered body":     {tampered, good, now},
		"one byte appended": {append(append([]byte{}, payload...), ' '), good, now},
		"stale timestamp":   {payload, good, now.Add(6 * time.Minute)},
		"from the future":   {payload, good, now.Add(-6 * time.Minute)},
		"wrong secret":      {payload, SignStripePayload(payload, "whsec_test_ANOTHER_SECRET", now), now},
		"no header":         {payload, "", now},
		"no v1":             {payload, stamp, now},
		"no timestamp":      {payload, strings.SplitN(good, ",", 2)[1], now},
		"v0 only":           {payload, strings.Replace(good, "v1=", "v0=", 1), now},
		"not hex":           {payload, stamp + ",v1=zzzz", now},
		"empty v1":          {payload, stamp + ",v1=", now},
		"timestamp swapped": {payload, strings.Replace(good, stamp, "t=1", 1), now},
		"garbage":           {payload, "hello", now},
	}
	for name, c := range cases {
		if err := parse(c.body, c.header, c.at); !errors.Is(err, ErrBadSignature) {
			t.Errorf("%s: err = %v, want ErrBadSignature", name, err)
		}
	}

	// Two v1 signatures (a secret being rolled): either may be the right one.
	wrong := strings.SplitN(SignStripePayload(payload, "whsec_test_OLD_SECRET", now), ",", 2)[1]
	right := strings.SplitN(good, ",", 2)[1]
	for _, header := range []string{stamp + "," + wrong + "," + right, stamp + "," + right + "," + wrong, stamp + ", " + wrong + ", " + right} {
		if err := parse(payload, header, now); err != nil {
			t.Errorf("two signatures %q: %v", header, err)
		}
	}
	if err := parse(payload, stamp+","+wrong+","+wrong, now); !errors.Is(err, ErrBadSignature) {
		t.Errorf("two wrong signatures: %v", err)
	}

	// No secret configured: nothing verifies.
	if _, err := ParseStripeEvent(payload, SignStripePayload(payload, "", now), "", now); !errors.Is(err, ErrBadSignature) {
		t.Errorf("empty secret: %v", err)
	}

	// Signed, but not an event.
	for _, body := range []string{`not json`, `{}`, `{"id":"evt_test_x"}`, `[]`} {
		b := []byte(body)
		if err := parse(b, SignStripePayload(b, testSecret, now), now); !errors.Is(err, ErrBadEvent) {
			t.Errorf("%s: err = %v, want ErrBadEvent", body, err)
		}
	}
	// An event that names no customer is still an event.
	b := []byte(`{"id":"evt_test_ping","type":"some.other.event","data":{"object":{"object":"thing","metadata":null}}}`)
	if ev, err := ParseStripeEvent(b, SignStripePayload(b, testSecret, now), testSecret, now); err != nil || ev.CustomerRef != "" || ev.AccountID != 0 {
		t.Errorf("no customer: %+v, %v", ev, err)
	}
	// A customer event is about the customer it is.
	b = []byte(`{"id":"evt_test_cus","type":"customer.updated","data":{"object":{"object":"customer","id":"cus_test_9","metadata":{"account_id":"9"}}}}`)
	if ev, _ := ParseStripeEvent(b, SignStripePayload(b, testSecret, now), testSecret, now); ev.CustomerRef != "cus_test_9" || ev.AccountID != 9 {
		t.Errorf("customer event: %+v", ev)
	}
}
