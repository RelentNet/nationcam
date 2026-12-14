package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// Stripe is the payment provider, spoken to with plain net/http: a handful
// of calls and one signature check, no SDK. It was written from Stripe's documented
// API and has never talked to Stripe; stripe_test.go holds it to the request
// shapes and the recorded event shapes in testdata/.
//
// Hosted Checkout and the hosted Customer Portal do everything a customer
// does with a card, so the only things this server sends are "make a
// customer", "make a payment page", "make a portal page", "what is this
// customer's subscription" and "what is this price".

const (
	stripeAPI = "https://api.stripe.com"
	// stripeTimeout bounds one call. Some are made while an account's row is
	// locked (Reconciler), so it is short.
	stripeTimeout = 10 * time.Second
	// stripeMaxBody bounds what is read of an answer.
	stripeMaxBody = 1 << 20
	// SignatureTolerance is how old (or how far ahead) an event's signature
	// may be.
	SignatureTolerance = 5 * time.Minute
	// CheckoutLifetime is how long a payment page that is not paid stays
	// open: the shortest Stripe allows.
	CheckoutLifetime = 30 * time.Minute
	// StripeSignatureHeader is the header Stripe signs its events in.
	StripeSignatureHeader = "Stripe-Signature"
)

// StripeConfig is what Stripe needs from the environment.
type StripeConfig struct {
	SecretKey     string            // STRIPE_SECRET_KEY
	WebhookSecret string            // STRIPE_WEBHOOK_SECRET
	Prices        map[string]string // STRIPE_PRICES: plan id -> Stripe price id
	AutomaticTax  bool              // STRIPE_AUTOMATIC_TAX
}

// Configured says whether all three of key, signing secret and prices are
// set. Card payment exists only then.
func (c StripeConfig) Configured() bool {
	return c.SecretKey != "" && c.WebhookSecret != "" && len(c.Prices) > 0
}

// ParseStripePrices reads STRIPE_PRICES: "essential=price_…,pro=price_…,premium=price_…".
// "" is no prices. A plan named twice, or an entry that is not key=value, is
// an error; which plans are there, and what they cost, is VerifyPrices' job.
func ParseStripePrices(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" || v == "" {
			return nil, fmt.Errorf("STRIPE_PRICES: %q is not plan=price", part)
		}
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("STRIPE_PRICES: %q is given twice", k)
		}
		out[k] = v
	}
	return out, nil
}

// Stripe implements Provider.
type Stripe struct {
	key    string
	secret string
	prices map[string]string // plan -> price
	plans  map[string]string // price -> plan
	tax    bool
	// base is always stripeAPI outside this package's tests: there is no way
	// to set it from configuration.
	base string
	hc   *http.Client
	now  func() time.Time
}

// NewStripe returns the provider, or an error when the configuration is not
// complete.
func NewStripe(cfg StripeConfig) (*Stripe, error) {
	if !cfg.Configured() {
		return nil, errors.New("billing: STRIPE_SECRET_KEY, STRIPE_WEBHOOK_SECRET and STRIPE_PRICES are all needed")
	}
	s := &Stripe{
		key: cfg.SecretKey, secret: cfg.WebhookSecret, tax: cfg.AutomaticTax,
		prices: map[string]string{}, plans: map[string]string{},
		base: stripeAPI,
		// Its own client: not the webhook sender's, not the default one. A
		// redirect is never followed, so the key is sent to one host only.
		hc: &http.Client{
			Timeout:       stripeTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		now: time.Now,
	}
	for plan, price := range cfg.Prices {
		if other, dup := s.plans[price]; dup {
			return nil, fmt.Errorf("billing: STRIPE_PRICES gives %s and %s the same price", other, plan)
		}
		s.prices[plan], s.plans[price] = price, plan
	}
	return s, nil
}

// StripeError is Stripe refusing a request. It carries what identifies the
// problem and never Stripe's message, which can quote what was sent.
type StripeError struct {
	Status    int
	Type      string
	Code      string
	Param     string
	RequestID string
}

func (e *StripeError) Error() string {
	msg := "stripe: HTTP " + strconv.Itoa(e.Status)
	for _, kv := range [][2]string{{"type", e.Type}, {"code", e.Code}, {"param", e.Param}, {"request", e.RequestID}} {
		if kv[1] != "" {
			msg += " " + kv[0] + "=" + kv[1]
		}
	}
	return msg
}

// idempotencyKey is the same for the same request made again within the same
// window, so a double click or a retry makes one thing at Stripe, and
// different for a different request, which Stripe would otherwise refuse.
func idempotencyKey(path string, form url.Values, window string) string {
	sum := sha256.Sum256([]byte(path + "\n" + form.Encode() + "\n" + window))
	return "nc-" + hex.EncodeToString(sum[:16])
}

// do makes one call. form is the query of a GET and the body of a POST.
// idem is the Idempotency-Key of a POST.
func (s *Stripe) do(ctx context.Context, method, path string, form url.Values, idem string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, stripeTimeout)
	defer cancel()
	target := s.base + path
	var body io.Reader
	if method == http.MethodGet {
		if len(form) > 0 {
			target += "?" + form.Encode()
		}
	} else {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return fmt.Errorf("stripe: %s %s: %w", method, path, err)
	}
	req.Header.Set("Authorization", "Bearer "+s.key)
	req.Header.Set("Accept", "application/json")
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if idem != "" {
			req.Header.Set("Idempotency-Key", idem)
		}
	}
	resp, err := s.hc.Do(req)
	if err != nil {
		// A *url.Error names the address; the path is enough, and the query
		// is left out.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("stripe: %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, stripeMaxBody))
	if err != nil {
		return fmt.Errorf("stripe: %s %s: reading the answer: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		se := &StripeError{Status: resp.StatusCode, RequestID: resp.Header.Get("Request-Id")}
		var e struct {
			Error struct {
				Type  string `json:"type"`
				Code  string `json:"code"`
				Param string `json:"param"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil {
			se.Type, se.Code, se.Param = e.Error.Type, e.Error.Code, e.Error.Param
		}
		return se
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("stripe: %s %s: the answer is not what was expected: %w", method, path, err)
	}
	return nil
}

// Customer makes the Stripe customer of an account. Asked again within a day
// with the same name it returns the same customer.
func (s *Stripe) Customer(ctx context.Context, accountID int32, name string) (string, error) {
	form := url.Values{}
	form.Set("name", name)
	form.Set("metadata[account_id]", strconv.Itoa(int(accountID)))
	var out struct {
		ID string `json:"id"`
	}
	if err := s.do(ctx, http.MethodPost, "/v1/customers", form, idempotencyKey("/v1/customers", form, ""), &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("stripe: the customer has no id")
	}
	return out.ID, nil
}

// Checkout makes a hosted payment page for a monthly subscription to one
// plan, one unit per camera.
func (s *Stripe) Checkout(ctx context.Context, req CheckoutRequest) (string, error) {
	price, ok := s.prices[req.Plan]
	if !ok {
		return "", fmt.Errorf("%w: no price is configured for the %s plan", ErrPriceMismatch, req.Plan)
	}
	if req.CustomerRef == "" || req.Cameras < 1 || req.SuccessURL == "" || req.CancelURL == "" {
		return "", errors.New("stripe: a checkout needs a customer, at least one camera and both return addresses")
	}
	account := strconv.Itoa(int(req.AccountID))
	form := url.Values{}
	form.Set("mode", "subscription")
	form.Set("customer", req.CustomerRef)
	form.Set("client_reference_id", account)
	form.Set("metadata[account_id]", account)
	form.Set("subscription_data[metadata][account_id]", account)
	form.Set("line_items[0][price]", price)
	form.Set("line_items[0][quantity]", strconv.Itoa(req.Cameras))
	for i, x := range req.Extras {
		p, ok := s.prices[x.PriceKey]
		if !ok || x.Quantity < 1 {
			return "", fmt.Errorf("%w: no price is configured for %s", ErrPriceMismatch, x.PriceKey)
		}
		form.Set(fmt.Sprintf("line_items[%d][price]", i+1), p)
		form.Set(fmt.Sprintf("line_items[%d][quantity]", i+1), strconv.Itoa(x.Quantity))
	}
	form.Set("success_url", req.SuccessURL)
	form.Set("cancel_url", req.CancelURL)
	if s.tax {
		form.Set("automatic_tax[enabled]", "true")
		// Stripe needs leave to keep the address the customer types, to work
		// the tax out from.
		form.Set("customer_update[address]", "auto")
	}
	var out struct {
		URL string `json:"url"`
	}
	// The same request within the same minute is the same page.
	minute := s.now().UTC().Truncate(time.Minute)
	window := minute.Format("2006-01-02T15:04")
	// A page that is not paid goes away by itself: while one is open the
	// account cannot start another (start-account-checkout), so it must not
	// stay open for Stripe's day. Counted from the minute, so the same
	// request within the minute is still the same request.
	form.Set("expires_at", strconv.FormatInt(minute.Add(CheckoutLifetime+time.Minute).Unix(), 10))
	if err := s.do(ctx, http.MethodPost, "/v1/checkout/sessions", form, idempotencyKey("/v1/checkout/sessions", form, window), &out); err != nil {
		return "", err
	}
	if out.URL == "" {
		return "", errors.New("stripe: the checkout has no address")
	}
	return out.URL, nil
}

// Portal makes a session of Stripe's hosted customer portal.
func (s *Stripe) Portal(ctx context.Context, customerRef, returnURL string) (string, error) {
	if customerRef == "" || returnURL == "" {
		return "", errors.New("stripe: a portal session needs a customer and a return address")
	}
	form := url.Values{}
	form.Set("customer", customerRef)
	form.Set("return_url", returnURL)
	var out struct {
		URL string `json:"url"`
	}
	window := s.now().UTC().Format("2006-01-02T15:04")
	if err := s.do(ctx, http.MethodPost, "/v1/billing_portal/sessions", form, idempotencyKey("/v1/billing_portal/sessions", form, window), &out); err != nil {
		return "", err
	}
	if out.URL == "" {
		return "", errors.New("stripe: the portal session has no address")
	}
	return out.URL, nil
}

// stripeRef reads a field Stripe sends either as an id or, expanded, as the
// object with that id.
type stripeRef string

func (r *stripeRef) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*r = stripeRef(s)
		return nil
	}
	var o struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(b, &o); err != nil {
		*r = ""
		return nil // null, or a shape this build does not know: no reference
	}
	*r = stripeRef(o.ID)
	return nil
}

type stripeSubscription struct {
	ID                string    `json:"id"`
	Customer          stripeRef `json:"customer"`
	Status            string    `json:"status"`
	CancelAtPeriodEnd bool      `json:"cancel_at_period_end"`
	CancelAt          *int64    `json:"cancel_at"`
	// The end of the paid period is on the subscription in older API
	// versions and on each item in newer ones; both are read.
	CurrentPeriodEnd int64 `json:"current_period_end"`
	Items            struct {
		Data []struct {
			Quantity         int   `json:"quantity"`
			CurrentPeriodEnd int64 `json:"current_period_end"`
			Price            struct {
				ID         string `json:"id"`
				UnitAmount int    `json:"unit_amount"`
			} `json:"price"`
		} `json:"data"`
	} `json:"items"`
}

func (s *Stripe) subscription(in stripeSubscription) *Subscription {
	out := &Subscription{Ref: in.ID, CustomerRef: string(in.Customer), Status: in.Status,
		// A date to cancel on is the same promise as "at the end of the
		// period": the customer has asked to stop.
		CancelAtPeriodEnd: in.CancelAtPeriodEnd || in.CancelAt != nil}
	end := in.CurrentPeriodEnd
	// The plan's item: the one whose price is a plan's, else the first.
	pick := -1
	for i, it := range in.Items.Data {
		if _, ok := plans.Lookup(s.plans[it.Price.ID]); ok {
			pick = i
			break
		}
	}
	if pick < 0 && len(in.Items.Data) > 0 {
		pick = 0
	}
	if pick >= 0 {
		it := in.Items.Data[pick]
		out.PriceRef, out.Quantity, out.MonthlyCents = it.Price.ID, it.Quantity, it.Price.UnitAmount
		if _, ok := plans.Lookup(s.plans[it.Price.ID]); ok {
			out.Plan = s.plans[it.Price.ID]
		}
		if end == 0 {
			end = it.CurrentPeriodEnd
		}
	}
	if end > 0 {
		out.PeriodEnd = time.Unix(end, 0).UTC()
	}
	return out
}

// SubscriptionByRef reads one subscription by its id; nil when Stripe has
// none by that id.
func (s *Stripe) SubscriptionByRef(ctx context.Context, ref string) (*Subscription, error) {
	if ref == "" {
		return nil, errors.New("stripe: no subscription to read")
	}
	var raw stripeSubscription
	if err := s.do(ctx, http.MethodGet, "/v1/subscriptions/"+url.PathEscape(ref), nil, "", &raw); err != nil {
		var se *StripeError
		if errors.As(err, &se) && se.Status == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	if raw.ID != ref {
		return nil, nil // not what was asked for
	}
	return s.subscription(raw), nil
}

// Subscriptions reads every subscription of the customer, in any status,
// newest first (the order Stripe lists them in). Which one an account
// follows is Follow's to say.
func (s *Stripe) Subscriptions(ctx context.Context, customerRef string) ([]*Subscription, error) {
	if customerRef == "" {
		return nil, errors.New("stripe: no customer to read the subscriptions of")
	}
	q := url.Values{}
	q.Set("customer", customerRef)
	q.Set("status", "all")
	q.Set("limit", "100")
	var out struct {
		Data []stripeSubscription `json:"data"`
	}
	if err := s.do(ctx, http.MethodGet, "/v1/subscriptions", q, "", &out); err != nil {
		return nil, err
	}
	subs := make([]*Subscription, 0, len(out.Data))
	for _, raw := range out.Data {
		sub := s.subscription(raw)
		if sub.CustomerRef == "" {
			sub.CustomerRef = customerRef
		}
		if sub.CustomerRef != customerRef {
			continue // not what was asked for; never applied to this account
		}
		subs = append(subs, sub)
	}
	return subs, nil
}

// OpenCheckout says whether the customer has a Checkout Session that is
// still open: started, not paid, not expired.
func (s *Stripe) OpenCheckout(ctx context.Context, customerRef string) (bool, error) {
	if customerRef == "" {
		return false, errors.New("stripe: no customer to read the checkouts of")
	}
	q := url.Values{}
	q.Set("customer", customerRef)
	q.Set("status", "open")
	q.Set("limit", "1")
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := s.do(ctx, http.MethodGet, "/v1/checkout/sessions", q, "", &out); err != nil {
		return false, err
	}
	return len(out.Data) > 0, nil
}

// VerifyPrices reads each plan's price from Stripe and checks it is that
// plan's price: active, charged every month, per camera, in the plan table's
// currency and amount.
func (s *Stripe) VerifyPrices(ctx context.Context) error {
	for _, p := range plans.All() {
		id, ok := s.prices[p.ID]
		if !ok {
			return fmt.Errorf("%w: STRIPE_PRICES has no price for the %s plan", ErrPriceMismatch, p.ID)
		}
		var price struct {
			Active        bool   `json:"active"`
			Currency      string `json:"currency"`
			UnitAmount    *int   `json:"unit_amount"`
			Type          string `json:"type"`
			BillingScheme string `json:"billing_scheme"`
			Recurring     *struct {
				Interval      string `json:"interval"`
				IntervalCount int    `json:"interval_count"`
				UsageType     string `json:"usage_type"`
			} `json:"recurring"`
		}
		if err := s.do(ctx, http.MethodGet, "/v1/prices/"+url.PathEscape(id), nil, "", &price); err != nil {
			var se *StripeError
			if errors.As(err, &se) && se.Status == http.StatusNotFound {
				return fmt.Errorf("%w: the price for the %s plan does not exist at Stripe", ErrPriceMismatch, p.ID)
			}
			return err
		}
		bad := func(what string) error {
			return fmt.Errorf("%w: the price for the %s plan %s", ErrPriceMismatch, p.ID, what)
		}
		switch {
		case !price.Active:
			return bad("is not active")
		case price.Type != "recurring" || price.Recurring == nil:
			return bad("is not a recurring price")
		case price.Recurring.Interval != "month" || price.Recurring.IntervalCount != 1:
			return bad("is not charged every month")
		case price.Recurring.UsageType != "" && price.Recurring.UsageType != "licensed":
			return bad("is metered, not per camera")
		case price.BillingScheme != "" && price.BillingScheme != "per_unit":
			return bad("is tiered, not per camera")
		case !strings.EqualFold(price.Currency, plans.Currency):
			return bad("is in " + price.Currency + ", not " + plans.Currency)
		case price.UnitAmount == nil || *price.UnitAmount != p.MonthlyCents:
			got := "no amount"
			if price.UnitAmount != nil {
				got = strconv.Itoa(*price.UnitAmount) + " cents"
			}
			return bad("is " + got + ", not " + strconv.Itoa(p.MonthlyCents) + " cents")
		}
	}
	return nil
}

// ParseEvent checks the signature and reads the event.
func (s *Stripe) ParseEvent(payload []byte, signature string, now time.Time) (Event, error) {
	return ParseStripeEvent(payload, signature, s.secret, now)
}

// VerifyStripeSignature checks a Stripe-Signature header against the payload:
// "t=<unix seconds>,v1=<hex>[,v1=<hex>...]", where a v1 is the HMAC-SHA256 of
// "<t>.<payload>" under the endpoint's signing secret. Any one v1 may match
// (Stripe sends two while a secret is being rolled). The timestamp must be
// within SignatureTolerance of now, so a captured event cannot be replayed
// later. Every failure is ErrBadSignature, with nothing about why.
func VerifyStripeSignature(payload []byte, header, secret string, now time.Time) error {
	if secret == "" || header == "" {
		return ErrBadSignature
	}
	var (
		stamp string
		sigs  []string
	)
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch k {
		case "t":
			stamp = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	secs, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || len(sigs) == 0 {
		return ErrBadSignature
	}
	if age := now.Sub(time.Unix(secs, 0)); age > SignatureTolerance || age < -SignatureTolerance {
		return ErrBadSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp))
	mac.Write([]byte{'.'})
	mac.Write(payload)
	want := mac.Sum(nil)
	ok := false
	for _, sig := range sigs {
		got, err := hex.DecodeString(sig)
		// Every candidate is compared, in constant time each.
		if err == nil && hmac.Equal(got, want) {
			ok = true
		}
	}
	if !ok {
		return ErrBadSignature
	}
	return nil
}

// ParseStripeEvent is ParseEvent for a given signing secret: the signature
// first, and only then is the payload read. What is taken from the payload is
// which event this is and which customer it is about; never the state of
// anything. The account id we wrote on the checkout is read too, but only so
// the Reconciler can refuse an event whose account is not the customer's: it
// never decides whose an event is.
func ParseStripeEvent(payload []byte, signature, secret string, now time.Time) (Event, error) {
	if err := VerifyStripeSignature(payload, signature, secret, now); err != nil {
		return Event{}, err
	}
	var raw struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Data struct {
			Object struct {
				Object              string         `json:"object"`
				ID                  string         `json:"id"`
				Customer            stripeRef      `json:"customer"`
				ClientReferenceID   string         `json:"client_reference_id"`
				Metadata            map[string]any `json:"metadata"`
				SubscriptionDetails struct {
					Metadata map[string]any `json:"metadata"`
				} `json:"subscription_details"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &raw); err != nil || raw.ID == "" || raw.Type == "" {
		return Event{}, ErrBadEvent
	}
	o := raw.Data.Object
	ev := Event{ID: raw.ID, Type: raw.Type, CustomerRef: string(o.Customer)}
	if o.Object == "customer" {
		ev.CustomerRef = o.ID
	}
	for _, v := range []any{o.Metadata["account_id"], o.SubscriptionDetails.Metadata["account_id"], o.ClientReferenceID} {
		if s, ok := v.(string); ok {
			if n, err := strconv.ParseInt(s, 10, 32); err == nil && n > 0 {
				ev.AccountID = int32(n)
				break
			}
		}
	}
	return ev, nil
}
