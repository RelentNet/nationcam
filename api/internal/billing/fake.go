package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"sync"
	"time"
)

// Fake is a payment provider that lives in memory, for tests here and in
// apiv1. It keeps each customer's subscriptions, newest first, which a test
// sets to play what the customer did at the provider, and records what was
// asked of it.
// Events are checked and read exactly as Stripe's are (ParseStripeEvent), so
// a test sends the real payload shapes with a real signature.
type Fake struct {
	mu sync.Mutex
	// Secret signs the events ParseEvent accepts.
	Secret string
	// Subs is each customer's subscriptions, newest first.
	Subs map[string][]*Subscription
	// Open is the customers with a payment page started and not yet paid or
	// expired. Checkout puts a customer here; Set, Add and ExpireCheckouts
	// take it out.
	Open map[string]bool
	// Err, when set, fails every call that talks to the provider.
	Err error
	// PriceErr is what VerifyPrices answers.
	PriceErr error
	// OnSubscription runs before each read of a customer's subscriptions, to
	// play something happening at the provider meanwhile.
	OnSubscription func(customerRef string)

	Checkouts []CheckoutRequest
	Portals   []string // "customer return-url"
	Reads     []string // customers whose subscriptions were listed
	ByRef     []string // subscriptions read by their id
	Customers map[int32]string
}

// NewFake returns a Fake that signs with secret.
func NewFake(secret string) *Fake {
	return &Fake{Secret: secret, Subs: map[string][]*Subscription{}, Open: map[string]bool{}, Customers: map[int32]string{}}
}

// FakeCustomerRef is the customer a Fake makes for an account.
func FakeCustomerRef(accountID int32) string { return "cus_test_" + strconv.Itoa(int(accountID)) }

func (f *Fake) Customer(_ context.Context, accountID int32, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return "", f.Err
	}
	ref := FakeCustomerRef(accountID)
	f.Customers[accountID] = ref
	return ref, nil
}

func (f *Fake) Checkout(_ context.Context, req CheckoutRequest) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return "", f.Err
	}
	f.Checkouts = append(f.Checkouts, req)
	f.Open[req.CustomerRef] = true
	return fmt.Sprintf("https://pay.example.test/checkout/%d", len(f.Checkouts)), nil
}

func (f *Fake) Portal(_ context.Context, customerRef, returnURL string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return "", f.Err
	}
	f.Portals = append(f.Portals, customerRef+" "+returnURL)
	return "https://pay.example.test/portal/" + customerRef, nil
}

func (f *Fake) copyOf(sub *Subscription, customerRef string) *Subscription {
	cp := *sub
	if cp.CustomerRef == "" {
		cp.CustomerRef = customerRef
	}
	return &cp
}

func (f *Fake) SubscriptionByRef(_ context.Context, ref string) (*Subscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	f.ByRef = append(f.ByRef, ref)
	for customer, subs := range f.Subs {
		for _, s := range subs {
			if s.Ref == ref {
				return f.copyOf(s, customer), nil
			}
		}
	}
	return nil, nil
}

func (f *Fake) Subscriptions(_ context.Context, customerRef string) ([]*Subscription, error) {
	if f.OnSubscription != nil {
		f.OnSubscription(customerRef)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	f.Reads = append(f.Reads, customerRef)
	var out []*Subscription
	for _, s := range f.Subs[customerRef] {
		out = append(out, f.copyOf(s, customerRef))
	}
	return out, nil
}

func (f *Fake) OpenCheckout(_ context.Context, customerRef string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return false, f.Err
	}
	return f.Open[customerRef], nil
}

// Set makes sub the customer's only subscription (nil: none), and closes any
// payment page: the customer paid, or it went away.
func (f *Fake) Set(customerRef string, sub *Subscription) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.Open, customerRef)
	if sub == nil {
		delete(f.Subs, customerRef)
		return
	}
	f.Subs[customerRef] = []*Subscription{sub}
}

// Add puts sub among the customer's subscriptions: in place of the one with
// the same Ref, else in front as the newest. It closes any payment page.
func (f *Fake) Add(customerRef string, sub *Subscription) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.Open, customerRef)
	for i, s := range f.Subs[customerRef] {
		if s.Ref == sub.Ref {
			f.Subs[customerRef][i] = sub
			return
		}
	}
	f.Subs[customerRef] = append([]*Subscription{sub}, f.Subs[customerRef]...)
}

// ExpireCheckouts plays every open payment page running out unpaid.
func (f *Fake) ExpireCheckouts() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Open = map[string]bool{}
}

// Calls is how many times the provider was asked about subscriptions.
func (f *Fake) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Reads) + len(f.ByRef)
}

func (f *Fake) ParseEvent(payload []byte, signature string, now time.Time) (Event, error) {
	return ParseStripeEvent(payload, signature, f.Secret, now)
}

func (f *Fake) VerifyPrices(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.PriceErr
}

// SetPriceErr changes what VerifyPrices answers while something may be
// calling it.
func (f *Fake) SetPriceErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.PriceErr = err
}

// ReadyFake is a Payments over a Fake whose prices have been checked: card
// payment switched on, for tests.
func ReadyFake(f *Fake) *Payments {
	p := &Payments{Provider: f}
	p.ready.Store(true)
	return p
}

// SignStripePayload is the Stripe-Signature header for payload at time t
// under secret: what Stripe itself would send. For tests.
func SignStripePayload(payload []byte, secret string, t time.Time) string {
	stamp := strconv.FormatInt(t.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "."))
	mac.Write(payload)
	return "t=" + stamp + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}
