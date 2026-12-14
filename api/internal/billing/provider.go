package billing

import (
	"context"
	"errors"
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

// Live says whether the subscription still exists as something to pay or
// manage: anything but one that was cancelled or never completed.
func (s *Subscription) Live() bool {
	return s != nil && s.Status != SubCanceled && s.Status != SubIncompleteExpired
}

// Event is a notice from the provider that something about a customer
// changed. It carries no state on purpose: whoever receives one asks the
// provider what the subscription is now (Reconciler), so a late, repeated or
// out-of-order event does the same as any other.
type Event struct {
	ID          string // the provider's id for the event: recorded once
	Type        string // the provider's name for it, e.g. invoice.payment_failed
	CustomerRef string // "" when the event names no customer
	// AccountID is the account the checkout was started for, as we told the
	// provider then; 0 when the event does not carry it.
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
	// Subscription returns the customer's subscription as it is now: the one
	// that is live if there is one, else the newest, else nil.
	Subscription(ctx context.Context, customerRef string) (*Subscription, error)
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
