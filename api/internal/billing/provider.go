package billing

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"time"
)

// Card payments (DAN-627, the payment step). Provider is everything the rest
// of the code knows about the company that takes the cards. There is one real
// implementation (Stripe, stripe.go) and one for tests (Fake, fake.go).
//
// No card data ever reaches this server: the customer pays and manages their
// card on pages the provider hosts, and the provider tells us what changed.

// ProviderStripe is who wrote a ledger row that came from the payment
// provider, and the value of accounts.billing_source for a card account.
const ProviderStripe = "stripe"

// Ledger kinds of the payment step. An event from the provider is recorded
// under the provider's own name for it (invoice.payment_failed, ...).
const (
	// KindCheckoutStarted: an account admin was sent to the provider's
	// payment page. detail has the plan, the cameras and the monthly cents.
	KindCheckoutStarted = "checkout.started"
	// KindSubscriptionSynced: the subscription was re-read outside an event
	// (the sync operation, or the pass at boot) and something had changed.
	KindSubscriptionSynced = "subscription.synced"
	// EventCheckoutCompleted is the provider's name for "a payment page was
	// paid".
	EventCheckoutCompleted = "checkout.session.completed"
)

// Errors a Provider returns.
var (
	// ErrBadSignature: an event was not signed by the provider, or its
	// signature is too old. Nothing about the event may be acted on.
	ErrBadSignature = errors.New("billing: the event's signature is not valid")
	// ErrBadEvent: the event was signed but cannot be read.
	ErrBadEvent = errors.New("billing: the event cannot be read")
	// ErrPriceMismatch: the provider's prices are not the plan table's.
	ErrPriceMismatch = errors.New("billing: the payment provider's prices do not match the plan table")
)

// CheckoutItem is one more thing bought in the same checkout. Unused today
// (hardware, DAN-627 open question).
type CheckoutItem struct {
	PriceKey string
	Quantity int
}

// CheckoutRequest is one visit to the provider's payment page.
type CheckoutRequest struct {
	AccountID   int32
	CustomerRef string // the provider's customer for the account
	Plan        string // a plan id of internal/plans
	Cameras     int    // how many cameras are paid for
	Extras      []CheckoutItem
	// Where the provider sends the customer afterwards. Built by the server
	// from its own configuration, never from a request.
	SuccessURL string
	CancelURL  string
}

// Subscription statuses, as this package reads them. They are the provider's
// own words; Apply is the one place that says what each does.
const (
	SubActive            = "active"
	SubTrialing          = "trialing"
	SubPastDue           = "past_due"
	SubUnpaid            = "unpaid"
	SubCanceled          = "canceled"
	SubPaused            = "paused"
	SubIncomplete        = "incomplete"
	SubIncompleteExpired = "incomplete_expired"
)

// Subscription is what the provider says an account is paying for right now.
type Subscription struct {
	Ref         string // the provider's id for the subscription
	CustomerRef string
	Status      string // one of the Sub constants, or a word this build does not know
	// Plan is the plan the subscription's price stands for; "" when the price
	// is not in the configured map. PriceRef is the price either way.
	Plan     string
	PriceRef string
	Quantity int
	// MonthlyCents is what one camera costs a month on this subscription.
	MonthlyCents      int
	PeriodEnd         time.Time // zero when the provider gave none
	CancelAtPeriodEnd bool
}

// Live says whether the subscription is one an account is served on: being
// paid (active, trialing) or owed for (past_due, unpaid). One that is
// cancelled, paused or was never completed is not.
func (s *Subscription) Live() bool {
	if s == nil {
		return false
	}
	switch s.Status {
	case SubActive, SubTrialing, SubPastDue, SubUnpaid:
		return true
	}
	return false
}

// Serves says whether an account can be in service on the subscription: it
// is Live and its price is one of the configured plans'.
func (s *Subscription) Serves() bool { return s.Live() && s.Plan != "" }

// Terminal says whether the subscription is over for good: cancelled, or its
// first payment never went through. Nothing more will happen to it.
func (s *Subscription) Terminal() bool {
	return s != nil && (s.Status == SubCanceled || s.Status == SubIncompleteExpired)
}

// neverStarted says whether the subscription's first payment has not gone
// through (yet, or ever). Such a subscription is never followed, never chosen
// over another, and never hides one.
func (s *Subscription) neverStarted() bool {
	return s != nil && (s.Status == SubIncomplete || s.Status == SubIncompleteExpired)
}

// Standing is what the payment provider says about an account's customer, as
// Apply takes it: the one subscription the account follows.
type Standing struct {
	// Asked is false when the account has no customer at the provider, so
	// there was nothing to ask. Apply then changes nothing.
	Asked bool
	// Sub is the subscription the account follows (Follow); nil when the
	// customer has none worth the name.
	Sub *Subscription
	// Flags are things Follow noticed (FlagPriceNotInMap).
	Flags []string
}

// Follow picks, from the customer's subscriptions, the one the account
// follows. It is pure. stored is accounts.stripe_subscription_id; subs is
// every subscription of the customer the caller read, newest first, with the
// stored one among them when the provider still has it.
//
//  1. The stored subscription, while it is not over (Terminal). An account
//     follows one subscription from its first payment to its end, whatever
//     else the customer has.
//  2. Otherwise the newest one the account can be served on (Serves): a
//     customer who cancelled and bought again is on the new subscription.
//  3. Otherwise there is no live subscription. The stored one is returned if
//     the provider still has it, else the newest that ever started, else
//     nil; whichever it is does not Serve, and Apply freezes a card account
//     that was in service.
//
// A subscription whose first payment never went through (incomplete,
// incomplete_expired) is never returned and never stands in front of
// another. One on a price that is not in the configured map is flagged and
// never Serves: it cannot put an account in service, and an account
// following it has no live subscription.
func Follow(stored string, subs []*Subscription) Standing {
	st := Standing{Asked: true}
	var mine *Subscription
	for _, s := range subs {
		if s == nil {
			continue
		}
		if stored != "" && s.Ref == stored && mine == nil {
			mine = s
		}
		if s.Live() && s.Plan == "" && !slices.Contains(st.Flags, FlagPriceNotInMap) {
			st.Flags = append(st.Flags, FlagPriceNotInMap)
		}
	}
	if mine != nil && mine.neverStarted() {
		mine = nil
	}
	if mine != nil && !mine.Terminal() && (mine.Serves() || !mine.Live()) {
		st.Sub = mine
		return st
	}
	for _, s := range subs {
		if s.Serves() {
			st.Sub = s
			return st
		}
	}
	if mine != nil {
		st.Sub = mine
		return st
	}
	for _, s := range subs {
		if s != nil && !s.neverStarted() {
			st.Sub = s
			return st
		}
	}
	return st
}

// Stand asks the provider for the customer's standing: the stored
// subscription by its id and, only when there is none or it is over, the
// customer's other subscriptions. An account with no customer is not asked
// about.
func Stand(ctx context.Context, p Provider, customerRef, stored string) (Standing, error) {
	if customerRef == "" {
		return Standing{}, nil
	}
	var subs []*Subscription
	if stored != "" {
		mine, err := p.SubscriptionByRef(ctx, stored)
		if err != nil {
			return Standing{}, err
		}
		// One that belongs to another customer is not this account's.
		if mine != nil && (mine.CustomerRef == "" || mine.CustomerRef == customerRef) {
			mine.CustomerRef = customerRef
			// Still running: the account follows it and nothing else is
			// looked at.
			if st := Follow(stored, []*Subscription{mine}); st.Sub == mine && !mine.Terminal() && len(st.Flags) == 0 {
				return st, nil
			}
			subs = append(subs, mine)
		}
	}
	all, err := p.Subscriptions(ctx, customerRef)
	if err != nil {
		return Standing{}, err
	}
	for _, s := range all {
		if s == nil || (len(subs) > 0 && s.Ref == subs[0].Ref) {
			continue
		}
		subs = append(subs, s)
	}
	return Follow(stored, subs), nil
}

// Event is a notice from the provider that something about a customer
// changed. It carries no state on purpose: whoever receives one asks the
// provider what the subscription is now (Reconciler), so a late, repeated or
// out-of-order event does the same as any other.
type Event struct {
	ID          string // the provider's id for the event: recorded once
	Type        string // the provider's name for it, e.g. invoice.payment_failed
	CustomerRef string // "" when the event names no customer
	// AccountID is the account the event says its checkout was started for;
	// 0 when it carries none. It never decides whose the event is (the
	// customer does): it is only compared with the customer's account.
	AccountID int32
}

// Provider is the payment provider.
type Provider interface {
	// Customer makes (or, asked again, returns) the provider's customer for
	// an account.
	Customer(ctx context.Context, accountID int32, name string) (ref string, err error)
	// Checkout returns the address of a payment page for the request.
	Checkout(ctx context.Context, req CheckoutRequest) (url string, err error)
	// Portal returns the address of the provider's own page where the
	// customer changes their card, plan and camera count, reads invoices and
	// cancels.
	Portal(ctx context.Context, customerRef, returnURL string) (url string, err error)
	// SubscriptionByRef returns one subscription by the provider's id for
	// it, as it is now; nil when the provider has no such subscription.
	SubscriptionByRef(ctx context.Context, ref string) (*Subscription, error)
	// Subscriptions returns every subscription of the customer, in any
	// status, newest first. Which of them an account follows is Follow's to
	// say, never the provider's.
	Subscriptions(ctx context.Context, customerRef string) ([]*Subscription, error)
	// OpenCheckout says whether the customer has a payment page that was
	// started and neither paid nor expired.
	OpenCheckout(ctx context.Context, customerRef string) (bool, error)
	// ParseEvent checks that payload was signed by the provider (signature
	// is the header it sent) and reads it. It reads no database and makes no
	// request. ErrBadSignature or ErrBadEvent on failure.
	ParseEvent(payload []byte, signature string, now time.Time) (Event, error)
	// VerifyPrices checks that the provider charges, for each plan, what the
	// plan table says: one camera, one month. An error wrapping
	// ErrPriceMismatch means they differ; any other error means the provider
	// could not be asked.
	VerifyPrices(ctx context.Context) error
}

// Payments is the payment seam as the server holds it: the provider, and
// whether new customers may be sent to it.
//
// A nil *Payments, or one with no Provider, is "card payment is not set up":
// the state the server ships in. With a provider, events, the customer's own
// page and re-reads work at once (an existing customer's failed payment must
// be heard whatever else is wrong); starting a new payment additionally needs
// the prices to have been checked (Ready).
type Payments struct {
	Provider Provider
	ready    atomic.Bool
}

// Configured says whether there is a payment provider at all.
func (p *Payments) Configured() bool { return p != nil && p.Provider != nil }

// Ready says whether a customer can start paying: there is a provider and its
// prices were checked against the plan table. This is "self-serve is on".
func (p *Payments) Ready() bool { return p.Configured() && p.ready.Load() }

// Verify checks the provider's prices and sets Ready by the answer.
func (p *Payments) Verify(ctx context.Context) error {
	if !p.Configured() {
		return nil
	}
	err := p.Provider.VerifyPrices(ctx)
	p.ready.Store(err == nil)
	return err
}
