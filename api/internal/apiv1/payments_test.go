package apiv1

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// Card payments (DAN-627): the operations, on the fake store and the fake
// provider. No Stripe account exists; the events are the recorded shapes in
// ../billing/testdata, signed here with a test secret.

const paySecret = "whsec_test_NOT_A_REAL_SECRET"

type payHarness struct {
	t       *testing.T
	h       http.Handler
	api     huma.API
	store   *fakeStore
	fake    *billing.Fake
	now     *time.Time
	notices *notices
}

// newPayHarness mounts v1 with a payment provider: "ready" (prices checked,
// self-serve on), "unverified" (a provider whose prices were not checked) or
// "none" (not set up: what ships).
func newPayHarness(t *testing.T, mode string) *payHarness {
	t.Helper()
	store := newFakeStore()
	seedCameras(store)
	seedLocations(store)
	store.fs = &fakeStreams{}
	store.personal = map[int32]bool{}
	now := testNow
	store.clock = func() time.Time { return now }
	p := &payHarness{t: t, store: store, now: &now, notices: &notices{}, fake: billing.NewFake(paySecret)}
	var payments *billing.Payments
	switch mode {
	case "ready":
		payments = billing.ReadyFake(p.fake)
	case "unverified":
		payments = &billing.Payments{Provider: p.fake}
	}
	p.h = routerFor(t, Deps{
		Store: store, Streams: store.fs, Notifier: p.notices, Payments: payments,
		ReturnOrigin:   "https://nationcam.example.test",
		SiteKey:        testSiteKey,
		Still:          func(context.Context, int32, int) ([]byte, error) { return []byte("still"), nil },
		Resize:         func(j []byte, _ int) ([]byte, error) { return j, nil },
		PlaybackURL:    testPlaybackURL,
		Limits:         Limits{MaxCameras: 10, CamerasPerDay: 5},
		Now:            func() time.Time { return now },
		CatalogChanged: func(context.Context) { store.changes++ },
	}, &p.api)
	return p
}

// unpaid makes account 1 what a customer's new company account is.
func (p *payHarness) unpaid() {
	p.store.setBilling(1, func(b *db.GetAccountBillingRow) { b.BillingStatus = plans.StatusUnpaid })
}

func (p *payHarness) billing(id int32) db.GetAccountBillingRow {
	p.t.Helper()
	r, err := p.store.GetAccountBilling(context.Background(), id)
	if err != nil {
		p.t.Fatal(err)
	}
	return r
}

func stripeFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "billing", "testdata", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// hook posts a payload to the webhook, signed as Stripe would now.
func (p *payHarness) hook(payload []byte) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.hookWith(payload, billing.SignStripePayload(payload, paySecret, *p.now))
}

func (p *payHarness) hookWith(payload []byte, signature string) *httptest.ResponseRecorder {
	p.t.Helper()
	headers := map[string]string{}
	if signature != "" {
		headers[billing.StripeSignatureHeader] = signature
	}
	return callRaw(p.t, p.h, http.MethodPost, "/v1/billing/stripe/webhook", headers, string(payload))
}

// hookEvent is a recorded payload with its event id replaced, so one shape can be
// sent as several events.
func hookEvent(t *testing.T, name, id string) []byte {
	t.Helper()
	b := stripeFixture(t, name)
	i := bytes.Index(b, []byte(`"evt_test_`))
	j := i + 1 + bytes.IndexByte(b[i+1:], '"')
	if i < 0 || j <= i {
		t.Fatalf("%s has no event id", name)
	}
	return append(append(append([]byte{}, b[:i+1]...), id...), b[j:]...)
}

func proSub(status string) *billing.Subscription {
	return &billing.Subscription{Ref: "sub_test_0001", Status: status, Plan: plans.Pro, PriceRef: "price_test_pro",
		Quantity: 2, MonthlyCents: 22900, PeriodEnd: testNow.AddDate(0, 1, 0)}
}

// ── Unconfigured: the shipped state ──────────────────────────────────

func TestPaymentsNotSetUp(t *testing.T) {
	p := newPayHarness(t, "none")
	p.unpaid()

	rec := call(t, p.h, http.MethodGet, "/v1/billing/config", as("alice"), nil)
	want(t, rec, 200, "config")
	cfg := decode[map[string]any](t, rec.Body.Bytes())
	if cfg["self_serve"] != false || cfg["provider"] != nil || cfg["currency"] != "usd" || cfg["grace_days"] != float64(14) || cfg["hold_days"] != float64(90) {
		t.Errorf("config = %v", cfg)
	}

	// The four operations that need the provider: 503, the plain message,
	// nothing changed.
	payload := stripeFixture(t, "invoice.paid")
	calls := map[string]*httptest.ResponseRecorder{
		"checkout":          call(t, p.h, http.MethodPost, "/v1/accounts/1/billing/checkout", as("alice"), map[string]any{"plan": "pro", "cameras": 2}),
		"portal":            call(t, p.h, http.MethodPost, "/v1/accounts/1/billing/portal", as("alice"), nil),
		"sync":              call(t, p.h, http.MethodPost, "/v1/accounts/1/billing/sync", as("alice"), nil),
		"webhook":           p.hook(payload),
		"webhook, unsigned": callRaw(t, p.h, http.MethodPost, "/v1/billing/stripe/webhook", nil, string(payload)),
	}
	for name, rec := range calls {
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: status = %d, want 503 (%s)", name, rec.Code, rec.Body.String())
			continue
		}
		if e := decodeError(t, rec); e.Code != "unavailable" || e.Message != "card payment is not set up; contact NationCam" {
			t.Errorf("%s: error = %+v", name, e)
		}
	}
	if b := p.billing(1); b.BillingStatus != plans.StatusUnpaid || b.StripeCustomerID.Valid || len(p.store.ledger) != 0 || p.store.eventLookups != 0 {
		t.Errorf("something changed: %+v, ledger %d, lookups %d", b, len(p.store.ledger), p.store.eventLookups)
	}

	// Nothing else is different: the account's billing reads as before, with
	// nothing to click.
	rec = call(t, p.h, http.MethodGet, "/v1/accounts/1/billing", as("alice"), nil)
	want(t, rec, 200, "get billing")
	if b := decode[AccountBilling](t, rec.Body.Bytes()); b.CanCheckout || b.CanManage || b.State != plans.StatusUnpaid {
		t.Errorf("billing = %+v", b)
	}
	// A company account a customer makes is not billed, as before the seam.
	rec = call(t, p.h, http.MethodPost, "/v1/accounts", as("dana"), map[string]any{"name": "Dana Builds"})
	want(t, rec, http.StatusCreated, "create company account")
	if a := decode[Account](t, rec.Body.Bytes()); a.Billing.State != plans.StatusExempt {
		t.Errorf("a new company account is %s, want exempt", a.Billing.State)
	}
	// Staff billing (sales-led) works as it did.
	rec = callRaw(t, p.h, http.MethodPatch, "/v1/staff/accounts/2/billing", staff(), `{"source":"invoice","status":"active"}`)
	want(t, rec, 200, "staff marks an account paid by invoice")
}

// A provider whose prices were not (or could not be) checked: no new
// payments, but existing customers are still heard and can still manage.
func TestPaymentsConfiguredButPricesNotVerified(t *testing.T) {
	p := newPayHarness(t, "unverified")
	p.unpaid()
	p.store.setBilling(1, func(b *db.GetAccountBillingRow) { b.StripeCustomerID = pgText("cus_test_1") })

	rec := call(t, p.h, http.MethodGet, "/v1/billing/config", as("alice"), nil)
	if cfg := decode[map[string]any](t, rec.Body.Bytes()); cfg["self_serve"] != false || cfg["provider"] != "stripe" {
		t.Errorf("config = %v", cfg)
	}
	rec = call(t, p.h, http.MethodPost, "/v1/accounts/1/billing/checkout", as("alice"), map[string]any{"plan": "pro", "cameras": 2})
	want(t, rec, http.StatusServiceUnavailable, "checkout")
	if len(p.fake.Checkouts) != 0 {
		t.Error("a checkout was started with self-serve off")
	}
	// A company account made now is not left unpaid with no way to pay.
	rec = call(t, p.h, http.MethodPost, "/v1/accounts", as("dana"), map[string]any{"name": "Dana Builds"})
	if a := decode[Account](t, rec.Body.Bytes()); a.Billing.State != plans.StatusExempt {
		t.Errorf("a new company account is %s, want exempt", a.Billing.State)
	}

	p.fake.Set("cus_test_1", proSub(billing.SubActive))
	want(t, p.hook(stripeFixture(t, "invoice.paid")), 200, "webhook")
	if b := p.billing(1); b.BillingStatus != plans.StatusActive {
		t.Errorf("an existing customer's payment was not heard: %s", b.BillingStatus)
	}
	want(t, call(t, p.h, http.MethodPost, "/v1/accounts/1/billing/portal", as("alice"), nil), 200, "portal")
	want(t, call(t, p.h, http.MethodPost, "/v1/accounts/1/billing/sync", as("alice"), nil), 200, "sync")
}

// ── Checkout, portal, sync ───────────────────────────────────────────

func TestStartAccountCheckout(t *testing.T) {
	p := newPayHarness(t, "ready")
	p.unpaid()

	rec := call(t, p.h, http.MethodGet, "/v1/billing/config", as("victor"), nil)
	if cfg := decode[map[string]any](t, rec.Body.Bytes()); cfg["self_serve"] != true || cfg["provider"] != "stripe" {
		t.Errorf("config = %v", cfg)
	}
	rec = call(t, p.h, http.MethodGet, "/v1/accounts/1/billing", as("alice"), nil)
	if b := decode[AccountBilling](t, rec.Body.Bytes()); !b.CanCheckout || b.CanManage {
		t.Errorf("an unpaid account's admin: can_checkout %v can_manage %v", b.CanCheckout, b.CanManage)
	}
	rec = call(t, p.h, http.MethodGet, "/v1/accounts/1/billing", as("victor"), nil)
	if b := decode[AccountBilling](t, rec.Body.Bytes()); b.CanCheckout || b.CanManage {
		t.Errorf("a viewer was offered payment: %+v", b)
	}

	// Who may: a signed-in admin of the account.
	body := map[string]any{"plan": "pro", "cameras": 3}
	path := "/v1/accounts/1/billing/checkout"
	want(t, call(t, p.h, http.MethodPost, path, nil, body), 401, "no credential")
	want(t, call(t, p.h, http.MethodPost, path, as("victor"), body), 403, "a viewer")
	want(t, call(t, p.h, http.MethodPost, path, as("bob"), body), 404, "not a member")
	tok := mustCreate(t, p.h, "write:members").Token
	want(t, call(t, p.h, http.MethodPost, path, bearer(tok), body), 403, "a token")
	for _, bad := range []map[string]any{{"plan": "gold", "cameras": 1}, {"plan": "pro", "cameras": 0}, {"plan": "pro", "cameras": 101}, {"plan": "pro"}} {
		want(t, call(t, p.h, http.MethodPost, path, as("alice"), bad), 422, fmt.Sprint(bad))
	}
	if len(p.fake.Checkouts) != 0 || len(p.fake.Customers) != 0 || len(p.store.ledger) != 0 {
		t.Fatalf("a refused checkout reached the provider or the ledger")
	}

	// The real thing. The request tries to say where to come back to; the
	// addresses are the server's own.
	headers := as("alice")
	headers["Origin"], headers["Referer"], headers["X-Forwarded-Host"] = "https://evil.example.test", "https://evil.example.test/x", "evil.example.test"
	evil := map[string]any{"plan": "pro", "cameras": 3, "success_url": "https://evil.example.test/thanks", "return_url": "https://evil.example.test"}
	rec = call(t, p.h, http.MethodPost, path, headers, evil)
	if rec.Code == 200 {
		t.Fatal("a body with a return address of its own must be refused")
	}
	rec = call(t, p.h, http.MethodPost, path, headers, body)
	want(t, rec, 200, "checkout")
	url := decode[map[string]string](t, rec.Body.Bytes())["url"]
	if !strings.HasPrefix(url, "https://pay.example.test/checkout/") {
		t.Errorf("url = %q", url)
	}
	if len(p.fake.Checkouts) != 1 {
		t.Fatalf("checkouts = %d", len(p.fake.Checkouts))
	}
	got := p.fake.Checkouts[0]
	wantReq := billing.CheckoutRequest{AccountID: 1, CustomerRef: "cus_test_1", Plan: plans.Pro, Cameras: 3,
		SuccessURL: "https://nationcam.example.test/dashboard/billing/1?checkout=done",
		CancelURL:  "https://nationcam.example.test/dashboard/billing/1?checkout=cancelled"}
	if got.AccountID != wantReq.AccountID || got.CustomerRef != wantReq.CustomerRef || got.Plan != wantReq.Plan || got.Cameras != wantReq.Cameras ||
		got.SuccessURL != wantReq.SuccessURL || got.CancelURL != wantReq.CancelURL {
		t.Errorf("checkout request = %+v\nwant %+v", got, wantReq)
	}
	// The customer is recorded at once (events find the account by it), the
	// account is still unpaid, and the ledger says what was started.
	b := p.billing(1)
	if b.StripeCustomerID.String != "cus_test_1" || b.BillingStatus != plans.StatusUnpaid || b.Plan.Valid {
		t.Errorf("after starting: %+v", b)
	}
	last := p.store.ledger[len(p.store.ledger)-1]
	if last.Kind != billing.KindCheckoutStarted || last.Actor != "alice" || last.Provider != "stripe" ||
		string(last.Detail) != `{"customer":"cus_test_1","monthly_cents":68700,"plan":"pro","quantity":3}` {
		t.Errorf("ledger row = %+v %s", last, last.Detail)
	}

	// One payment at a time: while that page is open a second is refused,
	// the first call included (it used to skip the check, so two could be
	// started before either was paid). The customer is reused, never remade.
	rec = call(t, p.h, http.MethodPost, path, as("alice"), body)
	if rec.Code != http.StatusConflict || !strings.Contains(decodeError(t, rec).Message, "already open") {
		t.Errorf("a second checkout while the first is open: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(t, p.h, http.MethodPost, path, as("alice"), map[string]any{"plan": "essential", "cameras": 1})
	want(t, rec, http.StatusConflict, "another plan while the first is open")
	if len(p.fake.Customers) != 1 || len(p.fake.Checkouts) != 1 || len(p.store.ledger) != 1 {
		t.Errorf("customers %v, checkouts %d, ledger %d", p.fake.Customers, len(p.fake.Checkouts), len(p.store.ledger))
	}
	// The page ran out unpaid: another may be started.
	p.fake.ExpireCheckouts()
	want(t, call(t, p.h, http.MethodPost, path, as("alice"), body), 200, "after the first page expired")
	if len(p.fake.Customers) != 1 || len(p.fake.Reads) == 0 {
		t.Errorf("customers %v, reads %v", p.fake.Customers, p.fake.Reads)
	}
	// A subscription we have not heard about yet still stands in the way.
	p.fake.Set("cus_test_1", proSub(billing.SubActive))
	rec = call(t, p.h, http.MethodPost, path, as("alice"), body)
	if rec.Code != http.StatusConflict || !strings.Contains(decodeError(t, rec).Message, "already has a subscription") {
		t.Errorf("with a live subscription: %d %s", rec.Code, rec.Body.String())
	}
	// So does any that is not over, behind however many that are: one whose
	// first payment is still going through may yet be paid. (This used to be
	// allowed, which is how an account came to have two subscriptions.)
	for _, status := range []string{billing.SubIncomplete, billing.SubTrialing, billing.SubPastDue, billing.SubUnpaid, billing.SubPaused} {
		p.fake.Set("cus_test_1", proSub(status))
		older := proSub(status)
		older.Ref = "sub_test_OLDER"
		p.fake.Add("cus_test_1", older)
		newer := proSub(billing.SubIncompleteExpired)
		newer.Ref = "sub_test_NEWER"
		p.fake.Add("cus_test_1", newer)
		want(t, call(t, p.h, http.MethodPost, path, as("alice"), body), http.StatusConflict, "with a subscription that is "+status)
	}
	// Only ones that are over for good do not.
	p.fake.Set("cus_test_1", proSub(billing.SubIncompleteExpired))
	gone := proSub(billing.SubCanceled)
	gone.Ref = "sub_test_GONE"
	p.fake.Add("cus_test_1", gone)
	want(t, call(t, p.h, http.MethodPost, path, as("alice"), body), 200, "after subscriptions that are over")
	p.fake.ExpireCheckouts()

	// Ten a day per account.
	for i := len(p.fake.Checkouts); i < checkoutsPerDay; i++ {
		want(t, call(t, p.h, http.MethodPost, path, as("alice"), body), 200, fmt.Sprintf("checkout %d", i+1))
		p.fake.ExpireCheckouts()
	}
	rec = call(t, p.h, http.MethodPost, path, as("alice"), body)
	if rec.Code != http.StatusTooManyRequests || len(p.fake.Checkouts) != checkoutsPerDay {
		t.Errorf("checkout %d: %d, provider saw %d", checkoutsPerDay+1, rec.Code, len(p.fake.Checkouts))
	}
	*p.now = p.now.Add(25 * time.Hour)
	want(t, call(t, p.h, http.MethodPost, path, as("alice"), body), 200, "the next day")

	// The provider being down is a 502 that says nothing of why.
	p.fake.Err = errors.New("stripe: HTTP 401 type=invalid_request_error code=api_key_invalid")
	rec = call(t, p.h, http.MethodPost, path, as("alice"), body)
	if e := decodeError(t, rec); rec.Code != http.StatusBadGateway || e.Code != "upstream_failed" || strings.Contains(rec.Body.String(), "api_key") || len(e.Fields) != 0 {
		t.Errorf("provider down: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCheckoutRefusedForAccountsThatDoNotPayByCard(t *testing.T) {
	p := newPayHarness(t, "ready")
	body := map[string]any{"plan": "pro", "cameras": 1}
	cases := map[string]func(){
		"personal": func() { p.store.personal[1] = true },
		"invoice": func() {
			p.store.setBilling(1, func(b *db.GetAccountBillingRow) {
				b.BillingStatus, b.BillingSource = plans.StatusActive, pgText("invoice")
			})
		},
		"plan arranged with NationCam": func() { p.store.plans = map[int32]db.GetAccountPlanRow{1: {Plan: pgText(plans.Pro)}} },
		"already subscribed": func() {
			p.store.setBilling(1, func(b *db.GetAccountBillingRow) {
				b.BillingStatus, b.BillingSource = plans.StatusActive, pgText("stripe")
				b.StripeCustomerID, b.StripeSubscriptionID = pgText("cus_test_1"), pgText("sub_test_1")
			})
		},
	}
	for name, set := range cases {
		p.store.personal, p.store.plans, p.store.billing = map[int32]bool{}, nil, nil
		set()
		rec := call(t, p.h, http.MethodPost, "/v1/accounts/1/billing/checkout", as("alice"), body)
		if rec.Code != http.StatusConflict {
			t.Errorf("%s: status = %d (%s)", name, rec.Code, rec.Body.String())
		}
		rec = call(t, p.h, http.MethodGet, "/v1/accounts/1/billing", as("alice"), nil)
		if b := decode[AccountBilling](t, rec.Body.Bytes()); b.CanCheckout {
			t.Errorf("%s: can_checkout is true", name)
		}
	}
	if len(p.fake.Checkouts) != 0 || len(p.fake.Customers) != 0 {
		t.Error("a refused account reached the provider")
	}
	// An exempt account, with no plan either, is refused too: a card
	// subscription never moves an exempt account (billing.Apply), so one is
	// not sold to it. (This used to be allowed, "made while self-serve was
	// off"; such an account is put on a plan by NationCam.)
	p.store.personal, p.store.plans, p.store.billing = map[int32]bool{}, nil, nil
	want(t, call(t, p.h, http.MethodPost, "/v1/accounts/1/billing/checkout", as("alice"), body), http.StatusConflict, "exempt with no plan")
	if len(p.fake.Checkouts) != 0 || len(p.fake.Customers) != 0 {
		t.Error("an exempt account reached the provider")
	}
	// An unpaid one is what pays.
	p.unpaid()
	want(t, call(t, p.h, http.MethodPost, "/v1/accounts/1/billing/checkout", as("alice"), body), 200, "unpaid")
}

func TestOpenBillingPortalAndSync(t *testing.T) {
	p := newPayHarness(t, "ready")
	p.unpaid()
	portal, sync := "/v1/accounts/1/billing/portal", "/v1/accounts/1/billing/sync"

	// Nothing to manage before the account has a customer; sync answers the
	// billing as it is and asks no one.
	rec := call(t, p.h, http.MethodPost, portal, as("alice"), nil)
	want(t, rec, http.StatusConflict, "portal with no customer")
	rec = call(t, p.h, http.MethodPost, sync, as("alice"), nil)
	want(t, rec, 200, "sync with no customer")
	if b := decode[AccountBilling](t, rec.Body.Bytes()); b.State != plans.StatusUnpaid || p.fake.Calls() != 0 {
		t.Errorf("sync with no customer: %+v, provider asked %d times", b, p.fake.Calls())
	}
	for _, path := range []string{portal, sync} {
		want(t, call(t, p.h, http.MethodPost, path, as("victor"), nil), 403, path+" as a viewer")
		want(t, call(t, p.h, http.MethodPost, path, as("bob"), nil), 404, path+" as a stranger")
		want(t, call(t, p.h, http.MethodPost, path, nil, nil), 401, path+" with no credential")
	}

	// The customer came back from the payment page before the provider's
	// event: sync asks and the account is active at once.
	want(t, call(t, p.h, http.MethodPost, "/v1/accounts/1/billing/checkout", as("alice"), map[string]any{"plan": "pro", "cameras": 2}), 200, "checkout")
	p.fake.Set("cus_test_1", proSub(billing.SubActive))
	*p.now = p.now.Add(2 * time.Minute)
	rec = call(t, p.h, http.MethodPost, sync, as("alice"), nil)
	want(t, rec, 200, "sync")
	b := decode[AccountBilling](t, rec.Body.Bytes())
	if b.State != plans.StatusActive || b.Plan != plans.Pro || b.CameraSeats == nil || *b.CameraSeats != 2 || b.Source != "stripe" || !b.CanManage || b.CanCheckout {
		t.Errorf("after sync: %+v", b)
	}
	last := p.store.ledger[len(p.store.ledger)-1]
	if last.Kind != billing.KindSubscriptionSynced || last.Actor != "alice" || last.FromStatus.String != plans.StatusUnpaid || last.ToStatus.String != plans.StatusActive {
		t.Errorf("ledger row = %+v", last)
	}
	if !slices.Contains(p.notices.kinds, "1:"+billing.NoticeWelcome) {
		t.Errorf("notices = %v", p.notices.kinds)
	}

	// Six a minute for one account.
	n := 0
	for i := 0; i < 10; i++ {
		if call(t, p.h, http.MethodPost, sync, as("alice"), nil).Code == 200 {
			n++
		}
	}
	if n != syncsPerMinute-1 {
		t.Errorf("%d more syncs allowed in the minute, want %d", n, syncsPerMinute-1)
	}
	want(t, call(t, p.h, http.MethodPost, sync, as("alice"), nil), http.StatusTooManyRequests, "the seventh sync")

	// The portal, with the server's own return address.
	rec = call(t, p.h, http.MethodPost, portal, as("alice"), nil)
	want(t, rec, 200, "portal")
	if url := decode[map[string]string](t, rec.Body.Bytes())["url"]; url != "https://pay.example.test/portal/cus_test_1" {
		t.Errorf("portal url = %q", url)
	}
	if !slices.Equal(p.fake.Portals, []string{"cus_test_1 https://nationcam.example.test/dashboard/billing/1"}) {
		t.Errorf("portal sessions = %v", p.fake.Portals)
	}
	// Staff may open it for a customer they are helping.
	want(t, call(t, p.h, http.MethodPost, portal, staff(), nil), 200, "portal as staff")
}

// ── The webhook ──────────────────────────────────────────────────────

// An unsigned or badly signed call changes nothing and reads nothing.
func TestWebhookRejectsWhatStripeDidNotSign(t *testing.T) {
	p := newPayHarness(t, "ready")
	p.unpaid()
	p.store.setBilling(1, func(b *db.GetAccountBillingRow) { b.StripeCustomerID = pgText("cus_test_1") })
	p.fake.Set("cus_test_1", proSub(billing.SubActive))
	before := p.billing(1)

	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)

	payload := stripeFixture(t, "checkout.session.completed")
	good := billing.SignStripePayload(payload, paySecret, *p.now)
	stamp, sig, _ := strings.Cut(good, ",")
	tampered := bytes.Replace(payload, []byte(`"cus_test_1"`), []byte(`"cus_test_2"`), 1)
	cases := map[string]struct {
		body      []byte
		signature string
	}{
		"no signature":      {payload, ""},
		"tampered body":     {tampered, good},
		"wrong secret":      {payload, billing.SignStripePayload(payload, "whsec_test_SOMEONE_ELSES", *p.now)},
		"stale timestamp":   {payload, billing.SignStripePayload(payload, paySecret, p.now.Add(-6*time.Minute))},
		"future timestamp":  {payload, billing.SignStripePayload(payload, paySecret, p.now.Add(6*time.Minute))},
		"timestamp swapped": {payload, "t=1," + sig},
		"no v1":             {payload, stamp},
		"garbage":           {payload, "v1=deadbeef"},
		"empty body":        {nil, good},
	}
	for name, c := range cases {
		rec := p.hookWith(c.body, c.signature)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, rec.Code)
			continue
		}
		e := decodeError(t, rec)
		if name == "empty body" { // refused before the handler: there is nothing to check a signature over
			continue
		}
		if e.Message != "the signature is missing or not valid" || len(e.Fields) != 0 {
			t.Errorf("%s: error = %+v", name, e)
		}
		// Nothing of what was sent comes back.
		for _, leak := range []string{"cus_test", "evt_test", "buyer@example.test", "cs_test", sig} {
			if strings.Contains(rec.Body.String(), leak) {
				t.Errorf("%s: the answer echoes %q", name, leak)
			}
		}
	}
	if p.store.eventLookups != 0 || p.fake.Calls() != 0 || len(p.store.ledger) != 0 {
		t.Errorf("an unsigned call did work: %d database lookups, %d provider calls, %d ledger rows", p.store.eventLookups, p.fake.Calls(), len(p.store.ledger))
	}
	if after := p.billing(1); after != before {
		t.Errorf("an unsigned call changed the account:\n%+v\n%+v", before, after)
	}
	if len(p.store.fs.calls) != 0 || len(p.notices.kinds) != 0 || len(p.store.deliveries) != 0 {
		t.Error("an unsigned call had side effects")
	}

	// Signed, but not an event: 400, and still nothing read.
	junk := []byte(`{"hello":"world"}`)
	rec := p.hook(junk)
	if rec.Code != 400 || decodeError(t, rec).Message != "the body is not an event" || strings.Contains(rec.Body.String(), "hello") || p.store.eventLookups != 0 {
		t.Errorf("signed junk: %d %s", rec.Code, rec.Body.String())
	}
	// Too big: refused before it is read into anything.
	big := append([]byte(`{"id":"evt_test_big","type":"x","pad":"`), bytes.Repeat([]byte("a"), webhookMaxBody+1)...)
	big = append(big, `"}`...)
	if rec := p.hook(big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a body over 1 MB: status = %d", rec.Code)
	}
	if p.store.eventLookups != 0 {
		t.Error("an oversized body reached the database")
	}

	// A signed event then works, and nothing secret or personal was logged
	// along the way.
	want(t, p.hook(payload), 200, "the signed event")
	if p.billing(1).BillingStatus != plans.StatusActive {
		t.Error("the signed event was not applied")
	}
	for _, leak := range []string{paySecret, sig, "buyer@example.test", "Example Builder", "amount_total", "cs_test_"} {
		if strings.Contains(logs.String(), leak) {
			t.Errorf("the log has %q", leak)
		}
	}
}

func TestWebhookLifecycle(t *testing.T) {
	p := newPayHarness(t, "ready")
	p.unpaid()
	ctx := context.Background()
	// Account 1 has a private camera with a stream (11) and a public one (10).
	want(t, call(t, p.h, http.MethodPost, "/v1/accounts/1/billing/checkout", as("alice"), map[string]any{"plan": "pro", "cameras": 2}), 200, "checkout")

	// The customer pays. Stripe sends three events in whatever order.
	p.fake.Set("cus_test_1", proSub(billing.SubActive))
	for _, name := range []string{"invoice.paid", "customer.subscription.created", "checkout.session.completed"} {
		rec := p.hook(stripeFixture(t, name))
		want(t, rec, 200, name)
		if got := strings.TrimSpace(rec.Body.String()); got != `{"received":true}` {
			t.Errorf("%s: body = %s", name, got)
		}
	}
	b := p.billing(1)
	if b.BillingStatus != plans.StatusActive || b.BillingSource.String != "stripe" || b.Plan.String != plans.Pro || *b.CameraSeats != 2 ||
		b.StripeSubscriptionID.String != "sub_test_0001" || !b.PaidThrough.Valid {
		t.Fatalf("after paying: %+v", b)
	}
	// What the customer and the rest of the API now see.
	rec := call(t, p.h, http.MethodGet, "/v1/accounts/1/billing", as("alice"), nil)
	if ab := decode[AccountBilling](t, rec.Body.Bytes()); ab.State != plans.StatusActive || ab.Plan != plans.Pro || !ab.CanManage || ab.CanCheckout {
		t.Errorf("billing after paying: %+v", ab)
	}
	if len(p.store.deliveries) != 0 {
		// (no webhook is registered for the account in this test)
		t.Errorf("deliveries = %d", len(p.store.deliveries))
	}

	// The same event again: 200, and nothing is asked or written.
	calls, rows := p.fake.Calls(), len(p.store.ledger)
	want(t, p.hook(stripeFixture(t, "invoice.paid")), 200, "duplicate")
	if p.fake.Calls() != calls || len(p.store.ledger) != rows {
		t.Errorf("a duplicate did work: calls %d->%d, ledger %d->%d", calls, p.fake.Calls(), rows, len(p.store.ledger))
	}

	// A payment fails: past due, a grace 14 days out, service still on.
	*p.now = p.now.AddDate(0, 1, 0)
	failedAt := *p.now
	p.fake.Subs["cus_test_1"][0].Status = billing.SubPastDue
	want(t, p.hook(stripeFixture(t, "invoice.payment_failed")), 200, "payment failed")
	b = p.billing(1)
	if b.BillingStatus != plans.StatusPastDue || !b.GraceEndsAt.Time.Equal(plans.GraceEnd(failedAt)) {
		t.Fatalf("after a failed payment: %+v", b)
	}
	// Tried again three days later: another event, the same grace.
	*p.now = p.now.AddDate(0, 0, 3)
	want(t, p.hook(hookEvent(t, "invoice.payment_failed", "evt_test_second_failure")), 200, "second failure")
	if b = p.billing(1); !b.GraceEndsAt.Time.Equal(plans.GraceEnd(failedAt)) {
		t.Fatalf("a repeat moved the grace: %v", b.GraceEndsAt.Time)
	}
	if svc := billing.ColumnsOf(b).Resolve(*p.now); !svc.PrivateOn {
		t.Fatal("past due within grace must still be in service")
	}

	// The hourly job freezes it when the grace runs out (played here by
	// writing what the job writes) and stops the private stream.
	*p.now = plans.GraceEnd(failedAt).Add(time.Hour)
	p.store.setBilling(1, func(r *db.GetAccountBillingRow) {
		r.BillingStatus, r.FrozenAt, r.HoldEndsAt = plans.StatusFrozen, pgts(*p.now), pgts(plans.HoldEnd(*p.now))
	})
	p.store.fs.calls = nil
	d := Deps{Store: p.store, Streams: p.store.fs, Now: func() time.Time { return *p.now }}
	d.streamSyncer().Account(ctx, 1)
	if !slices.Equal(p.store.fs.calls, []string{"stop stream-11"}) {
		t.Fatalf("streams on freeze = %v", p.store.fs.calls)
	}
	rec = call(t, p.h, http.MethodGet, "/v1/cameras/11/still.jpg", as("alice"), nil)
	want(t, rec, http.StatusForbidden, "a frozen private camera")

	// A webhook can not end the account, nor move its hold.
	hold := p.billing(1).HoldEndsAt.Time
	p.fake.Subs["cus_test_1"][0].Status = billing.SubCanceled
	want(t, p.hook(stripeFixture(t, "customer.subscription.deleted")), 200, "deleted while frozen")
	if b = p.billing(1); b.BillingStatus != plans.StatusFrozen || !b.HoldEndsAt.Time.Equal(hold) {
		t.Fatalf("after a cancel while frozen: %s, hold %v", b.BillingStatus, b.HoldEndsAt.Time)
	}

	// Paid again: active, and the stream the freeze stopped is started.
	p.store.fs.calls = nil
	p.fake.Set("cus_test_1", proSub(billing.SubActive))
	want(t, p.hook(hookEvent(t, "invoice.paid", "evt_test_paid_again")), 200, "paid again")
	b = p.billing(1)
	if b.BillingStatus != plans.StatusActive || b.HoldEndsAt.Valid || b.GraceEndsAt.Valid || b.StreamsStoppedAt.Valid {
		t.Fatalf("after paying again: %+v", b)
	}
	if !slices.Equal(p.store.fs.calls, []string{"start stream-11"}) {
		t.Errorf("streams on reactivation = %v", p.store.fs.calls)
	}
	if !slices.Contains(p.notices.kinds, "1:"+billing.NoticeReactivated) {
		t.Errorf("notices = %v", p.notices.kinds)
	}

	// The staff view has the ledger: every event once, moves with from/to.
	rec = call(t, p.h, http.MethodGet, "/v1/staff/accounts/1/billing/events", staff(), nil)
	want(t, rec, 200, "events")
	evs := decode[struct{ Data []BillingEvent }](t, rec.Body.Bytes()).Data
	var moves []string
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].FromStatus != "" {
			moves = append(moves, evs[i].Kind+" "+evs[i].FromStatus+">"+evs[i].ToStatus)
		}
	}
	wantMoves := []string{"invoice.paid unpaid>active", "invoice.payment_failed active>past_due", "invoice.paid frozen>active"}
	if !slices.Equal(moves, wantMoves) {
		t.Errorf("moves = %v\nwant %v", moves, wantMoves)
	}
}

func TestWebhookOutOfOrderUnknownCustomerAndFailure(t *testing.T) {
	p := newPayHarness(t, "ready")
	p.unpaid()
	p.store.setBilling(1, func(b *db.GetAccountBillingRow) { b.StripeCustomerID = pgText("cus_test_1") })

	// The provider's truth is "active". The event that says the payment
	// failed (old news) arrives after the one that says it was paid.
	p.fake.Set("cus_test_1", proSub(billing.SubActive))
	want(t, p.hook(stripeFixture(t, "invoice.paid")), 200, "paid")
	want(t, p.hook(stripeFixture(t, "invoice.payment_failed")), 200, "the late failure")
	want(t, p.hook(stripeFixture(t, "customer.subscription.created")), 200, "the late created")
	if b := p.billing(1); b.BillingStatus != plans.StatusActive || b.GraceEndsAt.Valid {
		t.Errorf("after out-of-order events: %s, grace %v", b.BillingStatus, b.GraceEndsAt)
	}

	// An event about a customer no account has: 200 (Stripe must not retry
	// it for three days), recorded against no account, nothing changed.
	stranger := bytes.ReplaceAll(hookEvent(t, "invoice.paid", "evt_test_stranger"), []byte("cus_test_1"), []byte("cus_test_NOBODY"))
	stranger = bytes.ReplaceAll(stranger, []byte(`"account_id": "1"`), []byte(`"account_id": "999"`))
	before, calls := p.billing(1), p.fake.Calls()
	want(t, p.hook(stranger), 200, "unknown customer")
	last := p.store.ledger[len(p.store.ledger)-1]
	if last.AccountID != nil || last.ProviderEventID.String != "evt_test_stranger" || p.fake.Calls() != calls || p.billing(1) != before {
		t.Errorf("unknown customer: ledger %+v", last)
	}

	// The provider cannot be asked: 500, nothing recorded, so Stripe sends
	// it again; then it works.
	p.fake.Subs["cus_test_1"][0].Status = billing.SubPastDue
	p.fake.Err = errors.New("stripe: HTTP 503")
	rows := len(p.store.ledger)
	ev := hookEvent(t, "invoice.payment_failed", "evt_test_retry")
	rec := p.hook(ev)
	if e := decodeError(t, rec); rec.Code != 500 || e.Code != "internal" || strings.Contains(rec.Body.String(), "stripe") {
		t.Errorf("provider down: %d %s", rec.Code, rec.Body.String())
	}
	if len(p.store.ledger) != rows || p.billing(1).BillingStatus != plans.StatusActive {
		t.Error("a failed event was recorded or applied")
	}
	p.fake.Err = nil
	want(t, p.hook(ev), 200, "the retry")
	if p.billing(1).BillingStatus != plans.StatusPastDue {
		t.Error("the retried event was not applied")
	}
}

func TestWebhookRateLimit(t *testing.T) {
	p := newPayHarness(t, "ready")
	// Unsigned calls are not counted: they cost one HMAC and cannot use up
	// the provider's allowance.
	for i := 0; i < webhookEventsPerMinute+50; i++ {
		if rec := p.hookWith([]byte(`{}`), "t=1,v1=00"); rec.Code != 400 {
			t.Fatalf("unsigned call %d: %d", i, rec.Code)
		}
	}
	for i := 0; i < webhookEventsPerMinute; i++ {
		if rec := p.hook(hookEvent(t, "invoice.paid", fmt.Sprintf("evt_test_n%04d", i))); rec.Code != 200 {
			t.Fatalf("event %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := p.hook(hookEvent(t, "invoice.paid", "evt_test_one_too_many"))
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("event over the limit: %d", rec.Code)
	}
	*p.now = p.now.Add(time.Minute)
	want(t, p.hook(hookEvent(t, "invoice.paid", "evt_test_next_minute")), 200, "the next minute")
}

// ── The spec ─────────────────────────────────────────────────────────

func TestPaymentsInTheSpec(t *testing.T) {
	p := newPayHarness(t, "ready")
	spec := p.api.OpenAPI()

	// The webhook is the only operation of the whole API with no credential.
	if len(openOperations) != 1 || !openOperations["receive-stripe-webhook"] {
		t.Errorf("openOperations = %v", openOperations)
	}
	var open []string
	for _, item := range spec.Paths {
		for _, op := range []*huma.Operation{item.Get, item.Post, item.Put, item.Patch, item.Delete} {
			if op != nil && len(op.Security) == 0 {
				open = append(open, op.OperationID)
			}
		}
	}
	if !slices.Equal(open, []string{"receive-stripe-webhook"}) {
		t.Errorf("operations with no credential = %v", open)
	}

	hook := spec.Paths["/billing/stripe/webhook"].Post
	if hook == nil || hook.MaxBodyBytes != 1<<20 || hook.Metadata["session_only"] != true || hook.Extensions["x-session-only"] != true {
		t.Fatalf("webhook operation = %+v", hook)
	}
	for id, path := range map[string]string{
		"start-account-checkout":      "/accounts/{account_id}/billing/checkout",
		"open-account-billing-portal": "/accounts/{account_id}/billing/portal",
		"sync-account-billing":        "/accounts/{account_id}/billing/sync",
	} {
		op := spec.Paths[path].Post
		if op == nil || op.OperationID != id || op.Metadata["session_only"] != true || !slices.Contains(op.Tags, tagBilling) {
			t.Errorf("%s = %+v", id, op)
		}
	}
	cfg := spec.Paths["/billing/config"].Get
	if cfg == nil || cfg.OperationID != "get-billing-config" || cfg.Metadata["session_only"] == true || cfg.Tags[0] != tagBilling {
		t.Errorf("get-billing-config = %+v", cfg)
	}

	// The AI connector never offers the webhook, to anyone, and cannot call
	// it; a token is not offered the session-only three either.
	tok := bearer(mustCreate(t, p.h, "read:cameras").Token)
	for who, headers := range map[string]map[string]string{"a member": as("alice"), "staff": staff(), "a token": tok} {
		_, r := rpc(t, p.h, headers, "tools/list", nil)
		names := []string{}
		for _, tool := range r.Result.Tools {
			names = append(names, tool.Name)
		}
		if slices.Contains(names, "receive_stripe_webhook") {
			t.Errorf("%s is offered the webhook as a tool", who)
		}
		if !slices.Contains(names, "get_billing_config") {
			t.Errorf("%s is not offered get_billing_config", who)
		}
		if who == "a token" && (slices.Contains(names, "start_account_checkout") || slices.Contains(names, "sync_account_billing")) {
			t.Errorf("a token is offered payment tools: %v", names)
		}
	}
	rec, r := rpc(t, p.h, as("alice"), "tools/call", map[string]any{"name": "receive_stripe_webhook", "arguments": map[string]any{}})
	if rec.Code == 200 && r.Error == nil && len(p.store.ledger) != 0 {
		t.Errorf("the connector called the webhook: %s", rec.Body.String())
	}

	// The website's own credential reads the config (a signed-out marketing
	// page asks whether to show "Start now") and nothing else of billing.
	rec = call(t, p.h, http.MethodGet, "/v1/billing/config", site("203.0.113.7"), nil)
	if cfg := decode[map[string]any](t, rec.Body.Bytes()); rec.Code != 200 || cfg["self_serve"] != true {
		t.Errorf("config as the website: %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/v1/accounts/1/billing/checkout", "/v1/accounts/1/billing/portal", "/v1/accounts/1/billing/sync"} {
		if rec := call(t, p.h, http.MethodPost, path, site("203.0.113.7"), map[string]any{"plan": "pro", "cameras": 1}); rec.Code != http.StatusForbidden {
			t.Errorf("%s as the website: %d", path, rec.Code)
		}
	}
	if rec := call(t, p.h, http.MethodGet, "/v1/accounts/1/billing", site("203.0.113.7"), nil); rec.Code != http.StatusForbidden {
		t.Errorf("an account's billing as the website: %d", rec.Code)
	}
	want(t, call(t, p.h, http.MethodGet, "/v1/billing/config", nil, nil), 401, "config with no credential")

	// list-plans carries the price, and it is the plan table's.
	rec = call(t, p.h, http.MethodGet, "/v1/plans", as("alice"), nil)
	for _, pl := range decode[struct{ Data []Plan }](t, rec.Body.Bytes()).Data {
		row, _ := plans.Lookup(pl.ID)
		if pl.MonthlyCents != row.MonthlyCents || pl.MonthlyCents <= 0 {
			t.Errorf("%s: monthly_cents = %d", pl.ID, pl.MonthlyCents)
		}
	}
}

// A signed event cannot tie a customer to an account: only
// start-account-checkout does. An event whose customer no account has is
// recorded and changes nothing, whatever account its contents name; a
// checkout that names another account than its customer's is flagged.
func TestWebhookNeverBindsACustomerToAnAccount(t *testing.T) {
	p := newPayHarness(t, "ready")
	p.unpaid() // account 1: unpaid, and no customer at the provider
	p.store.setBilling(2, func(b *db.GetAccountBillingRow) { b.BillingStatus = plans.StatusUnpaid })
	// A buyer of something else on the same Stripe account, who wrote account
	// 1 on the purchase (client_reference_id and metadata, as the recorded
	// checkout carries them).
	p.fake.Set("cus_test_1", proSub(billing.SubActive))
	before := p.billing(1)
	for i, name := range []string{"checkout.session.completed", "customer.subscription.created", "invoice.paid", "customer.subscription.updated"} {
		want(t, p.hook(hookEvent(t, name, fmt.Sprintf("evt_test_bind_%d", i))), 200, name)
		if last := p.store.ledger[len(p.store.ledger)-1]; last.AccountID != nil {
			t.Errorf("%s was recorded against account %d", name, *last.AccountID)
		}
	}
	if got := p.billing(1); got != before || got.StripeCustomerID.Valid || p.fake.Calls() != 0 {
		t.Fatalf("an event bound a customer to the account or moved it: %+v (provider asked %d times)", got, p.fake.Calls())
	}

	// The customer belongs to account 2 (we made it there); the checkout
	// event says account 1. Neither is touched, and staff can see why.
	p.store.setBilling(2, func(b *db.GetAccountBillingRow) { b.StripeCustomerID = pgText("cus_test_1") })
	before2 := p.billing(2)
	want(t, p.hook(hookEvent(t, "checkout.session.completed", "evt_test_cross")), 200, "a checkout naming another account")
	last := p.store.ledger[len(p.store.ledger)-1]
	if last.AccountID == nil || *last.AccountID != 2 || !strings.Contains(string(last.Detail), billing.FlagAccountMismatch) {
		t.Errorf("ledger row: %+v %s", last, last.Detail)
	}
	if p.billing(1) != before || p.billing(2) != before2 || p.fake.Calls() != 0 {
		t.Error("a checkout naming another account changed something")
	}
}
