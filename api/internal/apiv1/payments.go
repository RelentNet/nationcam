package apiv1

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/brandon-relentnet/nationcam/api/internal/billing"
	"github.com/brandon-relentnet/nationcam/api/internal/db"
	mw "github.com/brandon-relentnet/nationcam/api/internal/middleware"
	"github.com/brandon-relentnet/nationcam/api/internal/plans"
)

// Card payments (DAN-627, the payment step): the payment provider's hosted
// pages and the events it sends. This server never sees a card.
//
// The seam ships switched off. With no provider configured (Deps.Payments
// nil) get-billing-config says self_serve: false and the four operations that
// need the provider answer 503; nothing else in the API changes.

const (
	// DefaultReturnOrigin is where the provider sends a customer back to
	// when BILLING_RETURN_ORIGIN is not set.
	DefaultReturnOrigin = "https://nationcam.com"

	// msgNotSetUp is the whole answer while card payment is off.
	msgNotSetUp = "card payment is not set up; contact NationCam"
	// msgProviderDown answers a call the payment provider did not take.
	msgProviderDown = "the payment provider could not be reached; try again in a minute"

	// maxCheckoutCameras is the most cameras one checkout can pay for; more
	// are added on the provider's own page, or by NationCam.
	maxCheckoutCameras = 100
	// checkoutsPerDay is how many payment pages one account may start in 24
	// hours.
	checkoutsPerDay = 10
	// syncsPerMinute is how often one account's subscription may be re-read
	// on request.
	syncsPerMinute = 6
	// webhookEventsPerMinute bounds the work signed events can cause.
	webhookEventsPerMinute = 600
	// webhookMaxBody is the most that is read of an event.
	webhookMaxBody = 1 << 20
)

// selfServe says whether a customer can pay here: there is a payment provider
// and its prices were checked against the plan table. It is the one switch of
// the self-serve flow: a company account a customer makes starts unpaid when
// it is on, and unbilled (like one staff make) when it is off.
func (d Deps) selfServe() bool { return d.Payments.Ready() }

func (d Deps) returnOrigin() string {
	if o := strings.TrimRight(strings.TrimSpace(d.ReturnOrigin), "/"); o != "" {
		return o
	}
	return DefaultReturnOrigin
}

// billingPage is the customer's billing page for an account, on the website:
// where the provider sends them back to. Built here, from configuration, and
// never from anything a request carried.
func (d Deps) billingPage(accountID int32, query string) string {
	u := d.returnOrigin() + "/dashboard/billing/" + strconv.Itoa(int(accountID))
	if query != "" {
		u += "?" + query
	}
	return u
}

// reconciler is billing.Reconciler over this API's store, transaction,
// provider and streaming server.
func (d Deps) reconciler() billing.Reconciler {
	r := billing.Reconciler{Store: d.Store, Provider: d.Payments.Provider, Notifier: d.Notifier, Now: d.Now, CatalogChanged: d.CatalogChanged}
	if d.Streams != nil {
		r.Streams = d.Streams
	}
	if d.Tx != nil {
		r.Tx = func(ctx context.Context, fn func(q billing.ReconcileStore) error) error {
			return d.Tx(ctx, func(q Store) error { return fn(q) })
		}
	}
	return r
}

// providerFailed logs why the payment provider did not take a call and
// answers 502. The cause never reaches the caller.
func providerFailed(ctx context.Context, what string, err error) error {
	slog.Error("payment provider call failed", "request_id", mw.RequestIDFrom(ctx), "call", what, "error", err)
	return fail(ctx, http.StatusBadGateway, msgProviderDown)
}

// subscriptionBlocks says whether a subscription stands in the way of
// starting another payment: any that is not over for good. One being paid,
// owed for or paused is managed on the provider's page; one whose first
// payment is still going through may yet be paid.
func subscriptionBlocks(s *billing.Subscription) bool {
	return s != nil && !s.Terminal()
}

const (
	msgHasSubscription = "this account already has a subscription; change it under \"Manage payment, invoices and plan\""
	msgCheckoutOpen    = "a payment page is already open for this account; finish paying there, or try again in half an hour"
)

// checkoutRefusal says why an account cannot start a card payment, or "".
// It reads the stored columns only; the operation also asks the provider.
func checkoutRefusal(r db.GetAccountBillingRow) string {
	switch {
	case r.Personal:
		return "a personal account cannot be put on a plan; make a company account and pay for that"
	case r.BillingSource.String == "invoice":
		return "this account is billed by invoice; contact NationCam to change its plan"
	case r.BillingStatus == plans.StatusExempt && r.Plan.Valid:
		return "this account's plan was arranged with NationCam; contact NationCam to change it"
	case r.BillingStatus == plans.StatusExempt || r.BillingStatus == "":
		// A card subscription never moves an exempt account (billing.Apply),
		// so one must not be sold to it.
		return "this account is not set up to pay by card; contact NationCam to put it on a plan"
	case r.StripeSubscriptionID.Valid:
		return msgHasSubscription
	}
	return ""
}

// windowLimiter is a fixed window per key, kept in memory: enough to stop one
// account or one endpoint being hammered, and nothing a restart needs to
// remember.
type windowLimiter struct {
	mu     sync.Mutex
	window time.Duration
	limit  int
	start  map[string]time.Time
	count  map[string]int
}

func newWindowLimiter(limit int, window time.Duration) *windowLimiter {
	return &windowLimiter{window: window, limit: limit, start: map[string]time.Time{}, count: map[string]int{}}
}

func (l *windowLimiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s, ok := l.start[key]; !ok || now.Sub(s) >= l.window || now.Before(s) {
		// Old windows of other keys go when a new one starts.
		for k, at := range l.start {
			if now.Sub(at) >= l.window {
				delete(l.start, k)
				delete(l.count, k)
			}
		}
		l.start[key], l.count[key] = now, 0
	}
	l.count[key]++
	return l.count[key] <= l.limit
}

// ── Shapes ───────────────────────────────────────────────────────────

// BillingConfig says how this server takes payment.
type BillingConfig struct {
	SelfServe bool    `json:"self_serve" doc:"Whether a customer can pay by card here. false: plans are arranged with NationCam, and the operations that start or manage a card payment answer 503"`
	Provider  *string `json:"provider" enum:"stripe" nullable:"true" doc:"Who takes the cards; null when no one does"`
	Currency  string  `json:"currency" example:"usd" doc:"The currency of every plan's monthly_cents"`
	GraceDays int     `json:"grace_days" doc:"How many days a past-due account keeps its full service"`
	HoldDays  int     `json:"hold_days" doc:"How many days a frozen account's photos are all kept"`
}

type billingConfigOutput struct{ Body BillingConfig }

type checkoutInput struct {
	AccountID int32 `path:"account_id" minimum:"1" doc:"The account"`
	Body      struct {
		Plan    string `json:"plan" enum:"essential,pro,premium" doc:"The plan to pay for; see list-plans for what each gives and costs"`
		Cameras int    `json:"cameras" minimum:"1" maximum:"100" doc:"How many cameras to pay for. The account can hold that many"`
	}
}

type redirectOutput struct {
	Body struct {
		URL string `json:"url" format:"uri" doc:"Send the person's browser here. The page is the payment provider's and is good for one visit"`
	}
}

type webhookInput struct {
	Signature string `header:"Stripe-Signature" doc:"The signature Stripe sends with every event"`
	RawBody   []byte `contentType:"application/json"`
}

type webhookOutput struct {
	Body struct {
		Received bool `json:"received"`
	}
}

// ── Operations ───────────────────────────────────────────────────────

func registerPayments(api huma.API, d Deps) {
	store := d.Store
	syncLimit := newWindowLimiter(syncsPerMinute, time.Minute)
	eventLimit := newWindowLimiter(webhookEventsPerMinute, time.Minute)

	// admin is the check in front of the three operations an account's admin
	// uses: a signed-in person who is an admin of the account (or staff).
	admin := func(ctx context.Context, accountID int32) error {
		p := caller(ctx)
		if p.Kind != "session" {
			return fail(ctx, http.StatusForbidden, "an account's payment is managed by a signed-in admin, not by a token")
		}
		access, err := accessTo(ctx, store, p, accountID)
		switch {
		case err != nil:
			return fail(ctx, http.StatusInternalServerError, "membership lookup failed", err)
		case access == accessNone:
			return fail(ctx, http.StatusNotFound, "account not found")
		case access != accessAdmin:
			return fail(ctx, http.StatusForbidden, "only an admin of the account can manage its payment")
		}
		return nil
	}
	read := func(ctx context.Context, id int32) (db.GetAccountBillingRow, error) {
		r, err := store.GetAccountBilling(ctx, id)
		if isNotFound(err) {
			return r, fail(ctx, http.StatusNotFound, "account not found")
		}
		if err != nil {
			return r, fail(ctx, http.StatusInternalServerError, "account billing lookup failed", err)
		}
		return r, nil
	}

	huma.Register(api, huma.Operation{
		OperationID: "get-billing-config", Method: http.MethodGet, Path: "/billing/config",
		Summary: "See whether this server takes card payments",
		Description: "`self_serve` says whether a customer can put a company account on a plan by paying with a card here. " +
			"While it is false, plans are arranged with NationCam and start-account-checkout, open-account-billing-portal and sync-account-billing answer 503. " +
			"What each plan costs is on list-plans (`monthly_cents`, per camera). Any credential may call this, the website's included; no scope is needed.",
		// Catalogue as well, so the website's own credential can read it for
		// a visitor who is not signed in.
		Tags:     []string{tagBilling, tagCatalogue},
		Security: requires(),
	}, func(context.Context, *struct{}) (*billingConfigOutput, error) {
		out := &billingConfigOutput{Body: BillingConfig{SelfServe: d.selfServe(), Currency: plans.Currency,
			GraceDays: plans.GraceDays, HoldDays: plans.HoldDays}}
		if d.Payments.Configured() {
			name := billing.ProviderStripe
			out.Body.Provider = &name
		}
		return out, nil
	})

	huma.Register(api, billingOp("start-account-checkout", http.MethodPost, "/accounts/{account_id}/billing/checkout", "Start paying for an account by card",
		"Returns the address of a payment page at the payment provider for a monthly subscription to `plan`, for `cameras` cameras. Send the person's browser there; the card is typed on the provider's page and never reaches this API. "+
			"Afterwards the provider returns them to the account's billing page on the website. The account is in service as soon as the provider reports the payment: sync-account-billing asks for that at once, and get-account-billing shows it.\n\n"+
			"Only a signed-in admin of the account, and one payment at a time: 409 while a payment page started for the account is still open (it closes when paid, or by itself after 30 minutes), or while the account has any subscription that is not over (change that with open-account-billing-portal). "+
			"Also 409: a personal account, an account billed by invoice, and an account that is not billed here (`exempt`: its plan is arranged with NationCam). "+
			"429: more than 10 payment pages started for the account in 24 hours. 503: card payment is not set up on this server (see get-billing-config). 502: the payment provider did not answer."),
		func(ctx context.Context, in *checkoutInput) (*redirectOutput, error) {
			if err := admin(ctx, in.AccountID); err != nil {
				return nil, err
			}
			if !d.selfServe() {
				return nil, fail(ctx, http.StatusServiceUnavailable, msgNotSetUp)
			}
			plan, ok := plans.Lookup(in.Body.Plan)
			if !ok {
				return nil, invalid(ctx, "body.plan", "is not a plan")
			}
			if in.Body.Cameras < 1 || in.Body.Cameras > maxCheckoutCameras {
				return nil, invalid(ctx, "body.cameras", "must be between 1 and "+strconv.Itoa(maxCheckoutCameras))
			}
			provider := d.Payments.Provider
			// The account's customer at the provider, made here, once, and
			// written on the account, committed, before anything else is
			// asked of the provider and before anyone is sent to pay. This is
			// the only thing that ever ties a customer to an account: the
			// provider's events find the account by it and by nothing else.
			row, err := read(ctx, in.AccountID)
			if err != nil {
				return nil, err
			}
			if why := checkoutRefusal(row); why != "" {
				return nil, fail(ctx, http.StatusConflict, why)
			}
			if !row.StripeCustomerID.Valid {
				customer, err := provider.Customer(ctx, in.AccountID, row.Name)
				if err != nil {
					return nil, providerFailed(ctx, "customer", err)
				}
				// Whoever wrote it first wins; the lock below reads which.
				if _, err := store.SetAccountStripeCustomer(ctx, db.SetAccountStripeCustomerParams{AccountID: in.AccountID, Customer: customer}); err != nil {
					return nil, fail(ctx, http.StatusInternalServerError, "customer write failed", err)
				}
			}
			var url string
			// One at a time for an account: the lock is held while the
			// provider is asked and the page is made, so two calls cannot both
			// find nothing in the way and both start a payment.
			err = d.Tx(ctx, func(q Store) error {
				if _, err := q.LockAccount(ctx, in.AccountID); isNotFound(err) {
					return fail(ctx, http.StatusNotFound, "account not found")
				} else if err != nil {
					return fail(ctx, http.StatusInternalServerError, "account lock failed", err)
				}
				row, err := q.GetAccountBilling(ctx, in.AccountID)
				if isNotFound(err) {
					return fail(ctx, http.StatusNotFound, "account not found")
				}
				if err != nil {
					return fail(ctx, http.StatusInternalServerError, "account billing lookup failed", err)
				}
				if why := checkoutRefusal(row); why != "" {
					return fail(ctx, http.StatusConflict, why)
				}
				now := d.now()
				started, err := q.CountBillingEventsSince(ctx, db.CountBillingEventsSinceParams{
					AccountID: in.AccountID, Kind: billing.KindCheckoutStarted, Since: now.Add(-24 * time.Hour)})
				if err != nil {
					return fail(ctx, http.StatusInternalServerError, "checkout count failed", err)
				}
				if started >= checkoutsPerDay {
					return fail(ctx, http.StatusTooManyRequests, "too many payment pages were started for this account today; try again tomorrow, or contact NationCam")
				}

				customer := row.StripeCustomerID.String
				if customer == "" {
					return fail(ctx, http.StatusInternalServerError, "the account has no customer", errors.New("customer missing after it was written"))
				}
				// What the provider says, not only what is stored, and on the
				// first call as on any other: a payment page that is still
				// open, or a subscription we have not heard about yet, stands
				// in the way of another.
				open, err := provider.OpenCheckout(ctx, customer)
				if err != nil {
					return providerFailed(ctx, "open checkout", err)
				}
				if open {
					return fail(ctx, http.StatusConflict, msgCheckoutOpen)
				}
				subs, err := provider.Subscriptions(ctx, customer)
				if err != nil {
					return providerFailed(ctx, "subscriptions", err)
				}
				for _, sub := range subs {
					if subscriptionBlocks(sub) {
						return fail(ctx, http.StatusConflict, msgHasSubscription)
					}
				}

				url, err = provider.Checkout(ctx, billing.CheckoutRequest{
					AccountID: in.AccountID, CustomerRef: customer, Plan: plan.ID, Cameras: in.Body.Cameras,
					SuccessURL: d.billingPage(in.AccountID, "checkout=done"),
					CancelURL:  d.billingPage(in.AccountID, "checkout=cancelled"),
				})
				if err != nil {
					return providerFailed(ctx, "checkout", err)
				}
				detail, _ := json.Marshal(map[string]any{"customer": customer, "plan": plan.ID,
					"quantity": in.Body.Cameras, "monthly_cents": plan.MonthlyCents * in.Body.Cameras})
				if _, err := q.InsertBillingEvent(ctx, db.InsertBillingEventParams{AccountID: &in.AccountID,
					Provider: billing.ProviderStripe, Kind: billing.KindCheckoutStarted, Detail: detail, Actor: caller(ctx).UserID}); err != nil {
					return fail(ctx, http.StatusInternalServerError, "billing event insert failed", err)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			out := &redirectOutput{}
			out.Body.URL = url
			return out, nil
		})

	huma.Register(api, billingOp("open-account-billing-portal", http.MethodPost, "/accounts/{account_id}/billing/portal", "Open the payment provider's page for an account",
		"Returns the address of the payment provider's own page for this account, where its admin changes the card, the plan and the number of cameras, reads invoices and cancels. Send the person's browser there; they come back to the account's billing page. "+
			"What they change there reaches the account through the provider's events.\n\n"+
			"Only a signed-in admin of the account. 409: the account has never paid by card. 503: card payment is not set up on this server. 502: the payment provider did not answer."),
		func(ctx context.Context, in *accountPath) (*redirectOutput, error) {
			if err := admin(ctx, in.AccountID); err != nil {
				return nil, err
			}
			if !d.Payments.Configured() {
				return nil, fail(ctx, http.StatusServiceUnavailable, msgNotSetUp)
			}
			row, err := read(ctx, in.AccountID)
			if err != nil {
				return nil, err
			}
			if !row.StripeCustomerID.Valid {
				return nil, fail(ctx, http.StatusConflict, "this account has no card payment to manage")
			}
			url, err := d.Payments.Provider.Portal(ctx, row.StripeCustomerID.String, d.billingPage(in.AccountID, ""))
			if err != nil {
				return nil, providerFailed(ctx, "portal", err)
			}
			out := &redirectOutput{}
			out.Body.URL = url
			return out, nil
		})

	huma.Register(api, billingOp("sync-account-billing", http.MethodPost, "/accounts/{account_id}/billing/sync", "Re-read an account's subscription from the payment provider",
		"Asks the payment provider what the account's subscription is now and applies it, then answers as get-account-billing does. "+
			"The website calls it when a person returns from the payment page, so they do not wait for the provider's event; it is also how an event that never arrived is caught up with. An account that has never paid by card is answered unchanged.\n\n"+
			"Only a signed-in admin of the account. 429: more than 6 a minute for one account. 503: card payment is not set up on this server. 502: the payment provider did not answer."),
		func(ctx context.Context, in *accountPath) (*accountBillingOutput, error) {
			if err := admin(ctx, in.AccountID); err != nil {
				return nil, err
			}
			if !d.Payments.Configured() {
				return nil, fail(ctx, http.StatusServiceUnavailable, msgNotSetUp)
			}
			if !syncLimit.allow(strconv.Itoa(int(in.AccountID)), d.now()) {
				return nil, fail(ctx, http.StatusTooManyRequests, "this account's subscription was just re-read; try again in a minute")
			}
			if _, err := read(ctx, in.AccountID); err != nil {
				return nil, err
			}
			if _, err := d.reconciler().Account(ctx, in.AccountID, caller(ctx).UserID); err != nil {
				return nil, providerFailed(ctx, "sync", err)
			}
			row, err := read(ctx, in.AccountID)
			if err != nil {
				return nil, err
			}
			return &accountBillingOutput{Body: d.accountBilling(row, true)}, nil
		})

	// The one operation of this API that takes no credential: the payment
	// provider cannot hold one. Its signature is the credential, and it is
	// checked before anything else is done with the request.
	huma.Register(api, huma.Operation{
		OperationID: "receive-stripe-webhook", Method: http.MethodPost, Path: "/billing/stripe/webhook",
		Summary: "Receive an event from the payment provider",
		Description: "Where Stripe sends its events. It is not for anyone else: a request must carry Stripe's signature of its exact body (`Stripe-Signature`), made with this endpoint's signing secret and no more than five minutes old, and anything else is answered 400 with nothing read or changed. " +
			"No credential is sent; this is the only operation that takes none.\n\n" +
			"An event only says which customer changed. The server then asks Stripe for that customer's subscription and applies what it is now, so an event that arrives late, twice or out of order does the same as any other. Each event is recorded and acted on once.\n\n" +
			"200 `{received: true}`: dealt with, including an event seen before and one about a customer no account has. 400: no signature, a bad or stale one, or a body that is not an event. 413: a body over 1 MB. 429: over 600 signed events a minute. 500: could not be applied; Stripe sends it again. 503: card payment is not set up on this server.",
		Tags:         []string{tagBilling},
		MaxBodyBytes: webhookMaxBody,
		// The body is bytes to check a signature over, not a document to
		// validate: it is only parsed once the signature has passed.
		SkipValidateBody: true,
		// Never offered as a tool to the AI connector, nor to token holders
		// on the developers page.
		Metadata: map[string]any{"session_only": true},
	}, func(ctx context.Context, in *webhookInput) (*webhookOutput, error) {
		if !d.Payments.Configured() {
			return nil, fail(ctx, http.StatusServiceUnavailable, msgNotSetUp)
		}
		// The signature first: no database read, and no word of the body in
		// any answer or log line, before this passes.
		ev, err := d.Payments.Provider.ParseEvent(in.RawBody, in.Signature, d.now())
		switch {
		case errors.Is(err, billing.ErrBadSignature):
			return nil, fail(ctx, http.StatusBadRequest, "the signature is missing or not valid")
		case err != nil:
			return nil, fail(ctx, http.StatusBadRequest, "the body is not an event")
		}
		if !eventLimit.allow("events", d.now()) {
			return nil, fail(ctx, http.StatusTooManyRequests, "too many events; send this one again in a minute")
		}
		out, err := d.reconciler().Event(ctx, ev)
		if err != nil {
			// Logged with the event's id and type, never its contents.
			slog.Error("payment event not applied", "request_id", mw.RequestIDFrom(ctx), "event_id", ev.ID, "type", ev.Type, "error", err)
			return nil, fail(ctx, http.StatusInternalServerError, "the event could not be applied")
		}
		slog.Info("payment event", "event_id", ev.ID, "type", ev.Type, "account_id", out.AccountID,
			"duplicate", out.Duplicate, "unknown", out.Unknown, "changed", out.Changed, "from", out.From, "to", out.To)
		res := &webhookOutput{}
		res.Body.Received = true
		return res, nil
	})
}
